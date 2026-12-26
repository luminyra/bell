package notifications

import (
	"cmp"
	"context"
	"errors"
	"net/mail"
	"regexp"
	"slices"
	"time"

	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/writ"
)

var phone = regexp.MustCompile(`^\+[1-9][0-9]{6,14}$`)

// chatID is an ID of a person on a chat channel. It leaves out what WeCom
// reads as more than one person: @all and a|b.
var chatID = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.@-]{0,127}$`)

// chatFields are the fields of the API that name a person on each channel.
var chatFields = map[notify.Channel]string{
	notify.WeCom: "recipient.wecom_user_id", notify.DingTalk: "recipient.dingtalk_user_id",
	notify.Feishu: "recipient.feishu_open_id", notify.WeChat: "recipient.wechat_openid",
}

// Draft is what a backend asks to send.
type Draft struct {
	Recipient      notify.Recipient
	Template       string
	Data           map[string]string
	Channels       []notify.Channel
	IdempotencyKey string
	Locale         string
	ExpireTime     time.Time
	// Thread is what the notification asks for, until CloseThread closes it.
	Thread notify.Thread
	// Organization limits it to those who manage the credentials of one: see
	// notify.Notification.
	Organization string
}

// SendNotification accepts a notification of App. A draft whose
// idempotency key names an earlier notification of App returns that one. One
// for a user that ward deleted is notify.ErrUserDeleted, and one of a round
// that was closed is notify.ErrThreadClosed.
type SendNotification struct {
	App string
	Draft
	// now is when the call was made, for the expire time; zero is now.
	now time.Time
	// ward says that ward handed the mail over, which alone may use the
	// templates of its mail and has bounds of its own for the data.
	ward bool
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
	case r.UserID == "" && r.Email == "" && r.Phone == "" && len(r.Chats) == 0:
		return notify.Invalid("recipient", "Name a user, an email address, a phone number, or a person or group on a chat channel.")
	case len(r.UserID) > MaxUserID:
		return notify.Invalid("recipient.user_id", "The user ID is too long.")
	case r.Phone != "" && !phone.MatchString(r.Phone):
		return notify.Invalid("recipient.phone", "The phone number must be in E.164 form, such as +8613800138000.")
	case d.Template == "":
		return notify.Invalid("template", "Name a template.")
	case len(d.IdempotencyKey) > MaxIdempotencyKey:
		return notify.Invalid("idempotency_key", "The idempotency key is too long.")
	case !d.ExpireTime.IsZero() && !d.ExpireTime.After(now):
		return notify.Invalid("expire_time", "The expire time has passed.")
	}
	if r.Email != "" {
		if !validEmail(r.Email) {
			return notify.Invalid("recipient.email", "The email address is invalid.")
		}
	}
	for _, ch := range notify.Chats {
		x, ok := r.Chats[ch]
		switch {
		case !ok:
		case x.ID != "" && x.Group != "":
			return notify.Invalid("recipient."+string(ch)+"_group", "Name a person or a group on a channel, not both.")
		case x.Group == "" && !chatID.MatchString(x.ID):
			return notify.Invalid(chatFields[ch], "The ID may have up to 128 letters, digits and the characters _ - . @, and does not start with . or @.")
		}
	}
	if !c.ward {
		if err := cmp.Or(checkWardTemplate(d.Template), CheckData(d.Data)); err != nil {
			return err
		}
	}
	for _, c := range d.Channels {
		if !c.Valid() {
			return notify.Invalid("channels", "Unknown channel.")
		}
	}
	return (notify.Preferences{Locale: d.Locale}).Validate()
}

func validEmail(s string) bool {
	a, err := mail.ParseAddress(s)
	return err == nil && a.Address == s
}

// CheckData checks the number and size of a notification's data values.
func CheckData(data map[string]string) error {
	if len(data) > MaxData {
		return notify.Invalid("data", "There are too many data values.")
	}
	size := 0
	for k, v := range data {
		size += len(k) + len(v)
	}
	if size > MaxDataBytes {
		return notify.Invalid("data", "The data values are too large.")
	}
	return nil
}

type sendNotification struct{ s *Service }

func (h sendNotification) Handle(ctx context.Context, c SendNotification) (Sent, error) {
	s, d := h.s, c.Draft
	if !s.admits(notify.Notification{App: c.App, Recipient: d.Recipient, Template: d.Template, Data: d.Data, Thread: d.Thread}) {
		return Sent{}, notify.Invalid("template", "Operators sign in to this app. bell tells them of what waits for them in the platform's services, and takes nothing else for them.")
	}
	if s.app(c.App).Unusable {
		return Sent{}, notify.ErrAppUnusable
	}
	d.Thread = d.Thread.Round()
	if user := d.Recipient.UserID; user != "" {
		if deleted, err := s.Store.UserDeleted(ctx, c.App, user); err != nil || deleted {
			return Sent{}, cmp.Or(err, notify.ErrUserDeleted)
		}
	}
	if d.Thread.Key != "" {
		if closed, err := s.Store.ThreadClosed(ctx, c.App, d.Thread); err != nil || closed {
			return Sent{}, cmp.Or(err, notify.ErrThreadClosed)
		}
	}
	live, err := h.template(ctx, c)
	if d.IdempotencyKey != "" && (errors.Is(err, notify.ErrUnknownTemplate) || errors.Is(err, notify.ErrInvalid)) {
		// The template may have changed since the first call of the key.
		n, ferr := s.Store.ByIdempotencyKey(ctx, c.App, d.IdempotencyKey)
		if !errors.Is(ferr, notify.ErrNotFound) {
			return Sent{Notification: n, Duplicate: ferr == nil}, ferr
		}
	}
	if err != nil {
		return Sent{}, err
	}
	t := live.Template
	n := notify.Notification{
		ID: newID(), App: c.App, Recipient: d.Recipient, Template: t.Name, TemplateVersion: live.Version, Category: t.Category, Data: d.Data,
		Channels: distinct(d.Channels), Locale: d.Locale, IdempotencyKey: d.IdempotencyKey,
		State: notify.NotificationAccepted, CreateTime: s.now(), ExpireTime: d.ExpireTime.UTC(), Thread: d.Thread, Organization: d.Organization,
	}
	n, duplicate, err := s.Store.CreateNotification(ctx, n)
	if err != nil || duplicate {
		return Sent{Notification: n, Duplicate: duplicate}, err
	}
	writ.Raise(ctx, notify.NewAccepted(n))
	return Sent{Notification: n}, nil
}

// template returns the live template of c, which has the channels and whose
// app has the group robots that c names.
func (h sendNotification) template(ctx context.Context, c SendNotification) (templates.Resolved, error) {
	live, err := h.s.Templates.Live(ctx, c.App, c.Template)
	if err != nil {
		return live, err
	}
	reachable := live.Reachable(live.Template)
	for _, ch := range c.Channels {
		if !slices.Contains(reachable, ch) {
			return live, notify.Invalid("channels", "Each channel must be one of the template's.")
		}
	}
	for _, ch := range notify.Chats {
		if g := c.Recipient.Chats[ch].Group; g != "" && !slices.Contains(h.s.app(c.App).Chats[ch].Groups, g) {
			return live, notify.Invalid("recipient."+string(ch)+"_group", "The app has no group robot of that name.")
		}
	}
	return live, nil
}
