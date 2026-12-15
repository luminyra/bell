package notifications

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/mail"
	"regexp"
	"slices"
	"time"
	"uuid"

	"github.com/luminyra/bell/internal/adapter/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/dove"
)

// The topics of the outbox: a notification to plan, and a delivery to make.
// Each payload is the ID.
const (
	TopicPlan    = "bell.plan"
	TopicDeliver = "bell.deliver"
)

// Limits of a notification.
const (
	MaxData           = 50
	MaxDataBytes      = 16 << 10
	MaxIdempotencyKey = 200
	MaxUserID         = 128
)

// Service is bell's use cases.
type Service struct {
	Store     Store
	Stage     Stager
	Directory Directory
	Senders   Senders
	Templates *templates.Set
	Limits    Limiter
	// Events, when set, are told of inbox changes.
	Events Events
	// Apps are the apps bell serves, by ID.
	Apps map[string]App
	// Now is the clock. Nil means time.Now.
	Now    func() time.Time
	Logger *slog.Logger
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) logger() *slog.Logger { return cmp.Or(s.Logger, slog.Default()) }

func newID() string { return uuid.NewV7().String() }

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

// Send accepts a notification of app and stages its planning. A draft whose
// idempotency key names an earlier notification returns that one with
// true, and stages nothing.
func (s *Service) Send(ctx context.Context, app string, d Draft) (notify.Notification, bool, error) {
	if err := s.validate(d); err != nil {
		return notify.Notification{}, false, err
	}
	t, ok := s.Templates.Template(d.Template)
	if !ok {
		return notify.Notification{}, false, notify.ErrUnknownTemplate
	}
	reachable := s.Templates.Reachable(t)
	for _, c := range d.Channels {
		if !slices.Contains(reachable, c) {
			return notify.Notification{}, false, notify.Invalid("channels", "Each channel must be one of the template's.")
		}
	}
	n := notify.Notification{
		ID: newID(), App: app, Recipient: d.Recipient, Template: t.Name, Category: t.Category, Data: d.Data,
		Channels: distinct(d.Channels), Locale: d.Locale, IdempotencyKey: d.IdempotencyKey,
		State: notify.NotificationAccepted, CreateTime: s.now(), ExpireTime: d.ExpireTime.UTC(),
	}
	var duplicate bool
	err := s.Store.Tx(ctx, func(ctx context.Context) error {
		var err error
		n, duplicate, err = s.Store.CreateNotification(ctx, n)
		if err != nil || duplicate {
			return err
		}
		return s.Stage.Stage(ctx, dove.Message{Topic: TopicPlan, Key: n.ID, Payload: []byte(n.ID)})
	})
	return n, duplicate, err
}

