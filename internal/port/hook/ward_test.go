package hook_test

import (
	"context"
	"errors"
	"io"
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

type sender struct {
	got []notifications.Draft
	err error
}

func (s *sender) Send(_ context.Context, _ string, d notifications.Draft) (notify.Notification, bool, error) {
	if s.err != nil {
		return notify.Notification{}, false, s.err
	}
	s.got = append(s.got, d)
	return notify.Notification{}, false, nil
}

// errReader fails every read.
type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestWardTexts(t *testing.T) {
	secret := hail.NewSecret()
	now := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	s := &sender{}
	h := (&hook.WardTexts{Sender: s, Secrets: []hail.Secret{secret}, Serves: func(app string) bool { return app == "a" }, Now: func() time.Time { return now }}).Handler()
	post := func(body string) int {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/hooks/ward/sms", strings.NewReader(body))
		hail.SetHeaders(r.Header, "msg_1", time.Now(), []byte(body), secret)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	code := func(expire string) string {
		return `{"type":"sms.code","data":{"appId":"a","to":"+8613800138000","code":"123456"` + expire + `}}`
	}
	if got := post(code(`,"expireTime":"2026-12-20T08:05:00Z"`)); got != http.StatusNoContent || len(s.got) != 1 || s.got[0].Data["minutes"] != "5" {
		t.Fatalf("code: %d %+v", got, s.got)
	}
	// A code without an expiry is dropped, not worded as a huge negative
	// number of minutes.
	if got := post(code("")); got != http.StatusNoContent || len(s.got) != 1 {
		t.Errorf("no expireTime: %d %+v", got, s.got)
	}

	// A retry would not help these, and ward would make one after any answer
	// but a 2xx.
	for name, body := range map[string]string{
		"malformed":    `{"type":"sms.code","data":7}`,
		"not JSON":     `text`,
		"unknown type": `{"type":"sms.other","data":{"appId":"a"}}`,
		"another app":  `{"type":"sms.notice","data":{"appId":"b","to":"+8613800138000"}}`,
	} {
		if got := post(body); got != http.StatusNoContent || len(s.got) != 1 {
			t.Errorf("%s: %d %+v", name, got, s.got)
		}
	}
	notice := `{"type":"sms.notice","data":{"appId":"a","to":"+8613800138000","purpose":"password_changed"}}`
	s.err = notify.Invalid("recipient", "The number is invalid.")
	if got := post(notice); got != http.StatusNoContent {
		t.Errorf("an invalid number: %d", got)
	}
	s.err = errors.New("database down")
	if got := post(notice); got != http.StatusInternalServerError {
		t.Errorf("not stored: %d", got)
	}
	unsigned := httptest.NewRecorder()
	h.ServeHTTP(unsigned, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/hooks/ward/sms", strings.NewReader(notice)))
	if unsigned.Code != http.StatusUnauthorized {
		t.Errorf("unsigned: %d", unsigned.Code)
	}

	// A body over the limit is 413; one that cannot be read is 400.
	big := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/hooks/ward/sms", strings.NewReader(strings.Repeat("x", 65<<10)))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, big)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("too large: %d", w.Code)
	}
	broken := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/hooks/ward/sms", errReader{})
	w = httptest.NewRecorder()
	h.ServeHTTP(w, broken)
	if w.Code != http.StatusBadRequest {
		t.Errorf("unreadable: %d", w.Code)
	}
}
