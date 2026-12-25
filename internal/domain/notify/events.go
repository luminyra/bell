package notify

import (
	"time"
	"uuid"

	"github.com/luminyra/writ"
)

// The names of bell's domain events.
const (
	EventNotificationAccepted = "notification.accepted"
	EventDeliveryPlanned      = "delivery.planned"
	EventDeliveryFinished     = "delivery.finished"
	EventInboxItemAdded       = "inbox.created"
	EventInboxItemClosed      = "inbox.updated"
	EventInboxRead            = "inbox.read"
)

// Accepted tells that a notification was accepted and waits to be
// planned. A notification is not an aggregate of its own: its state
// moves once, from accepted, so the command that accepts it raises the
// event with writ.Raise.
type Accepted struct {
	writ.EventMeta
}

// NewAccepted returns the event of n's acceptance.
func NewAccepted(n Notification) *Accepted {
	return &Accepted{writ.EventMeta{Name: EventNotificationAccepted, Aggregate: n.ID, At: n.CreateTime}}
}

// DeliveryPlanned tells that a pending delivery waits to be made, at
// DeliverAt when that is not zero.
type DeliveryPlanned struct {
	writ.EventMeta
	DeliverAt time.Time
}

// DeliveryFinished tells that a delivery ended. ID identifies the event
// for those who receive it; the rest is what they are told.
type DeliveryFinished struct {
	writ.EventMeta
	ID             string
	App            string
	UserID         string
	NotificationID string
	Template       string
	Category       string
	Channel        Channel
	State          DeliveryState
	Reason         string
	FallbackOf     string
	Attempts       int
}

// InboxItemAdded tells that an item was put in a user's inbox, which then
// had Unread unread items.
type InboxItemAdded struct {
	writ.EventMeta
	ID     string
	Item   InboxItem
	Unread int64
}

// ItemAdded returns the event of item put in an inbox with unread unread
// items.
func ItemAdded(item InboxItem, unread int64) *InboxItemAdded {
	return &InboxItemAdded{
		Name: EventInboxItemAdded, Aggregate: item.ID, At: item.CreateTime,
		ID: uuid.NewV7().String(), Item: item, Unread: unread,
	}
}

// InboxItemClosed tells that what an item of a user's inbox asked for was
// settled. Item is as it now is, reworded.
type InboxItemClosed struct {
	writ.EventMeta
	ID     string
	Item   InboxItem
	Unread int64
}

// ItemClosed returns the event of item closed in an inbox with unread
// unread items.
func ItemClosed(item InboxItem, unread int64) *InboxItemClosed {
	return &InboxItemClosed{
		Name: EventInboxItemClosed, Aggregate: item.ID, At: item.CloseTime,
		ID: uuid.NewV7().String(), Item: item, Unread: unread,
	}
}

// InboxRead tells that items of a user's inbox were marked read: ItemIDs,
// or with All every item created up to Before, or all of them when Before
// is zero. The inbox then had Unread unread items.
type InboxRead struct {
	writ.EventMeta
	ID      string
	App     string
	UserID  string
	ItemIDs []string
	All     bool
	Before  time.Time
	Unread  int64
}

// Read returns the event of items of user's inbox in app marked read at at.
func Read(app, user string, ids []string, all bool, before time.Time, unread int64, at time.Time) *InboxRead {
	return &InboxRead{
		Name: EventInboxRead, Aggregate: app + "/" + user, At: at,
		ID: uuid.NewV7().String(), App: app, UserID: user, ItemIDs: ids, All: all, Before: before, Unread: unread,
	}
}

// NewDelivery returns a pending delivery of the notification on c, created
// at at. Plan it once it is decided whether to make it.
func NewDelivery(id, notification string, c Channel, at time.Time) Delivery {
	return Delivery{Root: writ.NewRoot(id), NotificationID: notification, Channel: c, State: Pending, CreateTime: at, UpdateTime: at}
}

// Skip leaves a new delivery unmade, for reason.
func (d *Delivery) Skip(reason string) { d.State, d.Reason = Skipped, reason }

// Plan records that a pending delivery waits to be made, at DeliverTime
// when that is not zero. A skipped delivery records nothing.
func (d *Delivery) Plan() {
	if d.State == Pending {
		d.Record(&DeliveryPlanned{Name: EventDeliveryPlanned, At: d.CreateTime, DeliverAt: d.DeliverTime})
	}
}

// Retry records an attempt that failed with cause and may pass, at at.
func (d *Delivery) Retry(cause string, at time.Time) { d.Error, d.UpdateTime = cause, at }

// Finish ends the delivery of n in state, for reason, at at. cause, when
// not empty, is the error that ended it; a sent or delivered one has no
// error left. It records DeliveryFinished.
func (d *Delivery) Finish(n Notification, state DeliveryState, reason, cause string, at time.Time) {
	d.State, d.Reason, d.UpdateTime = state, reason, at
	if cause != "" || state == Sent || state == Delivered {
		d.Error = cause
	}
	d.Record(&DeliveryFinished{
		Name: EventDeliveryFinished, At: at,
		ID: uuid.NewV7().String(), App: n.App, UserID: n.Recipient.UserID, NotificationID: n.ID, Template: n.Template,
		Category: n.Category, Channel: d.Channel, State: state, Reason: reason, FallbackOf: d.FallbackOf, Attempts: d.Attempts,
	})
}
