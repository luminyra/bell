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
	"sync"

	"github.com/luminyra/bell/event"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/settings"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/cask"
	"github.com/luminyra/dove"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/hail"
	"github.com/luminyra/resil"
	"github.com/luminyra/writ"
	"github.com/luminyra/writ/writsql"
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

// Messages maps an inbox item, new or closed, a read mark or a finished delivery to its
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
		out = outwardEvent{id: ev.ID, app: ev.Item.App, user: ev.Item.UserID, typ: event.InboxCreated}
		data = itemData(ev.Item, ev.Unread)
	case *notify.InboxItemClosed:
		out = outwardEvent{id: ev.ID, app: ev.Item.App, user: ev.Item.UserID, typ: event.InboxUpdated}
		data = itemData(ev.Item, ev.Unread)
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

func itemData(it notify.InboxItem, unread int64) event.InboxItemData {
	return event.InboxItemData{
		AppID: it.App, UserID: it.UserID, ItemID: it.ID, NotificationID: it.NotificationID, Template: it.Template,
		Category: it.Category, Title: it.Title, Body: it.Body, Data: it.Data, CreateTime: it.CreateTime,
		ExpireTime: it.ExpireTime, CloseTime: it.CloseTime, Outcome: string(it.Outcome), ReadTime: it.ReadTime, UnreadCount: unread,
	}
}

// Limits implements notifications.Limiter with a shared limiter per limit,
// whose counters every replica shares through a store.
type Limits struct {
	store        resil.CounterStore
	of           func(app string) []settings.Limit
	onStoreError func(error)

	mu       sync.Mutex
	limiters map[settings.Limit]*resil.SharedLimiter
}

var _ notifications.Limiter = (*Limits)(nil)

// NewLimits returns the limiters of the limits that of returns for an app,
// counting in store.
func NewLimits(store resil.CounterStore, of func(app string) []settings.Limit, onStoreError func(error)) *Limits {
	return &Limits{store: store, of: of, onStoreError: onStoreError, limiters: map[settings.Limit]*resil.SharedLimiter{}}
}

// limiter returns the one of x. The apps that have the same limit share it,
// each counting on its own.
func (l *Limits) limiter(x settings.Limit) (*resil.SharedLimiter, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if shared, ok := l.limiters[x]; ok {
		return shared, nil
	}
	name := "bell." + string(x.Channel) + "." + x.Per + "." + x.Window.String()
	shared, err := resil.NewSharedLimiter(l.store, name, resil.SharedLimiterConfig{Limit: x.Limit, Window: x.Window, OnStoreError: l.onStoreError})
	if err == nil {
		l.limiters[x] = shared
	}
	return shared, err
}

// Allow takes one from each limit of c and reports whether all had one.
func (l *Limits) Allow(ctx context.Context, app string, c notify.Channel, recipient string) bool {
	for _, x := range l.of(app) {
		if x.Channel != c {
			continue
		}
		limiter, err := l.limiter(x)
		if err != nil {
			l.onStoreError(err) // a limit that was checked when it was saved.
			continue
		}
		key := app + "\x00" + recipient
		if x.Per == "app" {
			key = app
		}
		if !limiter.Allow(ctx, key) {
			return false
		}
	}
	return true
}
