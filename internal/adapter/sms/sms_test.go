package sms

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
)

// The examples of Alibaba Cloud's documentation of signature version 1.0:
// the generic one for ECS and the one for SendSms.
func TestAliyunSignVectors(t *testing.T) {
	sig, _ := AliyunSign(http.MethodGet, map[string]string{
		"AccessKeyId": "testid", "Action": "DescribeRegions", "Format": "XML", "SignatureMethod": "HMAC-SHA1",
		"SignatureNonce": "3ee8c1b8-83d3-44af-a94f-4e0ad82fd6cf", "SignatureVersion": "1.0",
		"Timestamp": "2016-02-23T12:46:24Z", "Version": "2014-05-26",
	}, "testsecret")
	if sig != "OLeaidS1JvxuMvnyHOwuJ+uX5qY=" {
		t.Errorf("DescribeRegions signature %s", sig)
	}
	sig, canonical := AliyunSign(http.MethodGet, map[string]string{
		"AccessKeyId": "testId", "Action": "SendSms", "Format": "XML", "OutId": "123", "PhoneNumbers": "15300000001",
		"RegionId": "cn-hangzhou", "SignName": "阿里云短信测试专用", "SignatureMethod": "HMAC-SHA1",
		"SignatureNonce": "45e25e9b-0a6f-4070-8c85-2956eda1b466", "SignatureVersion": "1.0", "TemplateCode": "SMS_71390007",
		"TemplateParam": `{"customer":"test"}`, "Timestamp": "2017-07-12T02:42:19Z", "Version": "2017-05-25",
	}, "testSecret")
	if sig != "zJDF+Lrzhj/ThnlvIToysFRq6t4=" {
		t.Errorf("SendSms signature %s", sig)
	}
	if !strings.Contains(canonical, "SignName=%E9%98%BF") || !strings.Contains(canonical, "Timestamp=2017-07-12T02%3A42%3A19Z") {
		t.Errorf("canonical %s", canonical)
	}
	if got := aliyunEscape("a b*~"); got != "a%20b%2A~" {
		t.Errorf("escape %s", got)
	}
}

// The canonical request of the DescribeInstances example of Tencent Cloud's
// documentation of signature v3 hashes to the value it gives.
func TestTencentCanonicalVector(t *testing.T) {
	payload := []byte(`{"Limit": 1, "Filters": [{"Values": ["` + "\\u672a\\u547d\\u540d" + `"], "Name": "instance-name"}]}`)
	got := sha256Hex([]byte(tencentCanonical("cvm.tencentcloudapi.com", "DescribeInstances", "application/json; charset=utf-8", payload)))
	if got != "7019a55be8395899b900fb5564e4200d984910f34794a27cb3fb7d10ff6a1e84" {
		t.Errorf("canonical request hash %s", got)
	}
	auth := TencentAuthorization("AKID", "key", "cvm", "cvm.tencentcloudapi.com", "DescribeInstances", "application/json; charset=utf-8", payload, 1551113065)
	if !strings.HasPrefix(auth, "TC3-HMAC-SHA256 Credential=AKID/2019-02-25/cvm/tc3_request, SignedHeaders=content-type;host;x-tc-action, Signature=") {
		t.Errorf("authorization %s", auth)
	}
}

