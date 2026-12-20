package notifications

import (
	"cmp"
	"context"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/bell/internal/adapter/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/writ"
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
	Directory Directory
	Senders   Senders
	Templates *templates.Set
	Limits    Limiter
	// Apps are the apps bell serves, by ID.
	Apps map[string]App
	// Layers are the outermost layers of every use case, such as
	// otelwrit's middleware and writ.Log; nil adds none.
	Layers []writ.Layer
	// Commit runs each command in a transaction of the Store and stages
	// the integration messages of the events it raised in the same one.
	// outbound.Events.Commit builds it with writsql.Commit. Nil runs
	// commands in a Store transaction and drops their events, which suits
	// tests only.
	Commit writ.Layer
	// Now is the clock. Nil means time.Now.
	Now    func() time.Time
	Logger *slog.Logger

	once sync.Once
	uc   useCases
}

// useCases are the commands and queries, built once.
type useCases struct {
	send           writ.Command[SendNotification, Sent]
	plan           writ.Command[PlanNotification, struct{}]
	recordPlan     writ.Command[RecordPlan, struct{}]
	deliver        writ.Command[DeliverNotification, struct{}]
	finish         writ.Command[FinishDelivery, struct{}]
	addToInbox     writ.Command[AddToInbox, struct{}]
	queueWebhook   writ.Command[QueueWebhook, struct{}]
	recordAttempt  writ.Command[RecordAttempt, struct{}]
	smsReport      writ.Command[RecordSMSReport, struct{}]
	webhookOutcome writ.Command[RecordWebhookOutcome, struct{}]
	giveUp         writ.Command[GiveUp, struct{}]
	markRead       writ.Command[MarkRead, int64]
	markAllRead    writ.Command[MarkAllRead, int64]
	setPreferences writ.Command[SetPreferences, notify.Preferences]

	get         writ.Query[GetNotification, notify.Notification]
	inbox       writ.Query[ListInbox, Page]
	unread      writ.Query[User, int64]
	preferences writ.Query[GetPreferences, notify.Preferences]
}

// useCases builds the commands and queries on first use, once the fields
// are set.
func (s *Service) useCases() *useCases {
	s.once.Do(func() {
		commit := s.Commit
		if commit == nil {
			commit = writ.Transaction(s.Store)
		}
		// A command that writes: validated, then committed with its events.
		writes := append(slices.Clone(s.Layers), writ.Validate(), commit)
		// A job of the relay, or a query: it opens no transaction itself.
		reads := append(slices.Clone(s.Layers), writ.Validate())
		s.uc = useCases{
			send:           writ.NewCommand("notifications.Send", sendNotification{s}, writes...),
			plan:           writ.NewCommand("notifications.Plan", planNotification{s}, reads...),
			recordPlan:     writ.NewCommand("notifications.RecordPlan", recordPlan{s}, writes...),
			deliver:        writ.NewCommand("notifications.Deliver", deliverNotification{s}, reads...),
			finish:         writ.NewCommand("notifications.FinishDelivery", finishDelivery{s}, writes...),
			addToInbox:     writ.NewCommand("notifications.AddToInbox", addToInbox{s}, writes...),
			queueWebhook:   writ.NewCommand("notifications.QueueWebhook", queueWebhook{s}, writes...),
			recordAttempt:  writ.NewCommand("notifications.RecordAttempt", recordAttempt{s}, writes...),
			smsReport:      writ.NewCommand("notifications.RecordSMSReport", recordSMSReport{s}, writes...),
			webhookOutcome: writ.NewCommand("notifications.RecordWebhookOutcome", recordWebhookOutcome{s}, writes...),
			giveUp:         writ.NewCommand("notifications.GiveUp", giveUp{s}, writes...),
			markRead:       writ.NewCommand("notifications.MarkRead", markRead{s}, writes...),
			markAllRead:    writ.NewCommand("notifications.MarkAllRead", markAllRead{s}, writes...),
			setPreferences: writ.NewCommand("notifications.SetPreferences", setPreferences{s}, writes...),

			get:         writ.NewQuery("notifications.Get", writ.Func[GetNotification, notify.Notification](s.getNotification), reads...),
			inbox:       writ.NewQuery("notifications.Inbox", writ.Func[ListInbox, Page](s.listInbox), reads...),
			unread:      writ.NewQuery("notifications.Unread", writ.Func[User, int64](s.countUnread), reads...),
			preferences: writ.NewQuery("notifications.Preferences", writ.Func[GetPreferences, notify.Preferences](s.getPreferences), reads...),
		}
	})
	return &s.uc
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) logger() *slog.Logger { return cmp.Or(s.Logger, slog.Default()) }

