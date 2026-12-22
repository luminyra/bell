package sms

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
)

// The vector of Twilio's request validators.
func TestTwilioSignatureVector(t *testing.T) {
	params := url.Values{
		"CallSid": {"CA1234567890ABCDE"}, "Digits": {"1234"}, "From": {"+14158675309"},
		"To": {"+18005551212"}, "Caller": {"+14158675309"},
	}
	if got := TwilioSignature("12345", "https://mycompany.com/myapp.php?foo=1&bar=2", params); got != "RSOYDt4T1cUTdK1PDd93/VVr8B8=" {
		t.Errorf("signature %s", got)
	}
}

func TestTwilioCallback(t *testing.T) {
	const hook = "https://bell.example.com/hooks/sms/twilio/shop"
	post := func(form url.Values, signature string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "http://internal:9100/hooks/sms/twilio/shop", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("X-Twilio-Signature", signature)
		return r
	}
	for _, c := range []struct {
		status, code string
		want         notifications.SMSReport
		ok           bool
	}{
		{"delivered", "", notifications.SMSReport{ProviderID: "SM1", Delivered: true}, true},
		{"undelivered", "30003", notifications.SMSReport{ProviderID: "SM1", Code: "30003"}, true},
		{"failed", "", notifications.SMSReport{ProviderID: "SM1", Code: "failed"}, true},
		{"sent", "", notifications.SMSReport{}, false},
	} {
		form := url.Values{"MessageSid": {"SM1"}, "MessageStatus": {c.status}, "AccountSid": {"AC1"}}
		if c.code != "" {
			form.Set("ErrorCode", c.code)
		}
		got, ok, err := TwilioCallback(post(form, TwilioSignature("tok", hook, form)), hook, "tok")
		if err != nil || ok != c.ok || got != c.want {
			t.Errorf("%s: %+v %v %v", c.status, got, ok, err)
		}
	}
	form := url.Values{"MessageSid": {"SM1"}, "MessageStatus": {"delivered"}}
	if _, _, err := TwilioCallback(post(form, TwilioSignature("other", hook, form)), hook, "tok"); err != ErrBadSignature {
		t.Errorf("wrong token: %v", err)
	}
	if _, _, err := TwilioCallback(post(form, TwilioSignature("tok", hook, form)), hook, ""); err != ErrBadSignature {
		t.Errorf("no token: %v", err)
	}
}

func TestAliyunPoll(t *testing.T) {
	var asked []url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		asked = append(asked, r.PostForm)
		status := map[string]string{"b1": "3", "b2": "2", "b3": "1"}[r.PostForm.Get("BizId")]
		w.Write([]byte(`{"Code":"OK","SmsSendDetailDTOs":{"SmsSendDetailDTO":[{"SendStatus":` + status + `,"ErrCode":"MOBILE_NOT_ON_SERVICE"}]}}`))
	}))
	defer srv.Close()
	a := &Aliyun{Config: AliyunConfig{AccessKeyID: "id", AccessKeySecret: "s", SignName: "Shop", Endpoint: srv.URL}, Client: srv.Client()}
	late := time.Date(2026, 12, 15, 17, 30, 0, 0, time.UTC) // 01:30 on the 16th in Beijing
	got, err := a.Poll(t.Context(), []notifications.SentSMS{{ProviderID: "b1", To: "+8613800138000", Time: late}, {ProviderID: "b2", To: "+8613800138001", Time: late}, {ProviderID: "b3", To: "+8613800138002", Time: late}})
	if err != nil || len(got) != 2 || got[0] != (notifications.SMSReport{ProviderID: "b1", Delivered: true}) || got[1] != (notifications.SMSReport{ProviderID: "b2", Code: "MOBILE_NOT_ON_SERVICE"}) {
		t.Fatalf("%+v %v", got, err)
	}
	q := asked[0]
	if q.Get("Action") != "QuerySendDetails" || q.Get("SendDate") != "20261216" || q.Get("PhoneNumber") != "13800138000" || q.Get("Signature") == "" {
		t.Errorf("query %v", q)
	}
}

