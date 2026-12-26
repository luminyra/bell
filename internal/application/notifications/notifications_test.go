//go:build integration

package notifications_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/luminyra/bell/internal/adapter/persistence"
	"github.com/luminyra/bell/internal/adapter/persistence/migrations"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/dove"
	"github.com/luminyra/hail"
	"github.com/luminyra/writ"
	"github.com/luminyra/writ/writsql"
)

// staged keeps the work messages of the commands that commit, as the work
// outbox would, for the test to run by hand, and the names of their events.
type staged struct {
	mu     sync.Mutex
	msgs   []dove.Message
	events []string
}

// commit is the Commit layer of the tests: the command's transaction,
// whose events are mapped with notifications.Messages in it. The sink is
// the last thing the transaction runs, so what it keeps is what commits.
func (s *staged) commit(store notifications.Store) writ.Middleware {
	return writsql.CommitTo(store, func(ctx context.Context, events []writ.Event) error {
		var msgs []dove.Message
		var names []string
		for _, e := range events {
			m, err := notifications.Messages(ctx, e)
			if err != nil {
				return err
			}
			msgs, names = append(msgs, m...), append(names, e.EventName())
		}
		s.mu.Lock()
		s.msgs, s.events = append(s.msgs, msgs...), append(s.events, names...)
		s.mu.Unlock()
		return nil
	})
}

func (s *staged) take() []dove.Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.msgs
	s.msgs = nil
	return out
}

// inTx marks the context of a command's transaction.
type inTx struct{}

// directory is a fake ward. It fails the test when called inside a
// transaction, which a call to ward must not hold open.
type directory struct {
	t       *testing.T
	err     error
	contact *notifications.Contact
	// left are the users who no longer manage credentials.
	left []string
}

func (d directory) ManagesCredentials(ctx context.Context, _, organization, user string) (bool, error) {
	if d.t != nil && ctx.Value(inTx{}) != nil {
		d.t.Error("ward called inside a transaction")
	}
	return organization == "org" && !slices.Contains(d.left, user), d.err
}

func (d directory) HoldsRole(_ context.Context, _, user string, roles []string) (bool, error) {
	return slices.Contains(roles, "reviewer") && !slices.Contains(d.left, user), d.err
}

func (directory) WeChatOpenID(context.Context, string, string, string) (string, error) {
	return "", nil
}

func (d directory) Contact(ctx context.Context, _, _ string) (notifications.Contact, error) {
	if d.t != nil && ctx.Value(inTx{}) != nil {
		d.t.Error("ward called inside a transaction")
	}
	c := notifications.Contact{Found: true, Email: "u@example.com"}
	if d.contact != nil {
		c = *d.contact
	}
	return c, d.err
}

type senders struct{ err error }

func (s senders) Email(context.Context, string, string, templates.Content, string) (string, error) {
	return "", s.err
}
func (senders) Chat(context.Context, string, notify.Channel, notifications.ChatMessage) (string, error) {
	return "", nil
}
func (s senders) SMS(_ context.Context, _ string, m notifications.SMSMessage) (string, error) {
	if s.err != nil {
		return "", s.err
	}
	return "pid-" + m.To, nil
}
func (s senders) Push(context.Context, string, string, templates.Content, notify.Notification) error {
	return s.err
}
func (s senders) Webhook(context.Context, string, hail.Event) error { return s.err }

func setup(t *testing.T) (*notifications.Service, *staged) {
	t.Helper()
	set, err := templates.Load(templates.Options{
		Categories: []templates.Category{{Name: "c"}},
		Templates: []templates.Template{{Name: "t", Category: "c", Channels: []notify.Channel{notify.Webhook},
			Fallback: map[notify.Channel]notify.Channel{notify.Webhook: notify.Email}},
			{Name: "s", Category: "c", Channels: []notify.Channel{notify.SMS},
				Fallback: map[notify.Channel]notify.Channel{notify.SMS: notify.Email}},
			{Name: "i", Category: "c", Channels: []notify.Channel{notify.Inbox}},
			{Name: "p", Category: "c", Channels: []notify.Channel{notify.Push}},
			{Name: "done", Category: "c", Channels: []notify.Channel{notify.Inbox}}},
	}, fstest.MapFS{"en.toml": {Data: []byte("t = { email = { subject = \"S\", text = \"T\" }, webhook = { title = \"W\" } }\ns = { email = { subject = \"S\", text = \"T\" }, sms = { text = \"X\" } }\np = { push = { title = \"P\" } }\ni = { inbox = { title = \"Do {x}\" } }\ndone = { inbox = { title = \"Done {x}\" } }")}})
	if err != nil {
		t.Fatal(err)
	}
	st, store := &staged{}, persistence.New(casktest.Open(t, "BELL_TEST_DATABASE_URL", migrations.FS))
	commit := st.commit(store)
	return &notifications.Service{
		Store: store, Directory: directory{t: t}, Senders: senders{}, Templates: set,
		Commit: writ.Middleware(func(ctx context.Context, call writ.Call, next func(context.Context) error) error {
			return commit(context.WithValue(ctx, inTx{}, true), call, next)
		}),
		Apps: notifications.AppMap{"a": {Email: true, Webhook: true, SMS: true}},
	}, st
}

