package hook_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/bell/internal/port/hook"
	"github.com/luminyra/hail"
)

type wardMailer struct {
	app string
	got []notifications.WardMail
	err error
}

func (m *wardMailer) SendWardMail(_ context.Context, app string, w notifications.WardMail) (notify.Notification, bool, error) {
	if m.err != nil {
		return notify.Notification{}, false, m.err
	}
	m.app, m.got = app, append(m.got, w)
	return notify.Notification{ID: "n-1"}, false, nil
}

func TestWardMail(t *testing.T) {
	secret, now := hail.NewSecret(), time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)
	var logs bytes.Buffer
	m := &wardMailer{}
	h := &hook.WardMail{
		Mailer: m, Secrets: []hail.Secret{secret}, App: "platform", Now: func() time.Time { return now },
		Logger: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	}
	post := func(body string, at time.Time, s hail.Secret) int {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/hooks/ward/mail", strings.NewReader(body))
		hail.SetHeaders(r.Header, "msg_1", at, []byte(body), s)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	const link = "https://app.example.com/reset?token=topsecret"
	mail := func(kind, expire string) string {
		return `{"type":"` + kind + `","timestamp":"2026-12-23T08:00:00Z","data":{"appId":"a","template":"reset_password","to":"ada@example.com",` +
			`"subject":"Reset","text":"Open ` + link + `"` + expire + `}}`
	}
	fresh := `,"expireTime":"2026-12-23T09:00:00Z"`

	if got := post(mail("mail.link", fresh), now, secret); got != http.StatusNoContent || len(m.got) != 1 {
		t.Fatalf("a link: %d %+v", got, m.got)
	}
	want := notifications.WardMail{
		ID: "msg_1", Template: notify.WardMailLink, To: "ada@example.com", Subject: "Reset", Text: "Open " + link, ExpireTime: now.Add(time.Hour),
	}
	if m.got[0] != want || m.app != "platform" {
		t.Errorf("got %+v of %s", m.got[0], m.app)
	}
	if got := post(mail("mail.notice", ""), now.Add(-4*time.Minute), secret); got != http.StatusNoContent || len(m.got) != 2 || m.got[1].Template != notify.WardMailNotice {
		t.Errorf("a notice signed minutes ago: %d %+v", got, m.got)
	}

	// None of these reach the mailer.
	for name, c := range map[string]struct {
		body string
		at   time.Time
		by   hail.Secret
		want int
	}{
		"expired":        {mail("mail.link", `,"expireTime":"2026-12-23T08:00:00Z"`), now, secret, http.StatusNoContent},
		"signed too old": {mail("mail.link", fresh), now.Add(-6 * time.Minute), secret, http.StatusUnauthorized},
		"signed ahead":   {mail("mail.link", fresh), now.Add(6 * time.Minute), secret, http.StatusUnauthorized},
		"another secret": {mail("mail.link", fresh), now, hail.NewSecret(), http.StatusUnauthorized},
		"too large":      {mail("mail.link", fresh) + strings.Repeat(" ", 128<<10), now, secret, http.StatusRequestEntityTooLarge},
		"not JSON":       {"Open " + link, now, secret, http.StatusUnprocessableEntity},
		"malformed":      {mail("mail.link", `,"expireTime":"`+link+`"`), now, secret, http.StatusUnprocessableEntity},
		"unknown type":   {mail("mail.other", fresh), now, secret, http.StatusUnprocessableEntity},
	} {
		if got := post(c.body, c.at, c.by); got != c.want || len(m.got) != 2 {
			t.Errorf("%s: %d, want %d; %d mails", name, got, c.want, len(m.got))
		}
	}
	unsigned := httptest.NewRecorder()
	h.ServeHTTP(unsigned, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/hooks/ward/mail", strings.NewReader(mail("mail.link", fresh))))
	if unsigned.Code != http.StatusUnauthorized {
		t.Errorf("unsigned: %d", unsigned.Code)
	}
	broken := httptest.NewRecorder()
	h.ServeHTTP(broken, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/hooks/ward/mail", errReader{}))
	if broken.Code != http.StatusBadRequest {
		t.Errorf("unreadable: %d", broken.Code)
	}

	m.err = notify.Invalid("recipient.email", "The email address is invalid.")
	if got := post(mail("mail.link", fresh), now, secret); got != http.StatusUnprocessableEntity {
		t.Errorf("an invalid address: %d", got)
	}
	m.err = errors.New("database down")
	if got := post(mail("mail.link", fresh), now, secret); got != http.StatusInternalServerError {
		t.Errorf("not stored: %d", got)
	}
	for _, leak := range []string{"topsecret", "ada@example.com", "Open "} {
		if strings.Contains(logs.String(), leak) {
			t.Errorf("the log holds %q:\n%s", leak, logs.String())
		}
	}
	if strings.Count(logs.String(), "ward mail") < 12 {
		t.Errorf("log:\n%s", logs.String())
	}
}
