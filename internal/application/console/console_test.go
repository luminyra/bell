//go:build integration

package console_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/luminyra/bell/internal/adapter/persistence"
	"github.com/luminyra/bell/internal/adapter/persistence/migrations"
	"github.com/luminyra/bell/internal/application/catalog"
	"github.com/luminyra/bell/internal/application/console"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/settings"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/hail"
	"github.com/luminyra/wake"
)

// sender sends mail through send.
type sender struct {
	send func(ctx context.Context) error
	sent int
}

func (s *sender) Email(ctx context.Context, _, _ string, _ templates.Content, _ string) (string, error) {
	s.sent++
	return "", s.send(ctx)
}

func (*sender) SMS(context.Context, string, notifications.SMSMessage) (string, error) { return "", nil }
func (*sender) Push(context.Context, string, string, templates.Content, notify.Notification) error {
	return nil
}

func (*sender) Chat(context.Context, string, notify.Channel, notifications.ChatMessage) (string, error) {
	return "", nil
}
func (*sender) Webhook(context.Context, string, hail.Event) error { return nil }

// brokenStore cannot record the outcome of a test.
type brokenStore struct{ *persistence.Store }

var errDown = errors.New("the database is down")

func (brokenStore) FinishTest(context.Context, console.TestRecord) error { return errDown }

type limiter struct{ held bool }

func (l *limiter) Allow(context.Context, string, notify.Channel, string) bool { return !l.held }