func (s *staged) names() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.events)
}

// run runs what was staged until nothing is.
func run(t *testing.T, s *notifications.Service, st *staged) {
	t.Helper()
	for msgs := st.take(); len(msgs) > 0; msgs = st.take() {
		for _, m := range msgs {
			var err error
			if m.Topic == notifications.TopicPlan {
				err = s.Plan(t.Context(), string(m.Payload))
			} else {
				err = s.Deliver(t.Context(), string(m.Payload))
			}
			if err != nil {
				t.Fatal(err)
			}
		}
	}
}

func states(t *testing.T, s *notifications.Service, id string) []string {
	t.Helper()
	n, err := s.Get(t.Context(), "a", id)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, d := range n.Deliveries {
		out = append(out, string(d.Channel)+" "+string(d.State)+" "+d.Reason)
	}
	return out
}

func TestWebhookOutcomeAndGiveUp(t *testing.T) {
	s, st := setup(t)
	ctx := t.Context()
	n, _, err := s.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{UserID: "u"}, Template: "t"})
	if err != nil {
		t.Fatal(err)
	}
	run(t, s, st)
	got, _ := s.Get(ctx, "a", n.ID)
	hook := got.Deliveries[0]
	if hook.State != notify.Sent {
		t.Fatalf("webhook: %+v", hook)
	}
	// The endpoint gave up: email takes over.
	if err := s.WebhookOutcome(ctx, hook.ID(), false, "gone"); err != nil {
		t.Fatal(err)
	}
	run(t, s, st)
	if got := states(t, s, n.ID); !slices.Equal(got, []string{"webhook failed error", "email sent "}) {
		t.Errorf("states: %v", got)
	}
	// Outcomes of what is not a sent webhook are ignored.
	for _, id := range []string{hook.ID(), "nope"} {
		if err := s.WebhookOutcome(ctx, id, true, ""); err != nil {
			t.Error(err)
		}
	}
	if !slices.Contains(st.names(), notify.EventDeliveryFinished) {
		t.Errorf("events: %v", st.names())
	}

	// The relay gives up on a plan and on a delivery.
	n2, _, err := s.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{UserID: "u"}, Template: "t"})
	if err != nil {
		t.Fatal(err)
	}
	st.take()
	if err := s.GiveUp(ctx, notifications.TopicPlan, n2.ID, "down"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(ctx, "a", n2.ID); got.State != notify.NotificationFailed {
		t.Errorf("state: %s", got.State)
	}
	n3, _, err := s.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{UserID: "u"}, Template: "t"})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range st.take() {
		if err := s.Plan(ctx, string(m.Payload)); err != nil {
			t.Fatal(err)
		}
	}
	got, _ = s.Get(ctx, "a", n3.ID)
	st.take()
	if err := s.GiveUp(ctx, notifications.TopicDeliver, got.Deliveries[0].ID(), "down"); err != nil {
		t.Fatal(err)
	}
	run(t, s, st)
	if got := states(t, s, n3.ID); !slices.Equal(got, []string{"webhook failed error", "email sent "}) {
		t.Errorf("states: %v", got)
	}
	for _, topic := range []string{notifications.TopicPlan, notifications.TopicDeliver, "other"} {
		if err := s.GiveUp(ctx, topic, "nope", "x"); err != nil {
			t.Errorf("%s: %v", topic, err)
		}
	}
	if _, err := s.Get(ctx, "other", n.ID); !errors.Is(err, notify.ErrNotFound) {
		t.Errorf("another app's: %v", err)
	}
}