func TestConfig(t *testing.T) {
	ali := &AliyunConfig{AccessKeyID: "a", AccessKeySecret: "b", SignName: "s"}
	ten := &TencentConfig{SecretID: "a", SecretKey: "b", SDKAppID: "1400"}
	twi := &TwilioConfig{AccountSID: "AC1", Password: "t", From: "+1555"}
	for name, c := range map[string]Config{"aliyun": {Aliyun: ali}, "tencent": {Tencent: ten}, "twilio": {Twilio: twi}} {
		s, err := New(c, nil)
		if err != nil || s == nil {
			t.Errorf("%s: %v", name, err)
		}
		if c.Templated() != (name != "twilio") {
			t.Errorf("%s templated", name)
		}
	}
	for name, c := range map[string]Config{
		"none":     {},
		"two":      {Aliyun: ali, Twilio: twi},
		"aliyun":   {Aliyun: &AliyunConfig{}},
		"tencent":  {Tencent: &TencentConfig{}},
		"twilio":   {Twilio: &TwilioConfig{AccountSID: "AC", Password: "x"}},
		"twilio0":  {Twilio: &TwilioConfig{}},
		"endpoint": {Aliyun: &AliyunConfig{AccessKeyID: "a", AccessKeySecret: "b", SignName: "s", Endpoint: "ftp://x"}},
	} {
		if _, err := New(c, nil); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func fake(t *testing.T, status int, body string, check func(*http.Request, []byte)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if check != nil {
			check(r, b)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestAliyunSend(t *testing.T) {
	at := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	srv := fake(t, 200, `{"Code":"OK","BizId":"900^0"}`, func(r *http.Request, b []byte) {
		form, err := url.ParseQuery(string(b))
		if err != nil {
			t.Fatal(err)
		}
		if form.Get("PhoneNumbers") != "13800138000" || form.Get("TemplateCode") != "SMS_1" ||
			form.Get("TemplateParam") != `{"code":"042917"}` || form.Get("Timestamp") != "2026-12-15T09:00:00Z" {
			t.Errorf("form %v", form)
		}
		sig := form.Get("Signature")
		form.Del("Signature")
		params := map[string]string{}
		for k := range form {
			params[k] = form.Get(k)
		}
		if want, _ := AliyunSign(http.MethodPost, params, "secret"); want != sig {
			t.Errorf("signature %s, want %s", sig, want)
		}
	})
	a := &Aliyun{Config: AliyunConfig{AccessKeyID: "id", AccessKeySecret: "secret", SignName: "Shop", Endpoint: srv.URL},
		Client: srv.Client(), Now: func() time.Time { return at }, Nonce: func() string { return "n" }}
	id, err := a.Send(context.Background(), notifications.SMSMessage{To: "+8613800138000", Template: "SMS_1", Params: []notifications.Param{{Name: "code", Value: "042917"}}})
	if err != nil || id != "900^0" {
		t.Fatalf("%q %v", id, err)
	}
	if _, err := a.Send(context.Background(), notifications.SMSMessage{To: "+1"}); !errors.Is(err, ErrRefused) {
		t.Errorf("no template: %v", err)
	}
	if aliyunNumber("+85291234567") != "85291234567" {
		t.Error("international number")
	}
	for body, isRefused := range map[string]bool{
		`{"Code":"isv.MOBILE_NUMBER_ILLEGAL","Message":"bad"}`: true,
		`{"Code":"isp.SYSTEM_ERROR"}`:                          false,
		`{"Code":"Throttling.User"}`:                           false,
		`not json`:                                             false,
	} {
		srv := fake(t, 200, body, nil)
		a := &Aliyun{Config: AliyunConfig{AccessKeyID: "id", AccessKeySecret: "s", SignName: "S", Endpoint: srv.URL}, Client: srv.Client()}
		_, err := a.Send(context.Background(), notifications.SMSMessage{To: "+8613800138000", Template: "SMS_1"})
		if err == nil || errors.Is(err, ErrRefused) != isRefused {
			t.Errorf("%s: %v", body, err)
		}
	}
	srv = fake(t, 403, `forbidden`, nil)
	a = &Aliyun{Config: AliyunConfig{AccessKeyID: "id", AccessKeySecret: "s", SignName: "S", Endpoint: srv.URL}, Client: srv.Client()}
	if _, err := a.Send(context.Background(), notifications.SMSMessage{To: "+1", Template: "T"}); !errors.Is(err, ErrRefused) {
		t.Errorf("403: %v", err)
	}
}

func TestTencentSend(t *testing.T) {
	at := time.Unix(1765789200, 0)
	srv := fake(t, 200, `{"Response":{"SendStatusSet":[{"SerialNo":"2028:1","Code":"Ok"}],"RequestId":"r"}}`, func(r *http.Request, b []byte) {
		var body struct {
			PhoneNumberSet   []string
			SmsSdkAppId      string //nolint:revive // The API's name.
			TemplateId       string //nolint:revive // The API's name.
			TemplateParamSet []string
		}
		if err := json.Unmarshal(b, &body); err != nil {
			t.Fatal(err)
		}
		if body.PhoneNumberSet[0] != "+8613800138000" || body.TemplateId != "449739" || strings.Join(body.TemplateParamSet, ",") != "042917,10" {
			t.Errorf("body %s", b)
		}
		u, _ := url.Parse("http://" + r.Host)
		want := TencentAuthorization("AKID", "key", "sms", u.Host, "SendSms", "application/json; charset=utf-8", b, at.Unix())
		if r.Header.Get("Authorization") != want || r.Header.Get("X-TC-Action") != "SendSms" || r.Header.Get("X-TC-Region") != "ap-guangzhou" {
			t.Errorf("headers %v", r.Header)
		}
	})
	tc := &Tencent{Config: TencentConfig{SecretID: "AKID", SecretKey: "key", SDKAppID: "1400", Endpoint: srv.URL}, Client: srv.Client(), Now: func() time.Time { return at }}
	id, err := tc.Send(context.Background(), notifications.SMSMessage{To: "+8613800138000", Template: "449739", Params: []notifications.Param{{Name: "code", Value: "042917"}, {Name: "minutes", Value: "10"}}})
	if err != nil || id != "2028:1" {
		t.Fatalf("%q %v", id, err)
	}
	if _, err := tc.Send(context.Background(), notifications.SMSMessage{To: "+1"}); !errors.Is(err, ErrRefused) {
		t.Errorf("no template: %v", err)
	}
	for body, isRefused := range map[string]bool{
		`{"Response":{"Error":{"Code":"AuthFailure.SignatureFailure","Message":"bad"}}}`:         true,
		`{"Response":{"Error":{"Code":"InternalError.Timeout"}}}`:                                false,
		`{"Response":{"SendStatusSet":[{"Code":"InvalidParameterValue.IncorrectPhoneNumber"}]}}`: true,
		`{"Response":{"SendStatusSet":[{"Code":"InternalError.SendAndRecvFail"}]}}`:              false,
		`{"Response":{"SendStatusSet":[]}}`:                                                      false,
		`nope`:                                                                                   false,
	} {
		srv := fake(t, 200, body, nil)
		tc := &Tencent{Config: TencentConfig{SecretID: "a", SecretKey: "b", SDKAppID: "1", Endpoint: srv.URL}, Client: srv.Client()}
		_, err := tc.Send(context.Background(), notifications.SMSMessage{To: "+8613800138000", Template: "1"})
		if err == nil || errors.Is(err, ErrRefused) != isRefused {
			t.Errorf("%s: %v", body, err)
		}
	}
}

func TestTwilioSend(t *testing.T) {
	srv := fake(t, 201, `{"sid":"SM1","status":"queued"}`, func(r *http.Request, b []byte) {
		user, pass, _ := r.BasicAuth()
		form, _ := url.ParseQuery(string(b))
		if r.URL.Path != "/2010-04-01/Accounts/AC1/Messages.json" || user != "AC1" || pass != "token" ||
			form.Get("To") != "+15551234567" || form.Get("From") != "+15550000000" || form.Get("Body") != "Your code is 1" {
			t.Errorf("%s %s %s %v", r.URL.Path, user, pass, form)
		}
	})
	tw := &Twilio{Config: TwilioConfig{AccountSID: "AC1", Password: "token", From: "+15550000000", Endpoint: srv.URL}, Client: srv.Client()}
	id, err := tw.Send(context.Background(), notifications.SMSMessage{To: "+15551234567", Text: "Your code is 1"})
	if err != nil || id != "SM1" {
		t.Fatalf("%q %v", id, err)
	}
	if _, err := tw.Send(context.Background(), notifications.SMSMessage{To: "+1"}); !errors.Is(err, ErrRefused) {
		t.Errorf("no text: %v", err)
	}
	srv = fake(t, 201, `{"sid":"SM2"}`, func(r *http.Request, b []byte) {
		form, _ := url.ParseQuery(string(b))
		if form.Get("MessagingServiceSid") != "MG1" {
			t.Errorf("form %v", form)
		}
	})
	tw = &Twilio{Config: TwilioConfig{AccountSID: "AC1", Username: "SK1", Password: "s", MessagingServiceSID: "MG1", Endpoint: srv.URL}, Client: srv.Client()}
	if _, err := tw.Send(context.Background(), notifications.SMSMessage{To: "+1", Text: "x"}); err != nil {
		t.Fatal(err)
	}
	for status, isRefused := range map[int]bool{400: true, 429: false, 503: false, 200: false} {
		srv := fake(t, status, `{"code":21211,"message":"Invalid 'To' Phone Number"}`, nil)
		tw := &Twilio{Config: TwilioConfig{AccountSID: "AC1", Password: "t", From: "+1", Endpoint: srv.URL}, Client: srv.Client()}
		_, err := tw.Send(context.Background(), notifications.SMSMessage{To: "+1", Text: "x"})
		if err == nil || errors.Is(err, ErrRefused) != isRefused {
			t.Errorf("%d: %v", status, err)
		}
	}
	tw = &Twilio{Config: TwilioConfig{AccountSID: "AC1", Password: "t", From: "+1", Endpoint: "http://127.0.0.1:1"}, Client: http.DefaultClient}
	if _, err := tw.Send(context.Background(), notifications.SMSMessage{To: "+1", Text: "x"}); err == nil || errors.Is(err, ErrRefused) {
		t.Errorf("unreachable: %v", err)
	}
}

func TestStatusErrorTruncates(t *testing.T) {
	err := statusError("x", 500, []byte(strings.Repeat("a", 500)))
	if len(err.Error()) > 260 {
		t.Error(len(err.Error()))
	}
	h := sha256.Sum256(nil)
	if sha256Hex(nil) != hex.EncodeToString(h[:]) {
		t.Error("sha256Hex")
	}
}
