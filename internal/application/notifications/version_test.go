//go:build integration

package notifications_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/luminyra/bell/internal/adapter/persistence"
	"github.com/luminyra/bell/internal/application/catalog"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
)

// TestVersionKept checks that a notification keeps the version of its
// template that was live when it was accepted, through planning, retries and
// fallbacks, whatever is published meanwhile.
func TestVersionKept(t *testing.T) {
	s, st := setup(t)
	ctx := t.Context()
	files, ok := s.Templates.(*templates.Set)
	if !ok {
		t.Fatal("templates")
	}
	c := &catalog.Service{Store: s.Store.(*persistence.Store), Builtin: files}
	s.Templates = c
	to := func(subject string, fallback notify.Channel) templates.Definition {
		return templates.Definition{
			Category: "c", Channels: []notify.Channel{notify.SMS}, Fallback: map[notify.Channel]notify.Channel{notify.SMS: fallback},
			Texts: map[string]map[notify.Channel]templates.Text{"en": {
				notify.SMS: {Text: "x"}, notify.Email: {Subject: subject, Text: "T"}, notify.Inbox: {Title: subject},
			}},
		}
	}
	send := func(key string) notify.Notification {
		t.Helper()
		n, _, err := s.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{UserID: "u", Email: "u@example.com"}, Template: "t", IdempotencyKey: key})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	// The configuration's template t goes by webhook, falling back to email.
	before := send("before")
	if _, err := c.Create(ctx, "a", "t", to("one", notify.Email)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Publish(ctx, "a", "t", 1); err != nil {
		t.Fatal(err)
	}
	first := send("first")
	if _, err := c.Update(ctx, "a", "t", 1, to("two", notify.Inbox)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Publish(ctx, "a", "t", 2); err != nil {
		t.Fatal(err)
	}
	second := send("second")
	if before.TemplateVersion != 0 || first.TemplateVersion != 1 || second.TemplateVersion != 2 {
		t.Errorf("versions: %d %d %d", before.TemplateVersion, first.TemplateVersion, second.TemplateVersion)
	}
	run(t, s, st)
	for id, want := range map[string][]string{
		before.ID: {"webhook sent "},
		first.ID:  {"sms skipped no_address", "email sent "},
		second.ID: {"sms skipped no_address", "inbox delivered "},
	} {
		if got := states(t, s, id); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
	page, err := s.Inbox(ctx, notifications.User{App: "a", ID: "u"}, 0, notifications.Cursor{}, false)
	if err != nil || len(page.Items) != 1 || page.Items[0].Title != "two" {
		t.Errorf("inbox: %+v %v", page, err)
	}
	// Sent again, it is the first notification with its version.
	again, dup, err := s.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{UserID: "u"}, Template: "t", IdempotencyKey: "first"})
	if err != nil || !dup || again.TemplateVersion != 1 {
		t.Errorf("again: %+v %v %v", again, dup, err)
	}
	// A channel that only the file's template has is not the live one's.
	if _, _, err := s.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{UserID: "u"}, Template: "t", Channels: []notify.Channel{notify.Webhook}}); !errors.Is(err, notify.ErrInvalid) {
		t.Errorf("the file's channel: %v", err)
	}
}

// TestRetryAfterWithdrawal checks that a backend's retry of a Send that was
// accepted gets the first notification, also when the template it named has
// gone or changed its channels since.
func TestRetryAfterWithdrawal(t *testing.T) {
	s, _ := setup(t)
	ctx := t.Context()
	c := &catalog.Service{Store: s.Store.(*persistence.Store), Builtin: s.Templates.(*templates.Set)}
	s.Templates = c
	to := func(ch notify.Channel, text templates.Text) templates.Definition {
		return templates.Definition{Category: "c", Channels: []notify.Channel{ch}, Texts: map[string]map[notify.Channel]templates.Text{"en": {ch: text}}}
	}
	if _, err := c.Create(ctx, "a", "new", to(notify.SMS, templates.Text{Text: "x"})); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Publish(ctx, "a", "new", 1); err != nil {
		t.Fatal(err)
	}
	d := notifications.Draft{Recipient: notify.Recipient{UserID: "u"}, Template: "new", Channels: []notify.Channel{notify.SMS}, IdempotencyKey: "k"}
	first, _, err := s.Send(ctx, "a", d)
	if err != nil {
		t.Fatal(err)
	}
	check := func(when string, refusal error) {
		t.Helper()
		again, dup, err := s.Send(ctx, "a", d)
		if err != nil || !dup || again.ID != first.ID {
			t.Errorf("%s: %q %v %v", when, again.ID, dup, err)
		}
		// Neither another key nor another app's is a retry.
		other := d
		other.IdempotencyKey = "other"
		if _, _, err := s.Send(ctx, "a", other); !errors.Is(err, refusal) {
			t.Errorf("%s, another key: %v", when, err)
		}
		if _, _, err := s.Send(ctx, "b", d); !errors.Is(err, notify.ErrUnknownTemplate) {
			t.Errorf("%s, another app: %v", when, err)
		}
	}
	if _, err := c.Update(ctx, "a", "new", 1, to(notify.Inbox, templates.Text{Title: "x"})); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Publish(ctx, "a", "new", 2); err != nil {
		t.Fatal(err)
	}
	check("another channel", notify.ErrInvalid)
	if _, err := c.Rollback(ctx, "a", "new", 0); err != nil {
		t.Fatal(err)
	}
	check("withdrawn", notify.ErrUnknownTemplate)
}