func TestExpiredAndFailures(t *testing.T) {
	s, st := setup(t)
	ctx := t.Context()
	now := time.Now()
	s.Now = func() time.Time { return now }
	n, _, err := s.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{UserID: "u"}, Template: "t", ExpireTime: now.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	run(t, s, st)
	if got := states(t, s, n.ID); !slices.Equal(got, []string{"webhook expired expired", "email expired expired"}) {
		t.Errorf("states: %v", got)
	}
	// A failing directory fails the plan, to be tried again.
	s.Directory = directory{t: t, err: errors.New("down")}
	if _, _, err := s.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{UserID: "u"}, Template: "t"}); err != nil {
		t.Fatal(err)
	}
	for _, m := range st.take() {
		if err := s.Plan(ctx, string(m.Payload)); err == nil {
			t.Error("planned without ward")
		}
	}
	// Invalid drafts.
	for name, d := range map[string]notifications.Draft{
		"email":   {Recipient: notify.Recipient{Email: "nope"}, Template: "t"},
		"phone":   {Recipient: notify.Recipient{Phone: "123"}, Template: "t"},
		"expired": {Recipient: notify.Recipient{UserID: "u"}, Template: "t", ExpireTime: now.Add(-time.Hour)},
		"channel": {Recipient: notify.Recipient{UserID: "u"}, Template: "t", Channels: []notify.Channel{"fax"}},
		"locale":  {Recipient: notify.Recipient{UserID: "u"}, Template: "t", Locale: "a b"},
		"none":    {Recipient: notify.Recipient{UserID: "u"}},
	} {
		if _, _, err := s.Send(ctx, "a", d); !errors.Is(err, notify.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if n, err := s.Housekeep(ctx, notifications.Keep{Notifications: -2 * time.Hour, WardMail: time.Hour, ReadInbox: time.Hour}); err != nil || n == 0 {
		t.Errorf("housekeep: %d %v", n, err)
	}
}

// poller answers with fixed reports and records what it was asked about.
type poller struct {
	reports []notifications.SMSReport
	asked   []notifications.SentSMS
}

func (p *poller) Poll(_ context.Context, sent []notifications.SentSMS) ([]notifications.SMSReport, error) {
	p.asked = append(p.asked, sent...)
	return p.reports, nil
}

func TestSMSReports(t *testing.T) {
	s, st := setup(t)
	ctx := t.Context()
	send := func(phone string) string {
		n, _, err := s.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{Phone: phone, Email: "u@example.com"}, Template: "s"})
		if err != nil {
			t.Fatal(err)
		}
		run(t, s, st)
		return n.ID
	}
	ok, bad, quiet := send("+8613800138000"), send("+8613800138001"), send("+8613800138002")
	if got := states(t, s, ok); !slices.Equal(got, []string{"sms sent "}) {
		t.Fatalf("states: %v", got)
	}
	p := &poller{reports: []notifications.SMSReport{
		{ProviderID: "pid-+8613800138000", Delivered: true},
		{ProviderID: "pid-+8613800138001", Code: "MOBILE_NOT_ON_SERVICE"},
		{ProviderID: "someone-elses"},
	}}
	n, err := s.PollSMS(ctx, "a", p, time.Hour, 100)
	if err != nil || n != 3 || len(p.asked) != 3 || p.asked[0].To != "+8613800138000" || p.asked[0].Time.IsZero() {
		t.Fatalf("poll: %d %v %+v", n, err, p.asked)
	}
	run(t, s, st)
	if got := states(t, s, ok); !slices.Equal(got, []string{"sms delivered "}) {
		t.Errorf("delivered: %v", got)
	}
	// An undelivered text falls back to email.
	if got := states(t, s, bad); !slices.Equal(got, []string{"sms failed undelivered", "email sent "}) {
		t.Errorf("undelivered: %v", got)
	}
	if got := states(t, s, quiet); !slices.Equal(got, []string{"sms sent "}) {
		t.Errorf("no report: %v", got)
	}
	// Only the text without a report is asked about again; another app's
	// texts and those outside the window are not.
	p.asked, p.reports = nil, nil
	if _, err := s.PollSMS(ctx, "a", p, time.Hour, 100); err != nil || len(p.asked) != 1 || p.asked[0].ProviderID != "pid-+8613800138002" {
		t.Errorf("again: %v %+v", err, p.asked)
	}
	p.asked = nil
	if _, err := s.PollSMS(ctx, "other", p, time.Hour, 100); err != nil || len(p.asked) != 0 {
		t.Errorf("other app: %v %+v", err, p.asked)
	}
	s.Now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	if _, err := s.PollSMS(ctx, "a", p, time.Hour, 100); err != nil || len(p.asked) != 0 {
		t.Errorf("outside the window: %v %+v", err, p.asked)
	}
	// A callback's report of the same text twice is recorded once.
	if err := s.SMSReport(ctx, "a", notifications.SMSReport{ProviderID: "pid-+8613800138002", Delivered: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.SMSReport(ctx, "a", notifications.SMSReport{ProviderID: "pid-+8613800138002"}); err != nil {
		t.Fatal(err)
	}
	if got := states(t, s, quiet); !slices.Equal(got, []string{"sms delivered "}) {
		t.Errorf("callback: %v", got)
	}
	if !slices.Contains(st.names(), notify.EventDeliveryFinished) {
		t.Errorf("events: %v", st.names())
	}
}

// TestWorkMessages checks the messages of the work outbox: a plan per
// accepted notification and a delivery per pending one, each keyed by and
// carrying its ID.
func TestWorkMessages(t *testing.T) {
	s, st := setup(t)
	ctx := t.Context()
	n, _, err := s.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{UserID: "u"}, Template: "t", IdempotencyKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	msgs := st.take()
	if len(msgs) != 1 || msgs[0].Topic != notifications.TopicPlan || msgs[0].Key != n.ID || string(msgs[0].Payload) != n.ID {
		t.Fatalf("send: %+v", msgs)
	}
	// The same idempotency key stages nothing.
	if _, dup, err := s.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{UserID: "u"}, Template: "t", IdempotencyKey: "k"}); err != nil || !dup || len(st.take()) != 0 {
		t.Fatalf("again: %v %v", dup, err)
	}
	if err := s.Plan(ctx, n.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(ctx, "a", n.ID)
	id := got.Deliveries[0].ID()
	msgs = st.take()
	if len(msgs) != 1 || msgs[0].Topic != notifications.TopicDeliver || msgs[0].Key != id || string(msgs[0].Payload) != id {
		t.Fatalf("plan: %+v", msgs)
	}
	// Planned once only: the relay may run the job again.
	if err := s.Plan(ctx, n.ID); err != nil || len(st.take()) != 0 {
		t.Errorf("planned twice: %v", err)
	}
	if !slices.Equal(st.names(), []string{notify.EventNotificationAccepted, notify.EventDeliveryPlanned}) {
		t.Errorf("events: %v", st.names())
	}
}

