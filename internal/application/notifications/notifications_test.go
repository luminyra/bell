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

	"github.com/luminyra/bell/api/event"
	"github.com/luminyra/bell/internal/adapter/persistence"
	"github.com/luminyra/bell/internal/adapter/persistence/dbtest"
	"github.com/luminyra/bell/internal/adapter/sms"
	"github.com/luminyra/bell/internal/adapter/templates"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/dove"
	"github.com/luminyra/hail"
)

// staged keeps what the service stages, for the test to run by hand.
type staged struct {
	mu   sync.Mutex
	msgs []dove.Message
}

func (s *staged) Stage(_ context.Context, msgs ...dove.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.msgs = append(s.msgs, msgs...)
	return nil
}

func (s *staged) take() []dove.Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.msgs
	s.msgs = nil
	return out
}

type directory struct{ err error }

func (d directory) Contact(context.Context, string, string) (notifications.Contact, error) {
	return notifications.Contact{Found: true, Email: "u@example.com"}, d.err
}

type senders struct{ err error }

func (s senders) Email(context.Context, string, string, templates.Content, string) error {
	return s.err
}
func (s senders) SMS(_ context.Context, _ string, m sms.Message) (string, error) {
	if s.err != nil {
		return "", s.err
	}
	return "pid-" + m.To, nil
}
func (s senders) Push(context.Context, string, string, templates.Content, notify.Notification) error {
	return s.err
}
func (s senders) Webhook(context.Context, string, hail.Event) error { return s.err }

type events struct{ types []event.Type }

func (e *events) Publish(_ context.Context, _, _ string, t event.Type, _ any) error {
	e.types = append(e.types, t)
	return nil
}

func setup(t *testing.T) (*notifications.Service, *staged, *events) {
	t.Helper()
	set, err := templates.Load(templates.Options{
		Categories: []templates.Category{{Name: "c"}},
		Templates: []templates.Template{{Name: "t", Category: "c", Channels: []notify.Channel{notify.Webhook},
			Fallback: map[notify.Channel]notify.Channel{notify.Webhook: notify.Email}},
			{Name: "s", Category: "c", Channels: []notify.Channel{notify.SMS},
				Fallback: map[notify.Channel]notify.Channel{notify.SMS: notify.Email}}},
	}, fstest.MapFS{"en.toml": {Data: []byte("t = { email = { subject = \"S\", text = \"T\" }, webhook = { title = \"W\" } }\ns = { email = { subject = \"S\", text = \"T\" }, sms = { text = \"X\" } }")}})
	if err != nil {
		t.Fatal(err)
	}
	st, ev := &staged{}, &events{}
	return &notifications.Service{
		Store: persistence.New(dbtest.DB(t)), Stage: st, Directory: directory{}, Senders: senders{}, Templates: set,
		Events: ev, Apps: map[string]notifications.App{"a": {Email: true, Webhook: true, SMS: true}},
	}, st, ev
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
	s, st, ev := setup(t)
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
	if err := s.WebhookOutcome(ctx, hook.ID, false, "gone"); err != nil {
		t.Fatal(err)
	}
	run(t, s, st)
	if got := states(t, s, n.ID); !slices.Equal(got, []string{"webhook failed error", "email sent "}) {
		t.Errorf("states: %v", got)
	}
	// Outcomes of what is not a sent webhook are ignored.
	for _, id := range []string{hook.ID, "nope"} {
		if err := s.WebhookOutcome(ctx, id, true, ""); err != nil {
			t.Error(err)
		}
	}
	if !slices.Contains(ev.types, event.DeliveryFinished) {
		t.Errorf("events: %v", ev.types)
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
	if err := s.GiveUp(ctx, notifications.TopicDeliver, got.Deliveries[0].ID, "down"); err != nil {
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
	s, st, _ := setup(t)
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
	s.Directory = directory{err: errors.New("down")}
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
	if n, err := s.Housekeep(ctx, -2*time.Hour, time.Hour); err != nil || n == 0 {
		t.Errorf("housekeep: %d %v", n, err)
	}
}

// poller answers with fixed reports and records what it was asked about.
type poller struct {
	reports []sms.Report
	asked   []sms.Sent
}

func (p *poller) Poll(_ context.Context, sent []sms.Sent) ([]sms.Report, error) {
	p.asked = append(p.asked, sent...)
	return p.reports, nil
}

func TestSMSReports(t *testing.T) {
	s, st, ev := setup(t)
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
	p := &poller{reports: []sms.Report{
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
	if err := s.SMSReport(ctx, "a", sms.Report{ProviderID: "pid-+8613800138002", Delivered: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.SMSReport(ctx, "a", sms.Report{ProviderID: "pid-+8613800138002"}); err != nil {
		t.Fatal(err)
	}
	if got := states(t, s, quiet); !slices.Equal(got, []string{"sms delivered "}) {
		t.Errorf("callback: %v", got)
	}
	if !slices.Contains(ev.types, event.DeliveryFinished) {
		t.Errorf("events: %v", ev.types)
	}
}
