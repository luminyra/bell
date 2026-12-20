package hook_test

import (
	"context"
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

type sender struct{ got []notifications.Draft }

func (s *sender) Send(_ context.Context, _ string, d notifications.Draft) (notify.Notification, bool, error) {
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
	h := &hook.WardTexts{Sender: s, Secrets: []hail.Secret{secret}, Apps: []string{"a"}, Now: func() time.Time { return now }}
	post := func(body string) int {
		r := httptest.NewRequest(http.MethodPost, "/hooks/ward/sms", strings.NewReader(body))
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

	// A body over the limit is 413; one that cannot be read is 400.
	big := httptest.NewRequest(http.MethodPost, "/hooks/ward/sms", strings.NewReader(strings.Repeat("x", 65<<10)))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, big)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("too large: %d", w.Code)
	}
	broken := httptest.NewRequest(http.MethodPost, "/hooks/ward/sms", errReader{})
	w = httptest.NewRecorder()
	h.ServeHTTP(w, broken)
	if w.Code != http.StatusBadRequest {
		t.Errorf("unreadable: %d", w.Code)
	}
}
