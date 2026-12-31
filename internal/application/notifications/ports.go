// Package notifications is bell's use cases: accepting notifications,
// planning their channels, delivering them with retries and fallbacks, and
// users' inboxes and preferences.
//
// Each change is a github.com/luminyra/writ command in a file of its own
// (send.go, finish_delivery.go, mark_read.go, ...): an input that
// validates itself and a handler that writes through the [Store]. The
// handlers raise what happened as domain events: deliveries, which are
// versioned aggregates, record theirs and the Store tracks them as it
// saves; the others are raised with writ.Raise. [Service] builds the
// commands once, in its Layers, writ.Validate and its Commit layer, which
// runs each command in a transaction and stages the integration messages
// of its events in the same one: [Messages] maps those of bell's own work
// to the work outbox, and package outbound maps the others to NATS and the
// apps' webhooks. Reads are writ queries in the same Layers.
//
// The relay's two jobs, [Service.Plan] and [Service.Deliver], call
// ward and the providers outside any transaction and then run the command
// that records what they found or did. A delivery loaded before a send is
// saved only if nothing else ended it meanwhile.
package notifications

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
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
	// UserDeleted reports whether DeleteUser was called for the user, and
	// holds off a call of it until the transaction ends when it was not.
	UserDeleted(ctx context.Context, app, user string) (bool, error)
	// DeleteUser deletes what is kept of a user and remembers for good that
	// they are deleted, in the transaction of ctx.
	DeleteUser(ctx context.Context, u DeletedUser) (Erased, error)
	// ThreadClosed reports whether CloseThread closed the round of t, and
	// holds off its closing until the transaction ends when it did not.
	ThreadClosed(ctx context.Context, app string, t notify.Thread) (bool, error)
	// CloseThread closes the round of t and those before it at at, in the
	// transaction of ctx: their notifications expire. It returns those, and
	// their inbox items as they were. With a user it closes the round for
	// them alone.
	CloseThread(ctx context.Context, app string, t notify.Thread, user string, at time.Time) ([]notify.Notification, []notify.InboxItem, error)
	// OverdueThreads returns up to limit rounds whose time was over at at
	// and that inboxes still show as open, each up to its latest, in order
	// and after the round of after.
	OverdueThreads(ctx context.Context, at time.Time, after Ask, limit int) ([]Ask, error)
	// RestrictedAsks returns the open rounds at at, by user, that only the
	// credential managers of an organization may see.
	//
	// Those of sources, as notify.Thread.Source names them, are among them too:
	// only the holders of some roles may see them, and nothing but an event ends
	// them.
	RestrictedAsks(ctx context.Context, at time.Time, sources []string) ([]Ask, error)
	// CloseInboxItem saves the words and the outcome of a closed item.
	CloseInboxItem(ctx context.Context, item notify.InboxItem) error
	// ByIdempotencyKey returns the notification of app that key names, with
	// its deliveries, or notify.ErrNotFound.
	ByIdempotencyKey(ctx context.Context, app, key string) (notify.Notification, error)
	// Notification returns a notification with its deliveries, or
	// notify.ErrNotFound.
	Notification(ctx context.Context, id string) (notify.Notification, error)
	// SetState moves a notification from one state to another and records
	// the locale it is worded in, or returns writ.ErrConflict when it is no
	// longer in from.
	SetState(ctx context.Context, id string, from, to notify.State, locale string) error
	// ClearData deletes the data of a notification.
	ClearData(ctx context.Context, id string) error
	// ClearExpired deletes the data of the notifications of templates that
	// expired before before, and returns how many had any.
	ClearExpired(ctx context.Context, templates []string, before time.Time) (int64, error)
	// DeleteNotifications deletes the notifications of templates made before
	// before, with their deliveries, and returns how many there were.
	DeleteNotifications(ctx context.Context, templates []string, before time.Time) (int64, error)
	// AddDeliveries stores new deliveries and tracks them with writ.Track.
	AddDeliveries(ctx context.Context, ds ...*notify.Delivery) error
	// AddResend stores a delivery that sends another again and tracks it, or
	// reports false when the other was sent again before.
	AddResend(ctx context.Context, d *notify.Delivery) (bool, error)
	// Delivery returns a delivery, or notify.ErrNotFound.
	Delivery(ctx context.Context, id string) (notify.Delivery, error)
	// SMSByProvider returns the text of app that the provider calls id and
	// that waits for its report, or notify.ErrNotFound.
	SMSByProvider(ctx context.Context, app, id string) (notify.Delivery, error)
	// SentSMS returns up to limit texts of app that wait for their report
	// and were sent since since, the oldest first, after the text at after
	// unless it is zero.
	SentSMS(ctx context.Context, app string, since time.Time, after Cursor, limit int) ([]notify.Delivery, error)
	// SaveDelivery updates what became of a delivery where it still has the
	// version it was loaded at, and tracks it with writ.Track, or returns
	// writ.ErrConflict.
	SaveDelivery(ctx context.Context, d *notify.Delivery) error
	// OpenDelivery keeps d from being ended, and its notification from
	// expiring early and from being deleted, until the transaction ends, and
	// returns when the notification expires. It returns writ.ErrConflict for
	// a delivery that is gone or ended.
	OpenDelivery(ctx context.Context, d *notify.Delivery) (time.Time, error)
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
	// Housekeep deletes the notifications, with their deliveries, and the
	// records of test sends created before notifications, the marks of
	// threads closed before it, and the read inbox
	// items read before inbox.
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

