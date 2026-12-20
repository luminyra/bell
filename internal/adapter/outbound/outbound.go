// Package outbound tells other services what bell did. Its Commit layer
// runs each command of package notifications in a transaction and stages
// the messages of the command's domain events with writsql.Commit: bell's
// own work in the work outbox, and inbox items, read marks and finished
// deliveries in the events outbox, which a relay publishes to NATS
// JetStream. It queues those events that an app's webhook endpoint takes
// in hail, in the same transaction. It also limits how often each channel
// sends, with resil's shared limiters.
package outbound

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync/atomic"
	"time"

	"github.com/luminyra/bell/api/event"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/cask"
	"github.com/luminyra/dove"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/hail"
	"github.com/luminyra/resil"
	"github.com/luminyra/writ"
	"github.com/luminyra/writ/writsql"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// Enqueuer queues webhooks in the transaction of the context, as *hail.Queue
// does when given no transaction.
type Enqueuer interface {
	Enqueue(ctx context.Context, tx *sql.Tx, events ...hail.Event) error
}

// Events maps bell's domain events to the events other services receive.
type Events struct {
	// Prefix comes before the app and the type in each subject.
	Prefix string
	// Queue and Accepts send the events that an app's endpoint takes to it.
	Queue   Enqueuer
	Accepts func(app string, t event.Type) bool
}

// Commit returns the transaction layer of bell's commands, for
// notifications.Service.Commit. It runs the command in a transaction of
// db, in which it stages the messages of the command's events in work
// with notifications.Messages and, unless events is nil, in events with
// e.Messages, without writ's headers, and queues the events an app's
// endpoint takes. Each outbox must be built on db's pool; their relays are
// woken after the commit.
func (e *Events) Commit(db *cask.DB, work, events *outbox.Outbox) writ.Middleware {
	sinks := []writsql.Sink{writsql.Outbox(db, work, notifications.Messages)}
	if events != nil {
		sinks = append(sinks, writsql.Outbox(db, events, e.Messages, writsql.WithoutHeaders()))
	}
	return writsql.CommitTo(db, append(sinks, e.queue)...)
}

// Messages maps an inbox item, a read mark or a finished delivery to its
// event on NATS, for writsql.Commit: on the subject of its app and type,
// keyed by the app and the user, with bell's headers. Other events are not
// published.
func (e *Events) Messages(_ context.Context, ev writ.Event) ([]dove.Message, error) {
	out, ok, err := outward(ev)
	if !ok || err != nil {
		return nil, err
	}
	return []dove.Message{{
		ID: out.id, Topic: event.Subject(e.Prefix, out.app, out.typ), Key: out.app + "\x00" + out.user, Payload: out.payload,
		Time: ev.OccurredAt(),
		Headers: map[string]string{
			dove.HeaderContentType: "application/json", event.HeaderType: string(out.typ), event.HeaderApp: out.app,
			event.HeaderUser: out.user,
		},
	}}, nil
}

// queue queues the events that an app's endpoint takes, with the same ID
// and payload as on NATS, in the transaction of ctx.
func (e *Events) queue(ctx context.Context, raised []writ.Event) error {
	if e.Queue == nil || e.Accepts == nil {
		return nil
	}
	var hooks []hail.Event
	for _, ev := range raised {
		out, ok, err := outward(ev)
		if err != nil {
			return err
		}
		if ok && e.Accepts(out.app, out.typ) {
			hooks = append(hooks, hail.Event{ID: out.id, Tenant: out.app, Key: out.user, Type: string(out.typ), Payload: out.payload})
		}
	}
	if len(hooks) == 0 {
		return nil
	}
	return e.Queue.Enqueue(ctx, nil, hooks...)
}

// outwardEvent is a domain event as others receive it.
type outwardEvent struct {
	id, app, user string
	typ           event.Type
	payload       []byte
}

