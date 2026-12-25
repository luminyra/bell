package bell

import (
	"context"
	"fmt"

	"github.com/luminyra/bell/event"
	"github.com/luminyra/dove"
	"github.com/luminyra/dove/envelope"
)

// Events are the functions told of what bell sends, by webhook or over NATS:
// Webhook takes them for the one, Dove and NewConsumer for the other.
//
// A function that returns an error makes bell, or the broker, send the event
// again later. The same event may arrive twice, always with the same ID:
// drop one already handled. A nil function drops its events, and so are
// types bell adds later.
type Events struct {
	// AppID is the app that the receiver serves. An event of any other fails
	// with event.ErrMalformed, so that it is logged and dropped. Empty takes
	// the events of every app.
	AppID string
	// InboxCreated is told of an item added to a user's inbox, with the
	// user's unread count: show it to their open sessions.
	InboxCreated func(ctx context.Context, m event.Message[event.InboxItemData]) error
	// InboxUpdated is told of an item of a user's inbox that bell closed and
	// reworded, since what it asked for was settled: show it so, and offer
	// no action on it any more.
	InboxUpdated func(ctx context.Context, m event.Message[event.InboxItemData]) error
	// InboxRead is told of items of a user's inbox marked read.
	InboxRead func(ctx context.Context, m event.Message[event.InboxReadData]) error
	// DeliveryFinished is told of a delivery that came to its end: sent,
	// delivered, failed, skipped, throttled or expired.
	DeliveryFinished func(ctx context.Context, m event.Message[event.DeliveryData]) error
	// Notification is told of a notification for the app's webhook channel:
	// the app delivers it its own way.
	Notification func(ctx context.Context, m event.Message[event.NotificationData]) error
}

// Handle gives the event of body, whose ID is id, to the function of its
// type. A body that is not an event is an error matching event.ErrMalformed.
func (e Events) Handle(ctx context.Context, id string, body []byte) error {
	t, err := event.TypeOf(body)
	if err != nil {
		return fmt.Errorf("bell: %w", err)
	}
	if err := envelope.ForApp(body, e.AppID); err != nil {
		return fmt.Errorf("bell: %w", err)
	}
	switch t {
	case event.InboxCreated:
		return envelope.Deliver(ctx, id, body, e.InboxCreated)
	case event.InboxUpdated:
		return envelope.Deliver(ctx, id, body, e.InboxUpdated)
	case event.InboxRead:
		return envelope.Deliver(ctx, id, body, e.InboxRead)
	case event.DeliveryFinished:
		return envelope.Deliver(ctx, id, body, e.DeliveryFinished)
	case event.Notification:
		return envelope.Deliver(ctx, id, body, e.Notification)
	}
	return nil
}

// Dove returns a dove handler of the events bell publishes to NATS, whose
// message ID is the event's ID. A body that is not an event can never be
// handled, so its error is marked dove.Permanent.
func (e Events) Dove() dove.Handler { return dove.EventHandler(e.Handle, event.ErrMalformed) }

// NewConsumer returns a consumer that gives the events of src to e, such as
// a subscription of dove/nats to Subjects("", app). Start it, or run it with
// srv.
func NewConsumer(src dove.Source, e Events, cfg dove.ConsumerConfig) *dove.Consumer {
	return dove.NewConsumer(src, e.Dove(), cfg)
}

// Subjects returns the NATS subject filter of every event that bell
// publishes of app under prefix, its events.subject_prefix: such as
// bell.events.<app>.>. An empty prefix means event.DefaultSubjectPrefix, and
// an empty app takes every app's.
func Subjects(prefix, app string) string { return event.Subjects(prefix, app) }