// Contact is what ward knows of a user.
type Contact struct {
	// Found is false for a user ward does not have.
	Found    bool
	Disabled bool
	// Email and Phone are empty when the user has none, or has not verified
	// it.
	Email string
	Phone string
	// WeChat is the user's openid for the app's Official Account, when it
	// was asked for.
	WeChat string
}

// Templates are the templates that word notifications: an app's own in the
// database, else those of the configuration, as *catalog.Service finds them.
type Templates interface {
	// Live returns the template named name that words app's notifications
	// from now on, or notify.ErrUnknownTemplate.
	Live(ctx context.Context, app, name string) (templates.Resolved, error)
	// At returns the version of it that a notification was accepted with.
	At(ctx context.Context, app, name string, version int) (templates.Resolved, error)
}

// ErrUnanswered says that ward gave no answer: it is down, out of reach or
// busy, and will answer later.
var ErrUnanswered = errors.New("ward did not answer")

// ErrWardKey says that bell cannot ask ward about an app's users until an
// operator sets another key: ward refuses the one it has, such as one that was
// revoked, or the stored one cannot be used.
var ErrWardKey = errors.New("ward takes no key that bell has of the app")

// Directory looks users up in ward. An error matches ErrUnanswered when it was
// ward that gave no answer, and ErrWardKey when the app's key is to blame.
type Directory interface {
	Contact(ctx context.Context, app, user string) (Contact, error)
	// WeChatOpenID returns the openid of user for the Official Account whose
	// AppID is account, or "" when ward has none.
	WeChatOpenID(ctx context.Context, app, user, account string) (string, error)
	// ManagesCredentials reports whether user manages the credentials of an
	// organization of app. It takes everyone to when bell may not ask ward
	// about app.
	ManagesCredentials(ctx context.Context, app, organization, user string) (bool, error)
	// HoldsRole reports whether user holds any of roles in app, with the same
	// exception.
	HoldsRole(ctx context.Context, app, user string, roles []string) (bool, error)
}

// Senders send on each channel but the inbox. Their errors match ErrRefused
// for a notification the channel will never take, and ErrNoDevices for a
// user without a device to push to, and ErrUnanswered and ErrWardKey as those of Directory do;
// any other error is tried again.
type Senders interface {
	// Email returns the Message-ID that the mail server gave the mail, or ""
	// when it named none.
	Email(ctx context.Context, app, to string, c templates.Content, id string) (string, error)
	SMS(ctx context.Context, app string, m SMSMessage) (string, error)
	Push(ctx context.Context, app, user string, c templates.Content, n notify.Notification) error
	// Chat sends on one of the chat channels.
	Chat(ctx context.Context, app string, c notify.Channel, m ChatMessage) (string, error)
	// Webhook queues e for the app's endpoint, in the transaction of ctx.
	Webhook(ctx context.Context, app string, e hail.Event) error
}

// SMSMessage is one text to one phone number.
type SMSMessage struct {
	// To is a phone number in E.164 form, such as +8613800138000.
	To string
	// Text is the whole message, for a provider that takes free text.
	Text string
	// Template names the provider's approved template, for one that sends
	// those in place of free text.
	Template string
	// Params are the values of the template, in its order: a provider takes
	// them by name or by position.
	Params []Param
}