func (s *Service) validate(d Draft) error {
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
	case !d.ExpireTime.IsZero() && !d.ExpireTime.After(s.now()):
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

// Get returns a notification of app.
func (s *Service) Get(ctx context.Context, app, id string) (notify.Notification, error) {
	n, err := s.Store.Notification(ctx, id)
	if err != nil {
		return notify.Notification{}, err
	}
	if n.App != app {
		return notify.Notification{}, notify.ErrNotFound
	}
	return n, nil
}

// Plan looks up the recipient of an accepted notification, chooses its
// channels and stages a delivery on each. An error is tried again.
func (s *Service) Plan(ctx context.Context, id string) error {
	n, err := s.Store.Notification(ctx, id)
	if errors.Is(err, notify.ErrNotFound) {
		return nil
	}
	if err != nil || n.State != notify.NotificationAccepted {
		return err
	}
	t, ok := s.Templates.Template(n.Template)
	if !ok {
		s.logger().WarnContext(ctx, "notification of a template no longer configured", slog.String("notification", n.ID), slog.String("template", n.Template))
		return s.Store.SetState(ctx, n.ID, notify.NotificationFailed, n.Locale)
	}
	var who recipient
	if user := n.Recipient.UserID; user != "" {
		contact, err := s.Directory.Contact(ctx, n.App, user)
		if err != nil {
			return err
		}
		prefs, err := s.Store.Preferences(ctx, n.App, user)
		if err != nil {
			return err
		}
		who = recipient{contact: contact, prefs: prefs}
	}
	n.Locale = s.Templates.Locale(n.Locale, who.prefs.Locale, s.Apps[n.App].DefaultLocale)
	channels := n.Channels
	if len(channels) == 0 {
		channels = t.Channels
	}
	now := s.now()
	var planned []notify.Delivery
	for _, c := range channels {
		planned = append(planned, s.chain(n, t, who, c, "", now, channels)...)
	}
	return s.Store.Tx(ctx, func(ctx context.Context) error {
		if err := s.Store.SetState(ctx, n.ID, notify.NotificationPlanned, n.Locale); err != nil {
			return err
		}
		return s.add(ctx, planned...)
	})
}

// recipient is what Plan found of a user.
type recipient struct {
	contact Contact
	prefs   notify.Preferences
}

// chain plans a delivery on c and, while one is skipped, its fallbacks,
// leaving out channels already used.
func (s *Service) chain(n notify.Notification, t templates.Template, who recipient, c notify.Channel, of string, now time.Time, used []notify.Channel) []notify.Delivery {
	var out []notify.Delivery
	for {
		d := s.plan(n, who, c, now)
		d.FallbackOf = of
		out = append(out, d)
		next, ok := t.Fallback[c]
		if !d.State.Failing() || !ok || slices.Contains(used, next) || slices.ContainsFunc(out, func(x notify.Delivery) bool { return x.Channel == next }) {
			return out
		}
		c, of = next, d.ID
	}
}

// plan decides one channel's delivery: pending, perhaps until quiet hours
// end, or skipped.
func (s *Service) plan(n notify.Notification, who recipient, c notify.Channel, now time.Time) notify.Delivery {
	d := notify.Delivery{ID: newID(), NotificationID: n.ID, Channel: c, State: notify.Pending, CreateTime: now, UpdateTime: now}
	skip := func(reason string) notify.Delivery {
		d.State, d.Reason = notify.Skipped, reason
		return d
	}
	app := s.Apps[n.App]
	user := n.Recipient.UserID
	required := s.Templates.Category(n.Category).Required
	switch c {
	case notify.Email:
		d.Address = cmp.Or(n.Recipient.Email, who.contact.Email)
	case notify.SMS:
		d.Address = cmp.Or(n.Recipient.Phone, who.contact.Phone)
	}
	switch {
	case !app.has(c):
		return skip(notify.ReasonNotConfigured)
	case user != "" && d.Address == "" && (!who.contact.Found || who.contact.Disabled):
		return skip(notify.ReasonUnknownUser)
	case (c == notify.Email || c == notify.SMS) && d.Address == "", c.NeedsUser() && user == "":
		return skip(notify.ReasonNoAddress)
	case user != "" && !required && who.prefs.OptedOut(n.Category, c):
		return skip(notify.ReasonOptedOut)
	case c == notify.SMS && len(app.SMSCountries) > 0 && !slices.ContainsFunc(app.SMSCountries, func(code string) bool {
		return len(d.Address) > len(code) && d.Address[:len(code)] == code
	}):
		return skip(notify.ReasonCountry)
	}
	if user != "" && !required && c.Intrusive() {
		d.DeliverTime = who.prefs.QuietUntil(now)
	}
	return d
}

// add stores deliveries and stages the pending ones, in the transaction of
// ctx.
func (s *Service) add(ctx context.Context, ds ...notify.Delivery) error {
	if len(ds) == 0 {
		return nil
	}
	if err := s.Store.AddDeliveries(ctx, ds...); err != nil {
		return err
	}
	var msgs []dove.Message
	for _, d := range ds {
		if d.State == notify.Pending {
			msgs = append(msgs, dove.Message{Topic: TopicDeliver, Key: d.ID, Payload: []byte(d.ID), DeliverAt: d.DeliverTime})
		}
	}
	if len(msgs) == 0 {
		return nil
	}
	return s.Stage.Stage(ctx, msgs...)
}

// cloneData copies a notification's data for the parameters of a text.
func cloneData(n notify.Notification) map[string]string {
	if n.Data == nil {
		return map[string]string{}
	}
	return maps.Clone(n.Data)
}

// distinct returns cs without repeats, in order.
func distinct(cs []notify.Channel) []notify.Channel {
	var out []notify.Channel
	for _, c := range cs {
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
}