func TestTencentPoll(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-TC-Action") != "PullSmsSendStatus" || !strings.HasPrefix(r.Header.Get("Authorization"), "TC3-HMAC-SHA256 ") {
			t.Errorf("headers %v", r.Header)
		}
		w.Write([]byte(`{"Response":{"PullSmsSendStatusSet":[{"SerialNo":"s1","ReportStatus":"SUCCESS"},{"SerialNo":"s2","ReportStatus":"FAIL","Description":"DELIVRD_FAIL"}]}}`))
	}))
	defer srv.Close()
	tc := &Tencent{Config: TencentConfig{SecretID: "id", SecretKey: "k", SDKAppID: "1400", Endpoint: srv.URL}, Client: srv.Client()}
	if got, err := tc.Poll(t.Context(), nil); got != nil || err != nil {
		t.Errorf("nothing sent: %v %v", got, err)
	}
	got, err := tc.Poll(t.Context(), []notifications.SentSMS{{ProviderID: "s1"}})
	if err != nil || len(got) != 2 || !got[0].Delivered || got[1].Delivered || got[1].Code != "DELIVRD_FAIL" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestTwilioPoll(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/2010-04-01/Accounts/AC1/Messages/SM1.json":
			w.Write([]byte(`{"status":"delivered","error_code":null}`))
		case "/2010-04-01/Accounts/AC1/Messages/SM2.json":
			w.Write([]byte(`{"status":"undelivered","error_code":30005}`))
		case "/2010-04-01/Accounts/AC1/Messages/SM3.json":
			w.Write([]byte(`{"status":"sent"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	tw := &Twilio{Config: TwilioConfig{AccountSID: "AC1", Password: "p", From: "+1", Endpoint: srv.URL}, Client: srv.Client()}
	got, err := tw.Poll(t.Context(), []notifications.SentSMS{{ProviderID: "SM1"}, {ProviderID: "SM2"}, {ProviderID: "SM3"}, {ProviderID: "SM4"}})
	if err != nil || len(got) != 2 || !got[0].Delivered || got[1].Code != "30005" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestTwilioCallbackConfig(t *testing.T) {
	c := TwilioConfig{AccountSID: "AC1", Password: "p", From: "+1", StatusCallback: "https://bell.example.com/hooks/sms/twilio/shop"}
	if c.Validate() != nil || c.CallbackToken() != "p" {
		t.Error("auth token as password")
	}
	c.Username = "SK1"
	if c.Validate() == nil {
		t.Error("API key without auth_token")
	}
	c.AuthToken = "tok"
	if c.Validate() != nil || c.CallbackToken() != "tok" {
		t.Error("auth_token")
	}
	c.StatusCallback = "ftp://x"
	if c.Validate() == nil {
		t.Error("bad callback URL")
	}
}

// A text that cannot be asked about does not keep the others from being
// asked about.
func TestPollGoesOnAfterAnError(t *testing.T) {
	aliyun := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.PostForm.Get("BizId") == "bad" {
			http.Error(w, `{"Code":"isv.BUSINESS_LIMIT_CONTROL"}`, http.StatusBadRequest)
			return
		}
		w.Write([]byte(`{"Code":"OK","SmsSendDetailDTOs":{"SmsSendDetailDTO":[{"SendStatus":3}]}}`))
	}))
	defer aliyun.Close()
	a := &Aliyun{Config: AliyunConfig{AccessKeyID: "id", AccessKeySecret: "s", SignName: "Shop", Endpoint: aliyun.URL}, Client: aliyun.Client()}
	got, err := a.Poll(t.Context(), []notifications.SentSMS{{ProviderID: "bad", To: "+8613800138000", Time: time.Now()}, {ProviderID: "good", To: "+8613800138001", Time: time.Now()}})
	if err == nil || !strings.Contains(err.Error(), "bad") || len(got) != 1 || got[0] != (notifications.SMSReport{ProviderID: "good", Delivered: true}) {
		t.Errorf("aliyun: %+v %v", got, err)
	}

	twilio := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/SM1.json") {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		w.Write([]byte(`{"status":"delivered"}`))
	}))
	defer twilio.Close()
	tw := &Twilio{Config: TwilioConfig{AccountSID: "AC1", Password: "p", From: "+1", Endpoint: twilio.URL}, Client: twilio.Client()}
	var sent []notifications.SentSMS
	for range 2 * maxPollErrors {
		sent = append(sent, notifications.SentSMS{ProviderID: "SM1"})
	}
	sent = append(sent, notifications.SentSMS{ProviderID: "SM2"})
	got, err = tw.Poll(t.Context(), sent)
	if err == nil || !strings.Contains(err.Error(), "more texts not asked about") || len(got) != 1 || got[0] != (notifications.SMSReport{ProviderID: "SM2", Delivered: true}) {
		t.Errorf("twilio: %+v %v", got, err)
	}
}

// Tencent Cloud is pulled again while a pull comes back full, and the
// reports of the pulls before an error are kept.
func TestTencentPullsUntilEmpty(t *testing.T) {
	pulls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pulls++
		if pulls == 3 {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		var b strings.Builder
		b.WriteString(`{"Response":{"PullSmsSendStatusSet":[`)
		for i := range tencentPullLimit {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString(`{"SerialNo":"s","ReportStatus":"SUCCESS"}`)
		}
		b.WriteString(`]}}`)
		w.Write([]byte(b.String()))
	}))
	defer srv.Close()
	tc := &Tencent{Config: TencentConfig{SecretID: "id", SecretKey: "k", SDKAppID: "1400", Endpoint: srv.URL}, Client: srv.Client()}
	got, err := tc.Poll(t.Context(), []notifications.SentSMS{{ProviderID: "s"}})
	if err == nil || pulls != 3 || len(got) != 2*tencentPullLimit {
		t.Errorf("pulls %d, %d reports, %v", pulls, len(got), err)
	}
}
