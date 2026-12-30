package notifications

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/luminyra/bell/internal/application/audit"
	"github.com/luminyra/bell/internal/application/operators"
	"github.com/luminyra/bell/internal/application/templates"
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
	Templates Templates
	Limits    Limiter
	// Sealer encrypts the text of confidential notifications. Nil accepts
	// and sends none.
	Sealer Sealer
	// WardVolume watches how much mail ward hands over. Nil does not.
	WardVolume *WardVolume
	Apps       Apps
	// Layers are the outermost layers of every use case, such as
	// otelwrit's middleware and writ.Log; nil adds none.
	Layers []writ.Layer
	// Reviewers are the roles in an app whose holders alone may see what a source
	// asks, by notify.Thread.Source, such as lark. What it asks waits for
	// one of them without end.
	Reviewers map[string][]string
	// ConsoleApp is the app that operators sign in to, for which bell takes
	// only what package operators lists. Empty is none.
	ConsoleApp string
	// Commit runs each command in a transaction of the Store and stages
	// the integration messages of the events it raised in the same one.
	// outbound.Events.Commit builds it with writsql.Commit. Nil runs
	// commands in a Store transaction and drops their events, which suits
	// tests only.
	Commit writ.Layer
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// Audit records what operators change, in the transaction of the
	// command. Nil records nothing, which suits tests only.
	Audit  audit.Recorder
	Logger *slog.Logger

	// wardAlert is when WardVolume was last found exceeded.
	wardAlert atomic.Pointer[time.Time]

	once sync.Once
	uc   useCases

	// smsMu guards smsCursors, where each app's next PollSMS goes on from.
	smsMu      sync.Mutex
	smsCursors map[string]Cursor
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
	postpone       writ.Command[Postpone, struct{}]
	smsReport      writ.Command[RecordSMSReport, struct{}]
	webhookOutcome writ.Command[RecordWebhookOutcome, struct{}]
	giveUp         writ.Command[GiveUp, struct{}]
	markRead       writ.Command[MarkRead, int64]
	markAllRead    writ.Command[MarkAllRead, int64]
	setPreferences writ.Command[SetPreferences, notify.Preferences]
	setNotices     writ.Command[SetNotices, Notices]

	resend writ.Command[ResendDelivery, Resent]

	closeThread writ.Command[CloseThread, struct{}]
	deleteUser  writ.Command[DeletedUser, Erased]

	get         writ.Query[GetNotification, notify.Notification]
	find        writ.Query[FindNotification, notify.Notification]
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
			postpone:       writ.NewCommand("notifications.Postpone", postpone{s}, writes...),
			smsReport:      writ.NewCommand("notifications.RecordSMSReport", recordSMSReport{s}, writes...),
			webhookOutcome: writ.NewCommand("notifications.RecordWebhookOutcome", recordWebhookOutcome{s}, writes...),
			giveUp:         writ.NewCommand("notifications.GiveUp", giveUp{s}, writes...),
			markRead:       writ.NewCommand("notifications.MarkRead", markRead{s}, writes...),
			markAllRead:    writ.NewCommand("notifications.MarkAllRead", markAllRead{s}, writes...),
			setPreferences: writ.NewCommand("notifications.SetPreferences", setPreferences{s}, writes...),
			setNotices:     writ.NewCommand("notifications.SetNotices", setNotices{s}, writes...),

			resend: writ.NewCommand("notifications.Resend", resendDelivery{s}, writes...),

			closeThread: writ.NewCommand("notifications.CloseThread", closeThread{s}, writes...),
			deleteUser:  writ.NewCommand("notifications.DeleteUser", deleteUser{s}, writes...),

			get:         writ.NewQuery("notifications.Get", writ.Func[GetNotification, notify.Notification](s.getNotification), reads...),
			find:        writ.NewQuery("notifications.Find", writ.Func[FindNotification, notify.Notification](s.findNotification), reads...),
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
// channels and stages a delivery on each. An error is tried again. While ward
// does not answer, the plan of a notification that expires is put off.
func (s *Service) Plan(ctx context.Context, id string) error {
	_, err := s.useCases().plan.Handle(ctx, PlanNotification{ID: id})
	return err
}

// Deliver makes one attempt at a pending delivery. A failure that may pass
// is recorded and returned, for the relay to try again; one that will not
// ends the delivery and plans its fallback. While ward does not answer, a
// delivery whose notification expires is put off.
func (s *Service) Deliver(ctx context.Context, id string) error {
	_, err := s.useCases().deliver.Handle(ctx, DeliverNotification{ID: id})
	return err
}