func newID() string { return uuid.NewV7().String() }

// Send accepts a notification of app and stages its planning. A draft whose
// idempotency key names an earlier notification returns that one with
// true, and stages nothing.
func (s *Service) Send(ctx context.Context, app string, d Draft) (notify.Notification, bool, error) {
	sent, err := s.useCases().send.Handle(ctx, SendNotification{App: app, Draft: d, now: s.now()})
	return sent.Notification, sent.Duplicate, err
}

// Plan looks up the recipient of an accepted notification, chooses its
// channels and stages a delivery on each. An error is tried again.
func (s *Service) Plan(ctx context.Context, id string) error {
	_, err := s.useCases().plan.Handle(ctx, PlanNotification{ID: id})
	return err
}

// Deliver makes one attempt at a pending delivery. A failure that may pass
// is recorded and returned, for the relay to try again; one that will not
// ends the delivery and plans its fallback.
func (s *Service) Deliver(ctx context.Context, id string) error {
	_, err := s.useCases().deliver.Handle(ctx, DeliverNotification{ID: id})
	return err
}

// recipient is what Plan found of a user.
type recipient struct {
	contact Contact
	prefs   notify.Preferences
}

// lookUp finds what ward and the preferences say of the recipient of n,
// nothing when n names no user.
func (s *Service) lookUp(ctx context.Context, n notify.Notification) (recipient, error) {
	user := n.Recipient.UserID
	if user == "" {
		return recipient{}, nil
	}
	contact, err := s.Directory.Contact(ctx, n.App, user)
	if err != nil {
		return recipient{}, err
	}
	prefs, err := s.Store.Preferences(ctx, n.App, user)
	if err != nil {
		return recipient{}, err
	}
	return recipient{contact: contact, prefs: prefs}, nil
}

// chain plans a delivery on c and, while one is skipped, its fallbacks,
// leaving out channels already used. Each pending delivery records that it
// is planned.
func (s *Service) chain(n notify.Notification, t templates.Template, who recipient, c notify.Channel, of string, now time.Time, used []notify.Channel) []*notify.Delivery {
	var out []*notify.Delivery
	for {
		d := s.plan(n, who, c, now)
		d.FallbackOf = of
		d.Plan()
		out = append(out, d)
		next, ok := t.Fallback[c]
		if !d.State.Failing() || !ok || slices.Contains(used, next) || slices.ContainsFunc(out, func(x *notify.Delivery) bool { return x.Channel == next }) {
			return out
		}
		c, of = next, d.ID()
	}
}

// plan decides one channel's delivery: pending, perhaps until quiet hours
// end, or skipped.
func (s *Service) plan(n notify.Notification, who recipient, c notify.Channel, now time.Time) *notify.Delivery {
	d := notify.NewDelivery(newID(), n.ID, c, now)
	skip := func(reason string) *notify.Delivery {
		d.Skip(reason)
		return &d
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
	return &d
}

// finish ends a delivery of n, in the transaction of the command in ctx,
// and, when it did not reach its recipient, plans the fallback of its
// channel, unless the notification already used that channel.
func (s *Service) finish(ctx context.Context, n notify.Notification, d *notify.Delivery, state notify.DeliveryState, reason, cause string) error {
	d.Finish(n, state, reason, cause, s.now())
	if err := s.Store.SaveDelivery(ctx, d); err != nil {
		return err
	}
	if !state.Failing() {
		return nil
	}
	t, ok := s.Templates.Template(n.Template)
	next, has := t.Fallback[d.Channel]
	if !ok || !has {
		return nil
	}
	used := make([]notify.Channel, 0, len(n.Deliveries))
	for _, x := range n.Deliveries {
		used = append(used, x.Channel)
	}
	if slices.Contains(used, next) {
		return nil
	}
	who, err := s.lookUp(ctx, n)
	if err != nil {
		return err
	}
	planned := s.chain(n, t, who, next, d.ID(), s.now(), used)
	return s.Store.AddDeliveries(ctx, planned...)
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
