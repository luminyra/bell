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
)

// Channels lists every channel.
var Channels = []Channel{Email, SMS, Push, Inbox, Webhook}

// Valid reports whether c is one of Channels.
func (c Channel) Valid() bool { return slices.Contains(Channels, c) }

// Intrusive reports whether c interrupts its recipient, so that it waits for
// the end of quiet hours: push notifications and texts.
func (c Channel) Intrusive() bool { return c == Push || c == SMS }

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
	// ReasonUndelivered is a text the provider took but could not deliver.
	ReasonUndelivered = "undelivered"
)

// Recipient is whom a notification is for: a ward user, or a bare email
// address or phone number.
type Recipient struct {
	UserID string
	Email  string
	Phone  string
}

// Notification is something an app's backend asked bell to tell someone.
type Notification struct {
	ID        string
	App       string
	Recipient Recipient
	Template  string
	Category  string
	Data      map[string]string
	// Channels are those asked for; empty takes the template's.
	Channels []Channel
	// Locale is the language asked for until planned, then the one used.
	Locale         string
	IdempotencyKey string
	State          State
	CreateTime     time.Time
	// ExpireTime, when not zero, is when nothing more of it is sent.
	ExpireTime time.Time
	Deliveries []Delivery
}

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
	// Address is the email address or phone number it goes to.
	Address    string
	Reason     string
	Error      string
	Attempts   int
	ProviderID string
	// FallbackOf is the ID of the delivery it stands in for.
	FallbackOf  string
	CreateTime  time.Time
	UpdateTime  time.Time
	DeliverTime time.Time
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
}

// Mask hides most of an address, for responses and logs: a***@example.com,
// +86*******8000.
func Mask(address string) string {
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