// TestVersions checks that a delivery and a notification are saved only
// from what they were loaded at.
func TestVersions(t *testing.T) {
	s, st := setup(t)
	ctx := t.Context()
	n, _, err := s.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{UserID: "u"}, Template: "t"})
	if err != nil {
		t.Fatal(err)
	}
	run(t, s, st)
	got, _ := s.Get(ctx, "a", n.ID)
	d, err := s.Store.Delivery(ctx, got.Deliveries[0].ID())
	if err != nil || d.Version() != 2 {
		t.Fatalf("delivery at %d: %v", d.Version(), err)
	}
	stale := d
	if err := s.Store.Tx(ctx, func(ctx context.Context) error { return s.Store.SaveDelivery(ctx, &d) }); err != nil || d.Version() != 3 {
		t.Fatalf("save at %d: %v", d.Version(), err)
	}
	if err := s.Store.Tx(ctx, func(ctx context.Context) error { return s.Store.SaveDelivery(ctx, &stale) }); !errors.Is(err, writ.ErrConflict) {
		t.Errorf("stale save: %v", err)
	}
	if err := s.Store.SetState(ctx, n.ID, notify.NotificationAccepted, notify.NotificationFailed, ""); !errors.Is(err, writ.ErrConflict) {
		t.Errorf("planned notification failed: %v", err)
	}
}

