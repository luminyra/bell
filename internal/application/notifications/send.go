package notifications

import (
	"context"
	"net/mail"
	"regexp"
	"slices"
	"time"

	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/writ"
)

var phone = regexp.MustCompile(`^\+[1-9][0-9]{6,14}$`)

// Draft is what a backend asks to send.
type Draft struct {
	Recipient      notify.Recipient
	Template       string
	Data           map[string]string
	Channels       []notify.Channel
	IdempotencyKey string
	Locale         string
	ExpireTime     time.Time
}

// SendNotification accepts a notification of App. A draft whose
// idempotency key names an earlier notification of App returns that one.
type SendNotification struct {
	App string
	Draft
	// now is when the call was made, for the expire time; zero is now.
	now time.Time
}

// Sent is the accepted notification, or the earlier one of the same
// idempotency key with Duplicate.
type Sent struct {
	Notification notify.Notification
	Duplicate    bool
}

// Validate checks the draft, all but its template.
func (c SendNotification) Validate() error {
	d, now := c.Draft, c.now
	if now.IsZero() {
		now = time.Now()
	}
	r := d.Recipient
	switch {
	case r.UserID == "" && r.Email == "" && r.Phone == "":
		return notify.Invalid("recipient", "Name a user, an email address or a phone number.")
	case len(r.UserID) > MaxUserID:
		return notify.Invalid("recipient.user_id", "The user ID is too long.")
	case r.Phone != "" && !phone.MatchString(r.Phone):
		return notify.Invalid("recipient.phone", "The phone number must be in E.164 form, such as +8613800138000.")
	case d.Template == "":
		return notify.Invalid("template", "Name a template.")
	case len(d.IdempotencyKey) > MaxIdempotencyKey:
		return notify.Invalid("idempotency_key", "The idempotency key is too long.")
	case len(d.Data) > MaxData:
		return notify.Invalid("data", "There are too many data values.")
	case !d.ExpireTime.IsZero() && !d.ExpireTime.After(now):
		return notify.Invalid("expire_time", "The expire time has passed.")
	}
	if r.Email != "" {
		if a, err := mail.ParseAddress(r.Email); err != nil || a.Address != r.Email {
			return notify.Invalid("recipient.email", "The email address is invalid.")
		}
	}
	size := 0
	for k, v := range d.Data {
		size += len(k) + len(v)
	}
	if size > MaxDataBytes {
		return notify.Invalid("data", "The data values are too large.")
	}
	for _, c := range d.Channels {
		if !c.Valid() {
			return notify.Invalid("channels", "Unknown channel.")
		}
	}
	return (notify.Preferences{Locale: d.Locale}).Validate()
}

type sendNotification struct{ s *Service }

func (h sendNotification) Handle(ctx context.Context, c SendNotification) (Sent, error) {
	s, d := h.s, c.Draft
	t, ok := s.Templates.Template(d.Template)
	if !ok {
		return Sent{}, notify.ErrUnknownTemplate
	}
	reachable := s.Templates.Reachable(t)
	for _, ch := range d.Channels {
		if !slices.Contains(reachable, ch) {
			return Sent{}, notify.Invalid("channels", "Each channel must be one of the template's.")
		}
	}
	n := notify.Notification{
		ID: newID(), App: c.App, Recipient: d.Recipient, Template: t.Name, Category: t.Category, Data: d.Data,
		Channels: distinct(d.Channels), Locale: d.Locale, IdempotencyKey: d.IdempotencyKey,
		State: notify.NotificationAccepted, CreateTime: s.now(), ExpireTime: d.ExpireTime.UTC(),
	}
	n, duplicate, err := s.Store.CreateNotification(ctx, n)
	if err != nil || duplicate {
		return Sent{Notification: n, Duplicate: duplicate}, err
	}
	writ.Raise(ctx, notify.NewAccepted(n))
	return Sent{Notification: n}, nil
}
