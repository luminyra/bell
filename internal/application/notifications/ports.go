// Package notifications is bell's use cases: accepting notifications,
// planning their channels, delivering them with retries and fallbacks, and
// users' inboxes and preferences.
package notifications

import (
	"context"
	"errors"
	"time"

	"github.com/luminyra/bell/api/event"
	"github.com/luminyra/bell/internal/adapter/sms"
	"github.com/luminyra/bell/internal/adapter/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/dove"
	"github.com/luminyra/hail"
)

// Store keeps notifications, deliveries, inboxes and preferences.
type Store interface {
	// Tx runs fn in a transaction, which the context passed to fn carries
	// to the other methods.
	Tx(ctx context.Context, fn func(ctx context.Context) error) error
	// CreateNotification stores n, or, when n's idempotency key names an
	// earlier notification of its app, returns that one with true.
	CreateNotification(ctx context.Context, n notify.Notification) (notify.Notification, bool, error)
	// Notification returns a notification with its deliveries, or
	// notify.ErrNotFound.
	Notification(ctx context.Context, id string) (notify.Notification, error)
	// SetState records how far a notification has gone and the locale it is
	// worded in.
	SetState(ctx context.Context, id string, state notify.State, locale string) error
	AddDeliveries(ctx context.Context, ds ...notify.Delivery) error
	// Delivery returns a delivery, or notify.ErrNotFound.
	Delivery(ctx context.Context, id string) (notify.Delivery, error)
	// SMSByProvider returns the text of app that the provider calls id and
	// that waits for its report, or notify.ErrNotFound.
	SMSByProvider(ctx context.Context, app, id string) (notify.Delivery, error)
	// SentSMS returns up to limit texts of app that wait for their report
	// and were sent since since, the oldest first.
	SentSMS(ctx context.Context, app string, since time.Time, limit int) ([]notify.Delivery, error)
	// SaveDelivery updates what became of a delivery.
	SaveDelivery(ctx context.Context, d notify.Delivery) error
	// Preferences returns a user's preferences, empty when they set none.
	Preferences(ctx context.Context, app, user string) (notify.Preferences, error)
	SavePreferences(ctx context.Context, app, user string, p notify.Preferences) error
	AddInboxItem(ctx context.Context, item notify.InboxItem) error
	// Inbox lists a user's items, newest first.
	Inbox(ctx context.Context, app, user string, q InboxQuery) ([]notify.InboxItem, error)
	UnreadCount(ctx context.Context, app, user string) (int64, error)
	// MarkRead marks the user's unread items of ids read at at, and returns
	// the IDs it marked.
	MarkRead(ctx context.Context, app, user string, ids []string, at time.Time) ([]string, error)
	// MarkAllRead marks the user's unread items created up to before, or all
	// of them when before is zero, read at at, and returns how many.
	MarkAllRead(ctx context.Context, app, user string, before, at time.Time) (int64, error)
	// Housekeep deletes the notifications, with their deliveries, created
	// before notifications, and the read inbox items read before inbox.
	Housekeep(ctx context.Context, notifications, inbox time.Time) (int64, error)
}

// InboxQuery selects a page of an inbox.
type InboxQuery struct {
	UnreadOnly bool
	// Before, when not zero, is the item after which the page starts: the
	// last of the previous page.
	Before Cursor
	Limit  int
}

// Cursor is a position in an inbox: an item's creation time and ID.
type Cursor struct {
	Time time.Time
	ID   string
}

// Stager stages messages for the outbox relay, in the transaction of the
// context, and wakes the relay once it commits.
type Stager interface {
	Stage(ctx context.Context, msgs ...dove.Message) error
}

// Contact is what ward knows of a user.
type Contact struct {
	// Found is false for a user ward does not have.
	Found    bool
	Disabled bool
	// Email and Phone are empty when the user has none, or has not verified
	// it.
	Email string
	Phone string
}

// Directory looks users up in ward.
type Directory interface {
	Contact(ctx context.Context, app, user string) (Contact, error)
}

// Senders send on each channel but the inbox. Their errors match ErrRefused
// for a notification the channel will never take, and ErrNoDevices for a
// user without a device to push to; any other error is tried again.
type Senders interface {
	Email(ctx context.Context, app, to string, c templates.Content, id string) error
	SMS(ctx context.Context, app string, m sms.Message) (string, error)
	Push(ctx context.Context, app, user string, c templates.Content, n notify.Notification) error
	// Webhook queues e for the app's endpoint, in the transaction of ctx.
	Webhook(ctx context.Context, app string, e hail.Event) error
}

// Limiter says whether a notification may be sent on a channel now: it takes
// one from each limit of the channel, per recipient and per app.
type Limiter interface {
	Allow(ctx context.Context, app string, c notify.Channel, recipient string) bool
}

// Events stage inbox events for other services, in the transaction of the
// context.
type Events interface {
	Publish(ctx context.Context, app, user string, t event.Type, data any) error
}

// The errors that Senders return.
var (
	ErrRefused   = errors.New("notifications: refused")
	ErrNoDevices = errors.New("notifications: no devices")
)

// App is what the service knows of an app's configuration.
type App struct {
	// DefaultLocale words notifications for users who chose no language.
	DefaultLocale string
	// The channels the app has a provider for. The inbox always works.
	Email, SMS, Push, Webhook bool
	// SMSCountries, when not empty, are the calling codes, such as +86,
	// that texts may go to.
	SMSCountries []string
}

func (a App) has(c notify.Channel) bool {
	switch c {
	case notify.Email:
		return a.Email
	case notify.SMS:
		return a.SMS
	case notify.Push:
		return a.Push
	case notify.Webhook:
		return a.Webhook
	}
	return true
}