// recipient is what Plan found of a user.
type recipient struct {
	contact Contact
	prefs   notify.Preferences
}

// lookUp finds what ward and the preferences say of the recipient of n, a
// notification of t: nothing when n names no user.
func (s *Service) lookUp(ctx context.Context, n notify.Notification, t templates.Resolved) (recipient, error) {
	user := n.Recipient.UserID
	if user == "" {
		return recipient{}, nil
	}
	contact, err := s.Directory.Contact(ctx, n.App, user)
	if err != nil {
		return recipient{}, err
	}
	if account := s.app(n.App).Chats[notify.WeChat].Account; account != "" && contact.Found && !contact.Disabled &&
		n.Recipient.Chats[notify.WeChat].Address() == "" && uses(n, t, notify.WeChat) {
		if contact.WeChat, err = s.Directory.WeChatOpenID(ctx, n.App, user, account); err != nil {
			return recipient{}, err
		}
	}
	prefs, err := s.Store.Preferences(ctx, n.App, user)
	if err != nil {
		return recipient{}, err
	}
	return recipient{contact: contact, prefs: prefs}, nil
}

// template returns the template of n at the version it was accepted with,
// and false when it is no longer configured.
func (s *Service) template(ctx context.Context, n notify.Notification) (templates.Resolved, bool, error) {
	t, err := s.Templates.At(ctx, n.App, n.Template, n.TemplateVersion)
	if errors.Is(err, notify.ErrUnknownTemplate) {
		return t, false, nil
	}
	return t, err == nil, err
}

// uses reports whether n may go on c, as one of its channels or a fallback.
func uses(n notify.Notification, r templates.Resolved, c notify.Channel) bool {
	t := r.Template
	if len(n.Channels) > 0 {
		t.Channels = n.Channels
	}
	return slices.Contains(r.Reachable(t), c)
}

// chain plans a delivery on c and, while one is skipped, its fallbacks,
// leaving out channels already used. Each pending delivery records that it
// is planned.
func (s *Service) chain(n notify.Notification, t templates.Resolved, who recipient, c notify.Channel, of string, now time.Time, used []notify.Channel) []*notify.Delivery {
	var out []*notify.Delivery
	for {
		d := s.plan(n, t, who, c, now)
		d.FallbackOf = of
		d.Plan()
		out = append(out, d)
		next, ok := t.Template.Fallback[c]
		if !d.State.Failing() || !ok || slices.Contains(used, next) || slices.ContainsFunc(out, func(x *notify.Delivery) bool { return x.Channel == next }) {
			return out
		}
		c, of = next, d.ID()
	}
}

// admits reports whether n is something that bell sends for its app: anything
// but for the app of the operators.
func (s *Service) admits(n notify.Notification) bool {
	return !s.operators(n.App) || operators.Takes(n)
}

// lets reports whether n may go on c at all: a sign-in code never goes to the
// app's backend, and the app of the operators has channels of its own.
func (s *Service) lets(n notify.Notification, c notify.Channel) bool {
	return (!n.Secret() || !c.Hands()) && (!s.operators(n.App) || operators.Takes(n) && operators.Uses(c))
}

// operators reports whether app is the one that operators sign in to.
func (s *Service) operators(app string) bool { return app != "" && app == s.ConsoleApp }

// app returns the app id as it is set up now, without channels when it is
// none of bell's.
func (s *Service) app(id string) App {
	if s.Apps != nil {
		if a, ok := s.Apps.App(id); ok {
			return a
		}
	}
	return App{NoInbox: true}
}