// outward returns the event others receive of ev, and false for an event
// that stays inside bell.
func outward(ev writ.Event) (outwardEvent, bool, error) {
	var out outwardEvent
	var data any
	switch ev := ev.(type) {
	case *notify.InboxItemAdded:
		it := ev.Item
		out = outwardEvent{id: ev.ID, app: it.App, user: it.UserID, typ: event.InboxCreated}
		data = event.InboxItemData{
			AppID: it.App, UserID: it.UserID, ItemID: it.ID, NotificationID: it.NotificationID, Template: it.Template,
			Category: it.Category, Title: it.Title, Body: it.Body, Data: it.Data, CreateTime: it.CreateTime, UnreadCount: ev.Unread,
		}
	case *notify.InboxRead:
		out = outwardEvent{id: ev.ID, app: ev.App, user: ev.UserID, typ: event.InboxRead}
		data = event.InboxReadData{AppID: ev.App, UserID: ev.UserID, ItemIDs: ev.ItemIDs, All: ev.All, Before: ev.Before, UnreadCount: ev.Unread}
	case *notify.DeliveryFinished:
		out = outwardEvent{id: ev.ID, app: ev.App, user: ev.UserID, typ: event.DeliveryFinished}
		data = event.DeliveryData{
			AppID: ev.App, NotificationID: ev.NotificationID, DeliveryID: ev.Aggregate, UserID: ev.UserID, Template: ev.Template,
			Category: ev.Category, Channel: string(ev.Channel), State: string(ev.State), Reason: ev.Reason, FallbackOf: ev.FallbackOf,
			Attempts: ev.Attempts, FinishTime: ev.At,
		}
	default:
		return out, false, nil
	}
	payload, err := json.Marshal(event.Message[any]{Type: out.typ, Timestamp: ev.OccurredAt().UTC(), Data: data})
	out.payload = payload
	return out, true, err
}

// StreamPublisher makes sure that the stream of the events exists before it
// publishes the first, and tries again on the next publication when it could
// not. A publication that finds no stream, as when it was deleted, makes the
// next one make sure again.
type StreamPublisher struct {
	Next   dove.Publisher
	Ensure func(context.Context) error

	ready atomic.Bool
}

// Publish publishes msgs once the stream exists. Ensure runs without a
// lock: publications that find the stream unchecked at once each check it,
// which is harmless.
func (p *StreamPublisher) Publish(ctx context.Context, msgs ...dove.Message) error {
	if !p.ready.Load() {
		if err := p.Ensure(ctx); err != nil {
			return err
		}
		p.ready.Store(true)
	}
	err := p.Next.Publish(ctx, msgs...)
	if errors.Is(err, jetstream.ErrNoStreamResponse) || errors.Is(err, nats.ErrNoResponders) {
		p.ready.Store(false)
	}
	return err
}

// System returns "nats", for the telemetry of the relay.
func (p *StreamPublisher) System() string { return "nats" }

// EnsureStream creates the stream of the events when there is none, over
// every subject under prefix, kept for maxAge. An existing stream is left as
// its owner configured it.
func EnsureStream(ctx context.Context, js jetstream.JetStream, name, prefix string, maxAge time.Duration) error {
	_, err := js.Stream(ctx, name)
	if !errors.Is(err, jetstream.ErrStreamNotFound) {
		return err
	}
	_, err = js.CreateStream(ctx, jetstream.StreamConfig{
		Name: name, Description: "bell's events: inbox items, read marks and finished deliveries",
		Subjects: []string{prefix + ".>"}, MaxAge: maxAge, Storage: jetstream.FileStorage, Duplicates: 2 * time.Minute,
	})
	if errors.Is(err, jetstream.ErrStreamNameAlreadyInUse) {
		return nil
	}
	return err
}

// Limit is how many notifications one channel sends per window, to one
// recipient or for one app.
type Limit struct {
	Channel notify.Channel `toml:"channel"`
	// Per is recipient or app.
	Per    string        `toml:"per"`
	Limit  int           `toml:"limit"`
	Window time.Duration `toml:"window"`
}

// Limits implements notifications.Limiter with a shared limiter per limit,
// whose counters every replica shares through store.
type Limits struct {
	limits map[notify.Channel][]limiter
}

type limiter struct {
	perApp bool
	*resil.SharedLimiter
}

var _ notifications.Limiter = (*Limits)(nil)

// NewLimits returns the limiters of limits, counting in store.
func NewLimits(store resil.CounterStore, limits []Limit, onStoreError func(error)) (*Limits, error) {
	l := &Limits{limits: map[notify.Channel][]limiter{}}
	for _, x := range limits {
		name := "bell." + string(x.Channel) + "." + x.Per + "." + x.Window.String()
		shared, err := resil.NewSharedLimiter(store, name, resil.SharedLimiterConfig{Limit: x.Limit, Window: x.Window, OnStoreError: onStoreError})
		if err != nil {
			return nil, err
		}
		l.limits[x.Channel] = append(l.limits[x.Channel], limiter{perApp: x.Per == "app", SharedLimiter: shared})
	}
	return l, nil
}

// Allow takes one from each limit of c and reports whether all had one.
func (l *Limits) Allow(ctx context.Context, app string, c notify.Channel, recipient string) bool {
	for _, x := range l.limits[c] {
		key := app + "\x00" + recipient
		if x.perApp {
			key = app
		}
		if !x.Allow(ctx, key) {
			return false
		}
	}
	return true
}
