package hook_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/luminyra/bell/internal/adapter/sms"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/port/hook"
)

type reporter struct{ got []notifications.SMSReport }

func (r *reporter) SMSReport(_ context.Context, app string, rep notifications.SMSReport) error {
	r.got = append(r.got, rep)
	return nil
}

func TestTwilioReports(t *testing.T) {
	const cb = "https://bell.example.com/hooks/sms/twilio/a"
	rep := &reporter{}
	mux := http.NewServeMux()
	mux.Handle("POST /hooks/sms/twilio/{app}", &hook.TwilioReports{Reporter: rep, App: func(id string) (hook.TwilioApp, bool) { return hook.TwilioApp{URL: cb, AuthToken: "tok"}, id == "a" }})
	post := func(app string, form url.Values, sig string) int {
		req := httptest.NewRequest(http.MethodPost, "/hooks/sms/twilio/"+app, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Twilio-Signature", sig)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w.Code
	}
	form := url.Values{"MessageSid": {"SM1"}, "MessageStatus": {"delivered"}}
	if c := post("a", form, sms.TwilioSignature("tok", cb, form)); c != http.StatusNoContent {
		t.Fatalf("signed: %d", c)
	}
	if c := post("a", form, sms.TwilioSignature("other", cb, form)); c != http.StatusForbidden {
		t.Fatalf("forged: %d", c)
	}
	if c := post("b", form, ""); c != http.StatusNotFound {
		t.Fatalf("unknown app: %d", c)
	}
	sent := url.Values{"MessageSid": {"SM1"}, "MessageStatus": {"sent"}}
	if c := post("a", sent, sms.TwilioSignature("tok", cb, sent)); c != http.StatusNoContent {
		t.Fatalf("interim: %d", c)
	}
	if len(rep.got) != 1 || rep.got[0].ProviderID != "SM1" || !rep.got[0].Delivered {
		t.Fatalf("reports: %+v", rep.got)
	}
}