// ChatMessage is one message to one person or one group.
type ChatMessage struct {
	// ID identifies the message, so that a platform that takes one can drop
	// a second message with the same ID, as when an answer was lost.
	ID string
	// To is the person, by the platform's ID. Empty for a group.
	To string
	// Group names one of the configured group robots. Empty for a person.
	Group string
	// Text is the message, in plain text. WeChat sends none.
	Text string
	// Template, URL and Params are a WeChat template message's: the template's
	// ID, the page it opens, and the values of its keywords.
	Template string
	URL      string
	Params   []Param
}

// Param is a named value of a provider's template.
type Param struct {
	Name  string
	Value string
}

// SMSReport is what a provider says became of a text: it reached the phone,
// or it never will.
type SMSReport struct {
	// ProviderID is the ID that Senders.SMS returned.
	ProviderID string
	Delivered  bool
	// Code is the provider's reason for a failure.
	Code string
}

// SentSMS is a text that waits for its report.
type SentSMS struct {
	ProviderID string
	// To is the number it went to, in E.164 form.
	To string
	// Time is when the provider took it.
	Time time.Time
}

// SMSPoller asks a provider what became of texts. It returns reports only
// for texts that reached their end; the others are asked about again later.
// A text it cannot ask about does not keep it from asking about the others:
// it returns the reports it got with the errors, joined.
type SMSPoller interface {
	Poll(ctx context.Context, sent []SentSMS) ([]SMSReport, error)
}

// Limiter says whether a notification may be sent on a channel now: it takes
// one from each limit of the channel, per recipient and per app.
type Limiter interface {
	Allow(ctx context.Context, app string, c notify.Channel, recipient string) bool
}

// The errors that Senders return.
var (
	ErrRefused   = errors.New("notifications: refused")
	ErrNoDevices = errors.New("notifications: no devices")
	// ErrNotSent marks a failure from before the provider had the message, such
	// as a mail server that never greeted. It is no other kind of error: what
	// may pass is still tried again.
	ErrNotSent = errors.New("notifications: not sent")
	// ErrUnusable says that the settings of the channel, or of the app, cannot
	// be used now. What needs them waits, and counts no attempt.
	ErrUnusable = errors.New("notifications: the settings cannot be used")
)

// Apps are the apps that bell serves, as they are set up now.
type Apps interface {
	// App returns an app, and false for one that bell does not serve. One that
	// is turned off is still served, without any channel.
	App(id string) (App, bool)
}

// AppMap is Apps that do not change.
type AppMap map[string]App

// App returns an app.
func (m AppMap) App(id string) (App, bool) { a, ok := m[id]; return a, ok }

// App is what the service knows of an app's settings.
type App struct {
	// DefaultLocale words notifications for users who chose no language.
	DefaultLocale string
	// Unusable says that the settings of the app cannot be read, and that none
	// from before are known. What was accepted waits, and nothing more is.
	Unusable bool
	// The channels that the app has set up and turned on.
	Email, SMS, Push, Webhook bool
	// NoInbox says that the app has turned its inbox off.
	NoInbox bool
	// SMSCountries, when not empty, are the calling codes, such as +86,
	// that texts may go to.
	SMSCountries []string
	// Chats are the chat channels that are set up and turned on.
	Chats map[notify.Channel]ChatApp
}

// ChatApp is what the service knows of an app's chat channel.
type ChatApp struct {
	// People says that messages can be sent to people.
	People bool
	// Groups are the names of the group robots.
	Groups []string
	// Account is the AppID of the WeChat Official Account.
	Account string
}

// reaches reports whether a can send to c, someone or no one yet.
func (a ChatApp) reaches(c notify.Chat) bool {
	if c.Group != "" {
		return slices.Contains(a.Groups, c.Group)
	}
	return a.People
}

// texts reports whether texts may go to number.
func (a App) texts(number string) bool {
	return len(a.SMSCountries) == 0 || slices.ContainsFunc(a.SMSCountries, func(code string) bool {
		return len(number) > len(code) && strings.HasPrefix(number, code)
	})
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
	case notify.Inbox:
		return !a.NoInbox
	}
	if c.Chat() {
		_, ok := a.Chats[c]
		return ok
	}
	return false
}