func TestSendTest(t *testing.T) {
	db := casktest.Open(t, "BELL_TEST_DATABASE_URL", migrations.FS)
	store := persistence.New(db)
	trail, err := wake.NewSQL(db, wake.SQLConfig{Table: "bell_audit"})
	if err != nil {
		t.Fatal(err)
	}
	sql, err := migrations.FS.ReadFile("0001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range trail.Schema() {
		if !strings.Contains(string(sql), stmt) {
			t.Errorf("0001_init.sql lacks %s", stmt)
		}
	}
	log, err := wake.New(trail, wake.Options{})
	if err != nil {
		t.Fatal(err)
	}
	files, err := templates.Load(templates.Options{Categories: []templates.Category{{Name: "c"}}})
	if err != nil {
		t.Fatal(err)
	}
	provider, limits := &sender{}, &limiter{}
	c := &catalog.Service{Store: store, Builtin: files}
	apps := &settings.Service{Store: store, Audit: log}
	if err := db.Tx(wake.WithOrigin(t.Context(), wake.Origin{Actor: wake.UserActor("root")}), func(ctx context.Context) error {
		_, err := apps.AddApp(ctx, settings.App{ID: "a", Enabled: true, DefaultLocale: "en"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	s := &console.Service{
		Store: store, Settings: apps, Catalog: c, Audit: log,
		Notifications: &notifications.Service{Store: store, Senders: provider, Templates: c, Limits: limits, Apps: notifications.AppMap{"a": {Email: true}}},
	}
	ctx := wake.WithOrigin(t.Context(), wake.Origin{Actor: wake.UserActor("root")})
	if _, err := c.Create(ctx, "a", "t", templates.Definition{Category: "c", Channels: []notify.Channel{notify.Email},
		Texts: map[string]map[notify.Channel]templates.Text{"en": {notify.Email: {Subject: "S", Text: "T"}}}}); err != nil {
		t.Fatal(err)
	}
	request := console.TestRequest{App: "a", Name: "t", Revision: 1, Channel: notify.Email, Address: "me@example.com"}
	outcomes := func() []string {
		t.Helper()
		page, err := s.AuditEvents(ctx, wake.Query{Stream: "a", Ascending: true})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range page.Events {
			out = append(out, strings.TrimSpace(string(e.Outcome)+" "+e.Reason))
		}
		return out[2:] // after those of the app and its inbox.
	}

	// The operator closes the page while the provider is asked: the mail
	// and its outcome are not lost.
	leaving, leave := context.WithCancel(ctx)
	provider.send = func(ctx context.Context) error {
		leave()
		if _, ok := ctx.Deadline(); !ok {
			t.Error("no deadline")
		}
		return ctx.Err()
	}
	if r, err := s.SendTest(leaving, "one", request); err != nil || r.State != console.TestSent {
		t.Errorf("left: %+v %v", r, err)
	}
	if got := outcomes(); !slices.Equal(got, []string{"pending", "success"}) {
		t.Errorf("audit: %q", got)
	}

	// The outcome cannot be recorded: asking again does not send again.
	provider.send = func(context.Context) error { return nil }
	s2 := &console.Service{Store: brokenStore{store}, Settings: s.Settings, Catalog: c, Audit: log, Notifications: s.Notifications}
	if _, err := s2.SendTest(ctx, "two", request); !errors.Is(err, errDown) {
		t.Errorf("unrecorded: %v", err)
	}
	if r, err := s.SendTest(ctx, "two", request); err != nil || r.State != console.TestPending || provider.sent != 2 {
		t.Errorf("unknown: %+v %v, sent %d", r, err, provider.sent)
	}

	// Over a limit, refused, and failed.
	limits.held = true
	if r, err := s.SendTest(ctx, "three", request); err != nil || r.State != console.TestFailed || r.Error != "Too many notifications. Try again later." || provider.sent != 2 {
		t.Errorf("limited: %+v %v", r, err)
	}
	limits.held = false
	provider.send = func(context.Context) error {
		return errors.Join(notifications.ErrRefused, errors.New("no\x00 such \xff mailbox me@example.com"))
	}
	if r, err := s.SendTest(ctx, "four", request); err != nil || r.State != console.TestFailed || !strings.Contains(r.Error, "such") {
		t.Errorf("refused: %+v %v", r, err)
	}
	provider.send = func(context.Context) error { return errors.New("timeout") }
	if r, err := s.SendTest(ctx, "five", request); err != nil || r.State != console.TestFailed || r.Error != "timeout" {
		t.Errorf("failed: %+v %v", r, err)
	}
	if got := outcomes()[3:]; !slices.Equal(got, []string{"pending", "failed rate_limited", "pending", "failed refused", "pending", "failed error"}) {
		t.Errorf("audit: %q", got)
	}

	// The provider had the message and did not answer: it may have gone out, so
	// asking again tells that and sends nothing.
	for id, cut := range map[string]error{"timeout": context.DeadlineExceeded, "reset": &net.OpError{Op: "read", Err: syscall.ECONNRESET}, "cut": io.ErrUnexpectedEOF} {
		provider.send = func(context.Context) error { return fmt.Errorf("sms: %w", cut) }
		before := provider.sent
		for range 2 {
			if r, err := s.SendTest(ctx, id, request); err != nil || r.State != console.TestPending || !strings.Contains(r.Error, cut.Error()) || provider.sent != before+1 {
				t.Errorf("%s: %+v %v, sent %d", id, r, err, provider.sent-before)
			}
		}
	}
	if got := outcomes()[9:11]; !slices.Equal(got, []string{"pending", "pending error"}) {
		t.Errorf("audit: %q", got)
	}
	// It never had it.
	for id, early := range map[string]error{"dial": &net.OpError{Op: "dial", Err: os.ErrDeadlineExceeded}, "greeting": errors.Join(notifications.ErrNotSent, context.DeadlineExceeded)} {
		provider.send = func(context.Context) error { return early }
		if r, err := s.SendTest(ctx, id, request); err != nil || r.State != console.TestFailed {
			t.Errorf("%s: %+v %v", id, r, err)
		}
	}
	if _, err := s.SendTest(ctx, "six", console.TestRequest{App: "none"}); !errors.Is(err, notify.ErrUnknownApp) {
		t.Errorf("no app: %v", err)
	}

	// Records of tests go with the notifications of their time.
	if n, err := store.Housekeep(ctx, time.Now().Add(time.Hour), time.Time{}); err != nil || n != 10 {
		t.Errorf("housekeep: %d %v", n, err)
	}
}
