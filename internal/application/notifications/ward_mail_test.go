//go:build integration

package notifications_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/seal/safe"
)

func keyring(t *testing.T) *safe.Keyring {
	t.Helper()
	k, err := safe.ParseKeyring(safe.GenerateKey())
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// The text of a link or code is sealed while it waits, and gone as soon as
// nothing more is sent, however that comes about.
func TestWardMailIsSealedThenWiped(t *testing.T) {
	s, st := setup(t)
	ctx, now := t.Context(), time.Now()
	s.Now = func() time.Time { return now }
	key := keyring(t)
	s.Sealer = key
	accept := func(id string) string {
		t.Helper()
		n, duplicate, err := s.SendWardMail(ctx, "a", notifications.WardMail{
			ID: id, Template: notify.WardMailCode, To: "ada@example.com", Subject: "Code", Text: "Enter 123456", ExpireTime: now.Add(10 * time.Minute),
		})
		if err != nil || duplicate {
			t.Fatal(duplicate, err)
		}
		return n.ID
	}
	data := func(id string) map[string]string {
		t.Helper()
		n, err := s.Get(ctx, "a", id)
		if err != nil {
			t.Fatal(err)
		}
		return n.Data
	}
	sealed := func(id string) {
		t.Helper()
		if d := data(id); len(d) != 1 || !strings.HasPrefix(d["sealed"], safe.Scheme+":") || strings.Contains(d["sealed"], "123456") {
			t.Errorf("stored as %v", d)
		}
	}
	wiped := func(what, id, state string) {
		t.Helper()
		if d := data(id); len(d) != 0 {
			t.Errorf("%s: left %v", what, d)
		}
		if got := states(t, s, id); state != "" && (len(got) != 1 || got[0] != state) {
			t.Errorf("%s: %v", what, got)
		}
	}

	// Without its key a mail waits, and goes out once the key is back.
	id := accept("1")
	sealed(id)
	if err := s.Plan(ctx, string(st.take()[0].Payload)); err != nil {
		t.Fatal(err)
	}
	delivery := string(st.take()[0].Payload)
	for _, wrong := range []notifications.Sealer{nil, keyring(t)} {
		s.Sealer = wrong
		if err := s.Deliver(ctx, delivery); err == nil {
			t.Error("delivered without the key")
		}
		sealed(id)
	}
	s.Sealer = key
	if err := s.Deliver(ctx, delivery); err != nil {
		t.Fatal(err)
	}
	wiped("sent", id, "email sent ")

	id = accept("2")
	s.Senders = senders{err: notifications.ErrRefused}
	run(t, s, st)
	wiped("refused", id, "email failed refused")

	// The relay gives up on a delivery, or on planning.
	id = accept("3")
	if err := s.Plan(ctx, string(st.take()[0].Payload)); err != nil {
		t.Fatal(err)
	}
	if err := s.GiveUp(ctx, notifications.TopicDeliver, string(st.take()[0].Payload), "down"); err != nil {
		t.Fatal(err)
	}
	wiped("given up", id, "email failed error")
	id = accept("4")
	st.take()
	if err := s.GiveUp(ctx, notifications.TopicPlan, id, "down"); err != nil {
		t.Fatal(err)
	}
	wiped("not planned", id, "")

	// Every channel is skipped.
	apps := s.Apps
	id = accept("5")
	s.Apps = notifications.AppMap{"a": {}}
	run(t, s, st)
	wiped("skipped", id, "email skipped not_configured")
	s.Apps = apps

	// It expires in the queue; or the relay never comes to it, and the
	// housekeeping does.
	id = accept("6")
	left := accept("7")
	msgs := st.take()
	now = now.Add(11 * time.Minute)
	if err := s.Plan(ctx, string(msgs[0].Payload)); err != nil {
		t.Fatal(err)
	}
	run(t, s, st)
	wiped("expired", id, "email expired expired")
	sealed(left)
	if n, err := s.Housekeep(ctx, notifications.Keep{Notifications: 24 * time.Hour, WardMail: 24 * time.Hour, ReadInbox: 24 * time.Hour}); err != nil || n != 1 {
		t.Errorf("housekeeping: %d %v", n, err)
	}
	wiped("never planned", left, "")
}

// While the app has no email that can be used, ward keeps its mail: the
// settings are changed in the console, and may be repaired there.
func TestWardMailNeedsAnAppWithEmail(t *testing.T) {
	s, st := setup(t)
	s.Sealer = keyring(t)
	apps := s.Apps
	for name, a := range map[string]notifications.AppMap{
		"unknown": {}, "without email": {"a": {SMS: true}}, "unusable": {"a": {Email: true, Unusable: true}},
	} {
		s.Apps = a
		_, _, err := s.SendWardMail(t.Context(), "a", wardMail("1", notify.WardMailLink, time.Now().Add(time.Hour)))
		if err == nil || errors.Is(err, notify.ErrInvalid) || len(st.take()) != 0 {
			t.Errorf("%s: %v", name, err)
		}
	}
	s.Apps = apps
	if _, duplicate, err := s.SendWardMail(t.Context(), "a", wardMail("1", notify.WardMailLink, time.Now().Add(time.Hour))); err != nil || duplicate {
		t.Errorf("once it has email: %v %v", duplicate, err)
	}
}

func TestWardMailRefusesWhatCannotBeSent(t *testing.T) {
	s, st := setup(t)
	good := notifications.WardMail{ID: "1", Template: notify.WardMailLink, To: "ada@example.com", Subject: "S", Text: "T", ExpireTime: time.Now().Add(time.Hour)}
	if _, _, err := s.SendWardMail(t.Context(), "a", good); err == nil || errors.Is(err, notify.ErrInvalid) {
		t.Errorf("without a key: %v", err)
	}
	s.Sealer = keyring(t)
	for name, change := range map[string]func(*notifications.WardMail){
		"no ID":            func(m *notifications.WardMail) { m.ID = "" },
		"a long ID":        func(m *notifications.WardMail) { m.ID = strings.Repeat("x", 200) },
		"another template": func(m *notifications.WardMail) { m.Template = "s" },
		"no such template": func(m *notifications.WardMail) { m.Template = "ward.mail.other" },
		"no expiry":        func(m *notifications.WardMail) { m.ExpireTime = time.Time{} },
		"expired":          func(m *notifications.WardMail) { m.ExpireTime = time.Now().Add(-time.Hour) },
		"no address":       func(m *notifications.WardMail) { m.To = "" },
		"two addresses":    func(m *notifications.WardMail) { m.To = "a@example.com, b@example.com" },
		"no subject":       func(m *notifications.WardMail) { m.Subject = "" },
		"two lines":        func(m *notifications.WardMail) { m.Subject = "a\nBcc: b@example.com" },
		"no text":          func(m *notifications.WardMail) { m.Text = "" },
		"NUL":              func(m *notifications.WardMail) { m.Text = "a\x00b" },
		"a long text":      func(m *notifications.WardMail) { m.Text = strings.Repeat("x", 65<<10) },
	} {
		m := good
		change(&m)
		want := notify.ErrInvalid
		if name == "no such template" {
			want = notify.ErrUnknownTemplate
		}
		if _, _, err := s.SendWardMail(t.Context(), "a", m); !errors.Is(err, want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(st.take()) != 0 {
		t.Error("staged something")
	}
	// Its text may be longer than a backend's data.
	good.Text = strings.Repeat("字", 10_000)
	if _, _, err := s.SendWardMail(t.Context(), "a", good); err != nil {
		t.Error(err)
	}
	if err := s.CheckTest(notifications.Test{App: "a", Channel: notify.Email, Address: "a@example.com"}); err == nil {
		t.Error("a test without a template")
	}
}

// server is a mail server that answers with id or err, and keeps whom it was
// asked to mail.
type server struct {
	senders
	id  string
	err error
	to  *[]string
}

func (s server) Email(_ context.Context, _, to string, _ templates.Content, _ string) (string, error) {
	*s.to = append(*s.to, to)
	return s.id, s.err
}

// moved is a store in which someone gave the deliveries another address.
type moved struct {
	notifications.Store
	to string
}

func (m moved) Delivery(ctx context.Context, id string) (notify.Delivery, error) {
	d, err := m.Store.Delivery(ctx, id)
	d.Address = m.to
	return d, err
}

func wardMail(id, template string, expire time.Time) notifications.WardMail {
	return notifications.WardMail{ID: id, Template: template, To: "ada@example.com", Subject: "Reset", Text: "Open https://x.test/?token=topsecret", ExpireTime: expire}
}

// planned accepts m and plans it, and returns the IDs of the notification
// and of its delivery.
func planned(t *testing.T, s *notifications.Service, st *staged, m notifications.WardMail) (string, string) {
	t.Helper()
	n, _, err := s.SendWardMail(t.Context(), "a", m)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Plan(t.Context(), string(st.take()[0].Payload)); err != nil {
		t.Fatal(err)
	}
	return n.ID, string(st.take()[0].Payload)
}

// Whatever ID the server names, a mail that it took is recorded as sent, and
// so goes out once.
func TestOddProviderIDsDoNotSendAgain(t *testing.T) {
	s, st := setup(t)
	s.Sealer = keyring(t)
	for i, id := range []string{"<a\x00b@x>", "<\xff@x>", "<\x1b[31m@x>", "<信@x>", "<" + strings.Repeat("a", 3<<20) + "@x>", "<good@x>"} {
		var to []string
		s.Senders = server{id: id, to: &to}
		n, delivery := planned(t, s, st, wardMail(fmt.Sprint(i), notify.WardMailLink, time.Now().Add(time.Hour)))
		for range 3 {
			if err := s.Deliver(t.Context(), delivery); err != nil {
				t.Errorf("%.20q: %v", id, err)
			}
		}
		d, err := s.Store.Delivery(t.Context(), delivery)
		if err != nil || d.State != notify.Sent || len(to) != 1 {
			t.Errorf("%.20q: %s, sent %d times, %v", id, d.State, len(to), err)
		}
		if want := id == "<good@x>"; (d.ProviderID != "") != want {
			t.Errorf("%.20q: recorded as %.20q", id, d.ProviderID)
		}
		_ = n
	}
}

// What a server says when it fails is recorded without what PostgreSQL does
// not store, and of a link or a code not at all.
func TestServersWordsAreRecordedSafely(t *testing.T) {
	s, st := setup(t)
	s.Sealer = keyring(t)
	stage := func(err error) error { return fmt.Errorf("smtp: DATA: %w", err) }
	for i, c := range []struct {
		template string
		err      error
		want     string
	}{
		{notify.WardMailLink, stage(textproto.ProtocolError("invalid response code: \"token=topsecret\"")), "smtp: DATA: the server's answer is not SMTP"},
		{notify.WardMailLink, stage(textproto.ProtocolError("")), "smtp: the server's answer is not SMTP"},
		{notify.WardMailLink, stage(&textproto.Error{Code: 451, Msg: "token=topsecret"}), "smtp: the server answered 451"},
		{notify.WardMailNotice, stage(textproto.ProtocolError("short response: try\x00 la\xffter\x1b[31m")), "smtp: DATA: short response: try  later [31m"},
	} {
		var to []string
		s.Senders = server{err: c.err, to: &to}
		_, delivery := planned(t, s, st, wardMail(fmt.Sprint(i), c.template, time.Now().Add(time.Hour)))
		err := s.Deliver(t.Context(), delivery)
		if err == nil || strings.Contains(err.Error(), "topsecret") || err.Error() != "email: not sent; the delivery has the error" {
			t.Errorf("%d: the relay is told %q", i, err)
		}
		d, err := s.Store.Delivery(t.Context(), delivery)
		if err != nil || d.Error != c.want || d.Attempts != 1 || d.State != notify.Pending {
			t.Errorf("%d: recorded %+v, %v", i, d, err)
		}
		// The relay gives up with words of its own making.
		if err := s.GiveUp(t.Context(), notifications.TopicDeliver, delivery, "gave\x00 up \xff"); err != nil {
			t.Errorf("%d: %v", i, err)
		}
	}
}

// A server that refuses a mail for good may quote it, too.
func TestRefusalsQuoteNoLink(t *testing.T) {
	s, st := setup(t)
	s.Sealer = keyring(t)
	var to []string
	s.Senders = server{err: fmt.Errorf("%w: %w", notifications.ErrRefused, &textproto.Error{Code: 554, Msg: "spam: token=topsecret"}), to: &to}
	_, delivery := planned(t, s, st, wardMail("1", notify.WardMailLink, time.Now().Add(time.Hour)))
	if err := s.Deliver(t.Context(), delivery); err != nil {
		t.Fatal(err)
	}
	d, err := s.Store.Delivery(t.Context(), delivery)
	if err != nil || d.State != notify.Failed || d.Reason != notify.ReasonRefused || strings.Contains(d.Error, "topsecret") || !strings.Contains(d.Error, "554") {
		t.Errorf("recorded %+v, %v", d, err)
	}
}

// A link goes to the address that ward named, or to none: whoever changes the
// address in the database does not get it.
func TestWardMailIsBoundToItsAddress(t *testing.T) {
	s, st := setup(t)
	s.Sealer = keyring(t)
	now := time.Now()
	s.Now = func() time.Time { return now }
	var to []string
	s.Senders = server{to: &to}
	n, delivery := planned(t, s, st, wardMail("1", notify.WardMailLink, now.Add(time.Hour)))
	store := s.Store
	s.Store = moved{store, "eve@example.com"}
	if err := s.Deliver(t.Context(), delivery); err == nil || len(to) != 0 {
		t.Errorf("sent to %v, %v", to, err)
	}
	s.Store = store
	if err := s.Deliver(t.Context(), delivery); err != nil || len(to) != 1 || to[0] != "ada@example.com" {
		t.Errorf("sent to %v, %v", to, err)
	}
	if got := states(t, s, n); len(got) != 1 || got[0] != "email sent " {
		t.Error(got)
	}
}

// counter allows the first n.
type counter struct{ n int }

func (c *counter) Allow(context.Context, string) bool { c.n--; return c.n >= 0 }

// More mail than ward usually sends is logged, once per window, and sent.
func TestWardMailVolume(t *testing.T) {
	s, st := setup(t)
	s.Sealer = keyring(t)
	now := time.Now()
	s.Now = func() time.Time { return now }
	var logs bytes.Buffer
	s.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	s.WardVolume = &notifications.WardVolume{Counter: &counter{2}, Limit: 2, Window: time.Hour}
	alerts := func() int { return strings.Count(logs.String(), "ward sends more mail") }
	var to []string
	s.Senders = server{to: &to}
	mail := func(id string) {
		t.Helper()
		if _, _, err := s.SendWardMail(t.Context(), "a", wardMail(id, notify.WardMailLink, now.Add(time.Hour))); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"1", "2", "2", "2"} { // Asked again is not another.
		mail(id)
	}
	if alerts() != 0 {
		t.Error("too early")
	}
	mail("3")
	mail("4")
	if alerts() != 1 {
		t.Errorf("%d alerts", alerts())
	}
	run(t, s, st)
	if len(to) != 4 {
		t.Errorf("sent %d of 4", len(to))
	}
	now = now.Add(time.Hour)
	mail("5")
	if alerts() != 2 || strings.Contains(logs.String(), "ada@") {
		t.Errorf("an hour later: %s", logs.String())
	}
}

// What tells who changed their password when goes sooner than the rest.
func TestWardMailIsKeptShorter(t *testing.T) {
	s, st := setup(t)
	s.Sealer = keyring(t)
	now := time.Now()
	s.Now = func() time.Time { return now }
	notice, _ := planned(t, s, st, wardMail("1", notify.WardMailNotice, time.Time{}))
	link, _ := planned(t, s, st, wardMail("2", notify.WardMailLink, now.Add(time.Hour)))
	other, _, err := s.Send(t.Context(), "a", notifications.Draft{Recipient: notify.Recipient{Email: "ada@example.com"}, Template: "s", Channels: []notify.Channel{notify.Email}})
	if err != nil {
		t.Fatal(err)
	}
	keep := notifications.Keep{Notifications: 30 * 24 * time.Hour, WardMail: 72 * time.Hour, ReadInbox: time.Hour}
	gone := func(id string) bool {
		_, err := s.Get(t.Context(), "a", id)
		return errors.Is(err, notify.ErrNotFound)
	}
	now = now.Add(71 * time.Hour)
	if _, err := s.Housekeep(t.Context(), keep); err != nil || gone(notice) || gone(link) {
		t.Errorf("deleted too early, %v", err)
	}
	now = now.Add(2 * time.Hour)
	if n, err := s.Housekeep(t.Context(), keep); err != nil || n != 2 || !gone(notice) || !gone(link) || gone(other.ID) {
		t.Errorf("deleted %d, %v", n, err)
	}
}
