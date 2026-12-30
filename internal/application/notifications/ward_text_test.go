//go:build integration

package notifications_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/hail"
)

// texter is an SMS provider that quotes what it refuses, and an endpoint of
// the app that keeps what it is handed.
type texter struct {
	senders
	refuse bool
	sent   *[]string
	handed *[]hail.Event
}

func (x texter) SMS(_ context.Context, _ string, m notifications.SMSMessage) (string, error) {
	if x.refuse {
		return "", errors.Join(notifications.ErrRefused, errors.New("not sent: "+m.Text))
	}
	*x.sent = append(*x.sent, m.Text)
	return "pid", nil
}

func (x texter) Webhook(_ context.Context, _ string, e hail.Event) error {
	*x.handed = append(*x.handed, e)
	return nil
}

func TestTextedCodeStaysSecret(t *testing.T) {
	s, st := setup(t)
	ctx, now := t.Context(), time.Now()
	s.Now = func() time.Time { return now }
	set, err := templates.Load(templates.Options{
		Templates: []templates.Template{{Name: notify.WardTextCode, Channels: []notify.Channel{notify.SMS},
			Fallback: map[notify.Channel]notify.Channel{notify.SMS: notify.Webhook}}},
	}, fstest.MapFS{"en.toml": {Data: []byte("ward = { sms = { code = { sms = { text = \"Code {code}\" }, webhook = { title = \"Code {code}\" } } } }")}})
	if err != nil {
		t.Fatal(err)
	}
	s.Templates = set
	s.Audit = &trail{}
	var sent []string
	var handed []hail.Event
	s.Senders = texter{refuse: true, sent: &sent, handed: &handed}

	n, _, err := s.Send(ctx, "a", notifications.Draft{
		Recipient: notify.Recipient{Phone: "+8613800138000"}, Template: notify.WardTextCode, Channels: []notify.Channel{notify.SMS},
		Data: map[string]string{"code": "482913", "minutes": "5"}, ExpireTime: now.Add(5 * time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	run(t, s, st)
	// The text failed, and nobody else is told what it said.
	if got := states(t, s, n.ID); !slices.Equal(got, []string{"sms failed refused", "webhook skipped not_allowed"}) || len(handed) != 0 {
		t.Fatalf("states %q, handed on %d", got, len(handed))
	}
	if n, err = s.Find(ctx, n.ID); err != nil {
		t.Fatal(err)
	}
	failed := n.Deliveries[0]
	if strings.Contains(failed.Error, "482913") || !strings.Contains(failed.Error, "Code ***") {
		t.Errorf("the provider's words: %q", failed.Error)
	}
	// It can still be sent again, with the code.
	s.Senders = texter{sent: &sent, handed: &handed}
	if _, err := s.Resend(ctx, failed.ID()); err != nil {
		t.Fatal(err)
	}
	run(t, s, st)
	if !slices.Equal(sent, []string{"Code 482913"}) {
		t.Errorf("sent again: %q", sent)
	}
	// Once it expired the code goes, and not before.
	for _, want := range []int{2, 0} {
		if _, err := s.Housekeep(ctx, notifications.Keep{Notifications: time.Hour, WardMail: time.Hour, ReadInbox: time.Hour}); err != nil {
			t.Fatal(err)
		}
		if n, err = s.Find(ctx, n.ID); err != nil || len(n.Data) != want {
			t.Fatalf("%d values left, want %d: %v", len(n.Data), want, err)
		}
		now = now.Add(6 * time.Minute)
	}
}
