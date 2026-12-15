// Package outbound tells other services what bell did: it stages events in
// the events outbox, which a relay publishes to NATS JetStream, and queues
// those an app's webhook endpoint takes in hail. It also limits how often
// each channel sends, with resil's shared limiters.
package outbound

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/bell/api/event"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/dove"
	"github.com/luminyra/hail"
	"github.com/luminyra/resil"
	"github.com/nats-io/nats.go/jetstream"
)

// Enqueuer queues webhooks in the transaction of the context, as *hail.Queue
// does when given no transaction.
type Enqueuer interface {
	Enqueue(ctx context.Context, tx *sql.Tx, events ...hail.Event) error
}

// Events implements notifications.Events.
type Events struct {
	// Outbox, when set, stages events for NATS in the transaction of the
	// context, as the events outbox's TxPublisher does.
	Outbox dove.Publisher
	// Prefix comes before the app and the type in each subject.
	Prefix string
	// Queue and Accepts send the events that an app's endpoint takes to it.
	Queue   Enqueuer
	Accepts func(app string, t event.Type) bool
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
}

var _ notifications.Events = (*Events)(nil)

// Publish stages an event of type t about user's notifications.
func (e *Events) Publish(ctx context.Context, app, user string, t event.Type, data any) error {
	now := time.Now
	if e.Now != nil {
		now = e.Now
	}
	payload, err := json.Marshal(event.Message[any]{Type: t, Timestamp: now().UTC(), Data: data})
	if err != nil {
		return err
	}
	id := uuid.NewV7().String()
	if e.Outbox != nil {
		err := e.Outbox.Publish(ctx, dove.Message{
			ID: id, Topic: event.Subject(e.Prefix, app, t), Key: app + "\x00" + user, Payload: payload,
			Headers: map[string]string{
				dove.HeaderContentType: "application/json", event.HeaderType: string(t), event.HeaderApp: app, event.HeaderUser: user,
			},
		})
		if err != nil {
			return err
		}
	}
	if e.Queue != nil && e.Accepts != nil && e.Accepts(app, t) {
		return e.Queue.Enqueue(ctx, nil, hail.Event{ID: id, Tenant: app, Key: user, Type: string(t), Payload: payload})
	}
	return nil
}

// StreamPublisher makes sure that the stream of the events exists before it
// publishes the first, and tries again on the next publication when it could
// not.
type StreamPublisher struct {
	Next   dove.Publisher
	Ensure func(context.Context) error

	mu    sync.Mutex
	ready bool
}

// Publish publishes msgs once the stream exists.
func (p *StreamPublisher) Publish(ctx context.Context, msgs ...dove.Message) error {
	p.mu.Lock()
	if !p.ready {
		if err := p.Ensure(ctx); err != nil {
			p.mu.Unlock()
			return err
		}
		p.ready = true
	}
	p.mu.Unlock()
	return p.Next.Publish(ctx, msgs...)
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
