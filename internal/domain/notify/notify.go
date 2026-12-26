// Package notify is bell's domain: notifications, their deliveries on each
// channel, inbox items and users' preferences.
package notify

import (
	"slices"
	"strings"
	"time"

	"github.com/luminyra/writ"
)

// Channel is a way a notification reaches someone.
type Channel string

// The channels.
const (
	Email   Channel = "email"
	SMS     Channel = "sms"
	Push    Channel = "push"
	Inbox   Channel = "inbox"
	Webhook Channel = "webhook"
	// WeCom, DingTalk and Feishu (or Lark) are messages in the chat of the
	// recipient's company, to a person or a group.
	WeCom    Channel = "wecom"
	DingTalk Channel = "dingtalk"
	Feishu   Channel = "feishu"
	// WeChat is a template message of a WeChat Official Account.
	WeChat Channel = "wechat"
)

// Channels lists every channel.
var Channels = []Channel{Email, SMS, Push, Inbox, Webhook, WeCom, DingTalk, Feishu, WeChat}

// Chats lists the channels that Recipient.Chats names someone on.
var Chats = []Channel{WeCom, DingTalk, Feishu, WeChat}

// Valid reports whether c is one of Channels.
func (c Channel) Valid() bool { return slices.Contains(Channels, c) }

// Intrusive reports whether c interrupts its recipient, so that it waits for
// the end of quiet hours: push notifications, texts and chat messages.
func (c Channel) Intrusive() bool { return c == Push || c == SMS || c.Chat() }

// Chat reports whether c is one of Chats.
func (c Channel) Chat() bool { return slices.Contains(Chats, c) }

// NeedsUser reports whether c reaches only a ward user, never a bare
// address.
func (c Channel) NeedsUser() bool { return c == Push || c == Inbox }

// State is how far a notification has gone.
type State string

// The states of a notification.
const (
	// NotificationAccepted is a notification not yet planned.
	NotificationAccepted State = "accepted"
	// NotificationPlanned is a notification with a delivery per channel.
	NotificationPlanned State = "planned"
	// NotificationFailed is a notification whose planning failed for good.
	NotificationFailed State = "failed"
)

// DeliveryState is what became of a notification on one channel.
type DeliveryState string

// The states of a delivery.
const (
	Pending   DeliveryState = "pending"
	Sent      DeliveryState = "sent"
	Delivered DeliveryState = "delivered"
	Failed    DeliveryState = "failed"
	Skipped   DeliveryState = "skipped"
	Throttled DeliveryState = "throttled"
	Expired   DeliveryState = "expired"
)

// Final reports whether nothing more happens to a delivery in s. A sent
// webhook still becomes delivered or failed.
func (s DeliveryState) Final() bool { return s != Pending }

// Failing reports whether a delivery in s did not reach its recipient, so
// that its fallback, if any, is tried.
func (s DeliveryState) Failing() bool { return s == Failed || s == Skipped || s == Expired }

// The reasons of skipped and failed deliveries.
const (
	ReasonOptedOut      = "opted_out"
	ReasonNoAddress     = "no_address"
	ReasonNoDevices     = "no_devices"
	ReasonNotConfigured = "not_configured"
	ReasonUnknownUser   = "unknown_user"
	ReasonRefused       = "refused"
	ReasonError         = "error"
	ReasonRateLimited   = "rate_limited"
	ReasonExpired       = "expired"
	ReasonCountry       = "country_not_allowed"
	// ReasonNotAllowed is a notification whose recipient may no longer see
	// what it says: see Notification.Organization.
	ReasonNotAllowed = "not_allowed"
	// ReasonUndelivered is a text the provider took but could not deliver.
	ReasonUndelivered = "undelivered"
)

// Recipient is whom a notification is for: a ward user, or a bare email
// address, phone number or chat.
type Recipient struct {
	UserID string
	Email  string
	Phone  string
	// Chats names whom to reach on each of the chat channels.
	Chats map[Channel]Chat
}

// Chat is someone on a chat channel: a person or a group.
type Chat struct {
	// ID is the person's: a WeCom or DingTalk user ID, a Feishu open_id or a
	// WeChat openid.
	ID string `json:"id,omitempty"`
	// Group is the name of a group robot in the app's configuration.
	Group string `json:"group,omitempty"`
}

// groupPrefix begins the address of a group. No ID of a person holds a
// colon.
const groupPrefix = "group:"

// Address returns c as the address of a delivery, empty for no one.
func (c Chat) Address() string {
	if c.Group != "" {
		return groupPrefix + c.Group
	}
	return c.ID
}

// ChatAt returns the chat at the address of a delivery.
func ChatAt(address string) Chat {
	if group, ok := strings.CutPrefix(address, groupPrefix); ok {
		return Chat{Group: group}
	}
	return Chat{ID: address}
}