// TestConcurrentReports records the same failed report of a text from
// several callbacks at once: it ends the text once and plans one fallback.
func TestConcurrentReports(t *testing.T) {
	s, st := setup(t)
	ctx := t.Context()
	n, _, err := s.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{Phone: "+8613800138000", Email: "u@example.com"}, Template: "s"})
	if err != nil {
		t.Fatal(err)
	}
	run(t, s, st)
	st.mu.Lock()
	st.events = nil
	st.mu.Unlock()
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Go(func() {
			errs[i] = s.SMSReport(ctx, "a", notifications.SMSReport{ProviderID: "pid-+8613800138000", Code: "GONE"})
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	run(t, s, st)
	if got := states(t, s, n.ID); !slices.Equal(got, []string{"sms failed undelivered", "email sent "}) {
		t.Errorf("states: %v", got)
	}
	finished := 0
	for _, name := range st.names() {
		if name == notify.EventDeliveryFinished {
			finished++
		}
	}
	if finished != 2 { // the text, then its email fallback
		t.Errorf("finished %d times: %v", finished, st.names())
	}
}

// TestDisabledUser checks that a user ward does not have, or has disabled,
// gets nothing at the addresses ward knows, only at one the notification
// names.
func TestDisabledUser(t *testing.T) {
	s, st := setup(t)
	ctx := t.Context()
	for name, c := range map[string]notifications.Contact{
		"disabled": {Found: true, Disabled: true, Email: "u@example.com", Phone: "+8613800138000"},
		"unknown":  {},
	} {
		s.Directory = directory{t: t, contact: &c}
		n, _, err := s.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{UserID: "u"}, Template: "s"})
		if err != nil {
			t.Fatal(err)
		}
		run(t, s, st)
		if got := states(t, s, n.ID); !slices.Equal(got, []string{"sms skipped unknown_user", "email skipped unknown_user"}) {
			t.Errorf("%s: %v", name, got)
		}
		n, _, err = s.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{UserID: "u", Phone: "+8613800138009"}, Template: "s"})
		if err != nil {
			t.Fatal(err)
		}
		run(t, s, st)
		if got := states(t, s, n.ID); !slices.Equal(got, []string{"sms sent "}) {
			t.Errorf("%s, a named phone: %v", name, got)
		}
	}
}

// pollerFunc polls with a function.
type pollerFunc func([]notifications.SentSMS) ([]notifications.SMSReport, error)

func (f pollerFunc) Poll(_ context.Context, sent []notifications.SentSMS) ([]notifications.SMSReport, error) {
	return f(sent)
}

// TestSMSPollRotates checks that each poll goes on from the last text the
// previous one asked about, so texts without a report do not keep the
// newer ones from being asked about, and that a report that cannot be
// recorded does not stop the others.
func TestSMSPollRotates(t *testing.T) {
	s, st := setup(t)
	ctx := t.Context()
	var phones, ids []string
	for i := range 3 {
		phone := "+861380013800" + string(rune('0'+i))
		n, _, err := s.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{UserID: "u", Phone: phone}, Template: "s"})
		if err != nil {
			t.Fatal(err)
		}
		run(t, s, st)
		phones, ids = append(phones, phone), append(ids, n.ID)
	}
	var asked [][]string
	quiet := pollerFunc(func(sent []notifications.SentSMS) ([]notifications.SMSReport, error) {
		var to []string
		for _, x := range sent {
			to = append(to, x.To)
		}
		asked = append(asked, to)
		return nil, nil
	})
	for range 3 {
		if _, err := s.PollSMS(ctx, "a", quiet, time.Hour, 2); err != nil {
			t.Fatal(err)
		}
	}
	want := [][]string{phones[:2], phones[2:], phones[:2]}
	if !slices.EqualFunc(asked, want, slices.Equal) {
		t.Errorf("asked %v, want %v", asked, want)
	}

	// The first report cannot be recorded, as ward is down for the
	// fallback of an undelivered text; the second still is.
	s.Directory = directory{t: t, err: errors.New("down")}
	reports := pollerFunc(func([]notifications.SentSMS) ([]notifications.SMSReport, error) {
		return []notifications.SMSReport{{ProviderID: "pid-" + phones[0], Code: "UNDELIV"}, {ProviderID: "pid-" + phones[1], Delivered: true}}, nil
	})
	n, err := s.PollSMS(ctx, "a", reports, time.Hour, 10)
	if err == nil || n != 1 {
		t.Fatalf("poll: %d %v", n, err)
	}
	s.Directory = directory{t: t}
	if n, err := s.PollSMS(ctx, "a", reports, time.Hour, 10); err != nil || n != 2 {
		t.Fatalf("poll again: %d %v", n, err)
	}
	run(t, s, st)
	if got := states(t, s, ids[0]); !slices.Equal(got, []string{"sms failed undelivered", "email sent "}) {
		t.Errorf("undelivered: %v", got)
	}
	if got := states(t, s, ids[1]); !slices.Equal(got, []string{"sms delivered "}) {
		t.Errorf("delivered: %v", got)
	}
}
