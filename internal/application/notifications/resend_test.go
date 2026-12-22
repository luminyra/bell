//go:build integration

package notifications_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/wake"
)

// trail is an audit log that keeps what it is told, or fails.
type trail struct {
	events []wake.Event
	err    error
}

func (r *trail) Record(_ context.Context, e wake.Event) (wake.Event, error) {
	if r.err != nil {
		return e, r.err
	}
	r.events = append(r.events, e)
	return e, nil
}

// never is a limiter that holds everything back.
type never struct{}

func (never) Allow(context.Context, string, notify.Channel, string) bool { return false }

func TestResend(t *testing.T) {
	s, st := setup(t)
	ctx := t.Context()
	log := &trail{}
	s.Audit = log
	send := func(d notifications.Draft) notify.Notification {
		t.Helper()
		n, _, err := s.Send(ctx, "a", d)
		if err != nil {
			t.Fatal(err)
		}
		run(t, s, st) //nolint:contextcheck // run takes its context from t.
		n, err = s.Find(ctx, n.ID)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	refuse := func() { s.Senders = senders{err: errors.Join(notifications.ErrRefused, errors.New("no"))} }
	mail := notifications.Draft{Recipient: notify.Recipient{UserID: "u"}, Template: "s", Channels: []notify.Channel{notify.Email}}

	// The new delivery goes to the address that ward has now.
	refuse()
	n := send(mail)
	moved := notifications.Contact{Found: true, Email: "new@example.com"}
	s.Directory = directory{t: t, contact: &moved}
	s.Senders = senders{}
	sent, err := s.Resend(ctx, n.Deliveries[0].ID())
	if err != nil || sent.Duplicate || len(sent.Notification.Deliveries) != 2 {
		t.Fatalf("resend: %+v %v", sent, err)
	}
	if d := sent.Notification.Deliveries[1]; d.ID() != sent.NewID || d.State != notify.Pending || d.Address != "new@example.com" || d.ResendOf != n.Deliveries[0].ID() || d.Attempts != 0 {
		t.Errorf("new delivery: %+v", d)
	}
	run(t, s, st)
	if got := states(t, s, n.ID); !slices.Equal(got, []string{"email failed refused", "email sent "}) {
		t.Errorf("states: %q", got)
	}
	// Again, even after it was sent, it is the same.
	again, err := s.Resend(ctx, n.Deliveries[0].ID())
	if err != nil || !again.Duplicate || again.NewID != sent.NewID || len(st.take()) != 0 || len(log.events) != 1 {
		t.Errorf("again: %+v %v, %d recorded", again, err, len(log.events))
	}

	// One that a limit held back can be sent again, and again if it fails.
	s.Limits = never{}
	n = send(mail)
	first, err := s.Resend(ctx, n.Deliveries[0].ID())
	if err != nil {
		t.Fatal(err)
	}
	run(t, s, st)
	s.Limits = nil
	if _, err := s.Resend(ctx, first.NewID); err != nil {
		t.Fatal(err)
	}
	run(t, s, st)
	if got := states(t, s, n.ID); !slices.Equal(got, []string{"email throttled rate_limited", "email throttled rate_limited", "email sent "}) {
		t.Errorf("throttled: %q", got)
	}

	// What can no longer be recorded is not sent.
	refuse()
	n = send(mail)
	log.err = errors.New("the log is full")
	if _, err := s.Resend(ctx, n.Deliveries[0].ID()); !errors.Is(err, log.err) {
		t.Errorf("unrecorded: %v", err)
	}
	log.err = nil
	if got := states(t, s, n.ID); len(got) != 1 || len(st.take()) != 0 {
		t.Errorf("unrecorded, yet %q", got)
	}

	// A user who opted out meanwhile, or whom ward no longer has, gets
	// nothing; nor does one that expired.
	refused := func(name string, id string) {
		t.Helper()
		if _, err := s.Resend(ctx, id); !errors.Is(err, notify.ErrNotResendable) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := s.SetPreferences(ctx, notifications.User{App: "a", ID: "u"}, notify.Preferences{OptOuts: []notify.OptOut{{Category: "c"}}}); err != nil {
		t.Fatal(err)
	}
	refused("opted out", n.Deliveries[0].ID())
	if _, err := s.SetPreferences(ctx, notifications.User{App: "a", ID: "u"}, notify.Preferences{}); err != nil {
		t.Fatal(err)
	}
	s.Directory = directory{t: t, contact: &notifications.Contact{}}
	refused("gone", n.Deliveries[0].ID())
	s.Directory = directory{t: t, err: errors.New("ward is down")}
	if _, err := s.Resend(ctx, n.Deliveries[0].ID()); err == nil || errors.Is(err, notify.ErrNotResendable) {
		t.Errorf("ward down: %v", err)
	}
	s.Directory = directory{t: t}
	late := mail
	late.ExpireTime = time.Now().Add(time.Hour)
	n = send(late)
	s.Now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	refused("expired", n.Deliveries[0].ID())
	s.Now = nil
	if _, err := s.Resend(ctx, ""); !errors.Is(err, notify.ErrInvalid) {
		t.Errorf("no ID: %v", err)
	}
	if _, err := s.Resend(ctx, "none"); !errors.Is(err, notify.ErrNotFound) {
		t.Errorf("none: %v", err)
	}
}