// Notification is something an app's backend asked bell to tell someone.
type Notification struct {
	ID        string
	App       string
	Recipient Recipient
	Template  string
	// TemplateVersion is the published version of the template in the
	// database that words it, chosen when it was accepted; 0 is the template
	// of the configuration.
	TemplateVersion int
	Category        string
	Data            map[string]string
	// Channels are those asked for; empty takes the template's.
	Channels []Channel
	// Locale is the language asked for until planned, then the one used.
	Locale         string
	IdempotencyKey string
	State          State
	CreateTime     time.Time
	// ExpireTime, when not zero, is when nothing more of it is sent.
	ExpireTime time.Time
	// Thread is what the notification asks for, when that is settled at some
	// time; zero for one that only tells something.
	Thread Thread
	// Organization, when set, says that only those who manage the credentials
	// of this organization may see it, which is checked before each delivery.
	Organization string
	Deliveries   []Delivery
}

// Thread is something that is asked for, perhaps in several rounds and of
// several people, until it is settled: an approval, say. Closing it at a
// time closes the notifications of that round and of those before.
type Thread struct {
	// Key names it within its app. Empty is none.
	Key string
	// Time is when the round began.
	Time time.Time
}

// Round returns t with its time as a store keeps it, in microseconds, so
// that the times of one round compare equal.
func (t Thread) Round() Thread {
	t.Time = t.Time.UTC().Truncate(time.Microsecond)
	return t
}

// Source is the service that asks, which the key begins with, before a colon.
func (t Thread) Source() string {
	source, _, _ := strings.Cut(t.Key, ":")
	return source
}

// Outcome is what came of what an inbox item asked for.
type Outcome string

// The outcomes.
const (
	Approved   Outcome = "approved"
	Denied     Outcome = "denied"
	Lapsed     Outcome = "expired"
	Superseded Outcome = "superseded"
	// Canceled is a request that went before anybody decided.
	Canceled Outcome = "canceled"
	// Dismissed is a report that was found to need nothing, and Upheld one that
	// something was done about.
	Dismissed Outcome = "dismissed"
	Upheld    Outcome = "upheld"
	// Withdrawn is what a user may no longer decide, while others may.
	Withdrawn Outcome = "withdrawn"
)

// Expired reports whether n can no longer be sent at now.
func (n Notification) Expired(now time.Time) bool {
	return !n.ExpireTime.IsZero() && !now.Before(n.ExpireTime)
}

// Delivery is a notification on one channel. It is an aggregate with a
// version: the relay, a provider's report and a webhook's outcome may each
// end it, and only the first of them that saves wins. Make one with
// NewDelivery; a store loads one with writ.LoadRoot.
type Delivery struct {
	writ.Root
	NotificationID string
	Channel        Channel
	State          DeliveryState
	// Address is the email address, phone number or chat it goes to.
	Address    string
	Reason     string
	Error      string
	Attempts   int
	ProviderID string
	// FallbackOf is the ID of the delivery it stands in for.
	FallbackOf string
	// ResendOf is the ID of the failed delivery that an operator had sent
	// again as this one.
	ResendOf    string
	CreateTime  time.Time
	UpdateTime  time.Time
	DeliverTime time.Time
}

// Resendable reports whether d, a delivery of n, may be sent again at now:
// it failed, or a rate limit held it back, it was not sent again before,
// and n has not expired and still has its data, which a confidential one
// loses when it ends.
func (d Delivery) Resendable(n Notification, now time.Time) bool {
	return (d.State == Failed || d.State == Throttled) && n.State == NotificationPlanned && !n.Expired(now) && !n.Confidential() &&
		!slices.ContainsFunc(n.Deliveries, func(x Delivery) bool { return x.ResendOf == d.ID() })
}

// InboxItem is a notification in a user's inbox.
type InboxItem struct {
	ID             string
	App            string
	UserID         string
	NotificationID string
	Template       string
	Category       string
	Title          string
	Body           string
	Data           map[string]string
	CreateTime     time.Time
	ReadTime       time.Time
	// ExpireTime, when not zero, is until when the item asks for something.
	ExpireTime time.Time
	// CloseTime is when that was settled, and Outcome how. Both are empty
	// while the item is open.
	CloseTime time.Time
	Outcome   Outcome
}

// Close closes the item at at with outcome o, and reports whether that
// changed it: what closed it first stands, but that an approval may still be
// taken back, and that a decision made in time may become known after it.
func (i *InboxItem) Close(o Outcome, at time.Time) bool {
	late := i.Outcome == Approved && o == Denied || i.Outcome == Lapsed && (o == Approved || o == Denied)
	if !i.CloseTime.IsZero() && !late {
		return false
	}
	i.Outcome, i.CloseTime = o, at
	return true
}

// Mask hides most of an address, for responses and logs: a***@example.com,
// +86*******8000. The name of a group's robot is no one's address and stays.
func Mask(address string) string {
	if strings.HasPrefix(address, groupPrefix) {
		return address
	}
	if local, domain, ok := strings.Cut(address, "@"); ok {
		if local == "" {
			return "***@" + domain
		}
		r := []rune(local)
		return string(r[0]) + "***@" + domain
	}
	r := []rune(address)
	switch {
	case len(r) <= 4:
		return strings.Repeat("*", len(r))
	case len(r) <= 8:
		return strings.Repeat("*", len(r)-2) + string(r[len(r)-2:])
	}
	keep := 3
	if r[0] != '+' {
		keep = 2
	}
	return string(r[:keep]) + strings.Repeat("*", len(r)-keep-4) + string(r[len(r)-4:])
}