// plan decides one channel's delivery: pending, perhaps until quiet hours
// end, or skipped.
func (s *Service) plan(n notify.Notification, t templates.Resolved, who recipient, c notify.Channel, now time.Time) *notify.Delivery {
	d := notify.NewDelivery(newID(), n.ID, c, now)
	skip := func(reason string) *notify.Delivery {
		d.Skip(reason)
		return &d
	}
	app := s.app(n.App)
	user := n.Recipient.UserID
	required := t.Category(n.Category).Required
	optedOut := !required && who.prefs.OptedOut(n.Category, c)
	if s.operators(n.App) {
		// Their to-dos cannot be turned off, and what tells of them by other
		// ways can be, whatever the category says.
		optedOut = c != notify.Inbox && who.prefs.OptedOut(n.Category, c)
	}
	// named is the address the notification itself gives for c, which is
	// used even for a user ward does not have or has disabled.
	var named string
	switch c {
	case notify.Email:
		named = n.Recipient.Email
		d.Address = cmp.Or(named, who.contact.Email)
	case notify.SMS:
		named = n.Recipient.Phone
		d.Address = cmp.Or(named, who.contact.Phone)
	case notify.WeChat:
		named = n.Recipient.Chats[c].Address()
		d.Address = cmp.Or(named, who.contact.WeChat)
	case notify.WeCom, notify.DingTalk, notify.Feishu:
		named = n.Recipient.Chats[c].Address()
		d.Address = named
	}
	switch {
	case !s.lets(n, c):
		return skip(notify.ReasonNotAllowed) // accepted before it was the operators' app.
	case !app.has(c), c.Chat() && d.Address != "" && !app.Chats[c].reaches(notify.ChatAt(d.Address)):
		return skip(notify.ReasonNotConfigured)
	case user != "" && named == "" && (!who.contact.Found || who.contact.Disabled):
		return skip(notify.ReasonUnknownUser)
	case (c == notify.Email || c == notify.SMS || c.Chat()) && d.Address == "", c.NeedsUser() && user == "":
		return skip(notify.ReasonNoAddress)
	case user != "" && optedOut:
		return skip(notify.ReasonOptedOut)
	case c == notify.SMS && !app.texts(d.Address):
		return skip(notify.ReasonCountry)
	}
	if user != "" && !required && c.Intrusive() {
		d.DeliverTime = who.prefs.QuietUntil(now)
	}
	return &d
}

// finish ends a delivery of n, in the transaction of the command in ctx,
// and, when it did not reach its recipient, plans the fallback of its
// channel, unless the notification already used that channel. who is the
// recipient that [Service.fallbackRecipient] looked up before the
// transaction began, so that no call to ward holds it open; a fallback to
// plan without it is an error.
func (s *Service) finish(ctx context.Context, n notify.Notification, d *notify.Delivery, state notify.DeliveryState, reason, cause string, who *recipient) error {
	d.Finish(n, state, reason, withoutCode(n, cause), s.now())
	if err := s.Store.SaveDelivery(ctx, d); err != nil {
		return err
	}
	// A confidential notification has one channel and no fallback.
	if err := s.wipe(ctx, n); err != nil {
		return err
	}
	if !state.Failing() {
		return nil
	}
	t, next, ok, err := s.fallback(ctx, n, d.Channel)
	if err != nil || !ok {
		return err
	}
	if who == nil {
		return fmt.Errorf("notifications: the fallback of delivery %s was not looked up", d.ID())
	}
	planned := s.chain(n, t, *who, next, d.ID(), s.now(), usedChannels(n))
	return s.Store.AddDeliveries(ctx, planned...)
}

// fallback returns the template of n and the channel that a failed
// delivery on c falls back to, false when it plans none: the template has
// no fallback for c, or n already used it.
func (s *Service) fallback(ctx context.Context, n notify.Notification, c notify.Channel) (templates.Resolved, notify.Channel, bool, error) {
	t, ok, err := s.template(ctx, n)
	next, has := t.Template.Fallback[c]
	if !ok || !has || slices.Contains(usedChannels(n), next) {
		return templates.Resolved{}, "", false, err
	}
	return t, next, true, nil
}

// fallbackRecipient looks up, outside any transaction, the recipient that
// the fallback of a delivery of n on c would need if it ended in state;
// nil when it would plan none.
func (s *Service) fallbackRecipient(ctx context.Context, n notify.Notification, c notify.Channel, state notify.DeliveryState) (*recipient, error) {
	if !state.Failing() {
		return nil, nil
	}
	t, _, ok, err := s.fallback(ctx, n, c)
	if err != nil || !ok {
		return nil, err
	}
	who, err := s.lookUp(ctx, n, t)
	if err != nil {
		return nil, err
	}
	return &who, nil
}

// deliveryRecipient is fallbackRecipient for a delivery on c of the
// notification ID, which it loads; nil when that is gone.
func (s *Service) deliveryRecipient(ctx context.Context, id string, c notify.Channel, state notify.DeliveryState) (*recipient, error) {
	if !state.Failing() {
		return nil, nil
	}
	n, err := s.Store.Notification(ctx, id)
	if errors.Is(err, notify.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.fallbackRecipient(ctx, n, c, state)
}

// usedChannels returns the channels of the deliveries of n.
func usedChannels(n notify.Notification) []notify.Channel {
	used := make([]notify.Channel, 0, len(n.Deliveries))
	for _, x := range n.Deliveries {
		used = append(used, x.Channel)
	}
	return used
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
