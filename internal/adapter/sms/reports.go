package sms

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // Twilio signs its callbacks with HMAC-SHA1.
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Report is what a provider says became of a text: it reached the phone,
// or it never will.
type Report struct {
	// ProviderID is the ID Send returned.
	ProviderID string
	Delivered  bool
	// Code is the provider's reason for a failure.
	Code string
}

// Sent is a text that waits for its report.
type Sent struct {
	ProviderID string
	// To is the number it went to, in E.164 form.
	To string
	// Time is when the provider took it.
	Time time.Time
}

// Poller asks the provider what became of texts. It returns reports only
// for texts that reached their end; the others are asked about again later.
// A text it cannot ask about does not keep it from asking about the
// others: it returns the reports it got with the errors, joined.
type Poller interface {
	Poll(ctx context.Context, sent []Sent) ([]Report, error)
}

// Poll asks QuerySendDetails about each text, with its number, the day it
// was sent in China Standard Time and its BizId. SendStatus 3 is delivered
// and 2 failed; 1, waiting, reports nothing yet.
func (a *Aliyun) Poll(ctx context.Context, sent []Sent) ([]Report, error) {
	china := time.FixedZone("CST", 8*3600)
	var out []Report
	var errs pollErrors
	for _, s := range sent {
		if ctx.Err() != nil {
			return out, errs.join(ctx.Err())
		}
		status, raw, err := a.call(ctx, map[string]string{
			"Action":      "QuerySendDetails",
			"PhoneNumber": aliyunNumber(s.To),
			"SendDate":    s.Time.In(china).Format("20060102"),
			"BizId":       s.ProviderID,
			"PageSize":    "10",
			"CurrentPage": "1",
		})
		if err != nil {
			errs.add(s.ProviderID, err)
			continue
		}
		var resp struct {
			Code    string `json:"Code"`
			Message string `json:"Message"`
			Details struct {
				Detail []struct {
					SendStatus int    `json:"SendStatus"`
					ErrCode    string `json:"ErrCode"`
				} `json:"SmsSendDetailDTO"`
			} `json:"SmsSendDetailDTOs"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil || resp.Code != "OK" {
			errs.add(s.ProviderID, statusError("aliyun", status, raw))
			continue
		}
		for _, d := range resp.Details.Detail {
			switch d.SendStatus {
			case 3:
				out = append(out, Report{ProviderID: s.ProviderID, Delivered: true})
			case 2:
				out = append(out, Report{ProviderID: s.ProviderID, Code: d.ErrCode})
			}
		}
	}
	return out, errs.join(nil)
}

// tencentPulls is how many times a Tencent Poll pulls, while each pull
// comes back full.
const tencentPulls = 10

// Poll pulls the delivery reports that Tencent Cloud holds for the SMS
// application with PullSmsSendStatus, which needs pulling turned on for
// the application in the console: 100 at a time, again while a pull comes
// back full, up to 1000. Each report is handed out once, so only one
// service should pull an application's reports, and the reports of the
// pulls before an error are returned with it.
func (t *Tencent) Poll(ctx context.Context, sent []Sent) ([]Report, error) {
	if len(sent) == 0 {
		return nil, nil
	}
	var out []Report
	for range tencentPulls {
		reports, err := t.pull(ctx)
		out = append(out, reports...)
		if err != nil || len(reports) < tencentPullLimit {
			return out, err
		}
	}
	return out, nil
}

// tencentPullLimit is the most reports one PullSmsSendStatus returns.
const tencentPullLimit = 100

// pull pulls up to 100 reports once.
func (t *Tencent) pull(ctx context.Context) ([]Report, error) {
	payload, err := json.Marshal(map[string]any{"Limit": tencentPullLimit, "SmsSdkAppId": t.Config.SDKAppID})
	if err != nil {
		return nil, err
	}
	status, raw, err := t.call(ctx, "PullSmsSendStatus", payload)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Response struct {
			Error *struct {
				Code    string `json:"Code"`
				Message string `json:"Message"`
			} `json:"Error"`
			Set []struct {
				SerialNo     string `json:"SerialNo"`
				ReportStatus string `json:"ReportStatus"`
				Description  string `json:"Description"`
			} `json:"PullSmsSendStatusSet"`
		} `json:"Response"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil || resp.Response.Error != nil {
		return nil, statusError("tencent", status, raw)
	}
	out := make([]Report, 0, len(resp.Response.Set))
	for _, r := range resp.Response.Set {
		out = append(out, Report{ProviderID: r.SerialNo, Delivered: r.ReportStatus == "SUCCESS", Code: r.Description})
	}
	return out, nil
}

// Poll fetches each message from Twilio's Messages resource: delivered,
// or undelivered and failed for good. Other statuses report nothing yet.
func (t *Twilio) Poll(ctx context.Context, sent []Sent) ([]Report, error) {
	var out []Report
	var errs pollErrors
	for _, s := range sent {
		if ctx.Err() != nil {
			return out, errs.join(ctx.Err())
		}
		endpoint := strings.TrimSuffix(cmp.Or(t.Config.Endpoint, "https://api.twilio.com"), "/") +
			"/2010-04-01/Accounts/" + url.PathEscape(t.Config.AccountSID) + "/Messages/" + url.PathEscape(s.ProviderID) + ".json"
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			errs.add(s.ProviderID, err)
			continue
		}
		req.SetBasicAuth(cmp.Or(t.Config.Username, t.Config.AccountSID), t.Config.Password)
		status, raw, err := do(t.Client, req)
		if err != nil {
			errs.add(s.ProviderID, err)
			continue
		}
		if status == http.StatusNotFound {
			continue
		}
		var resp struct {
			Status    string `json:"status"`
			ErrorCode *int   `json:"error_code"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil || status/100 != 2 {
			errs.add(s.ProviderID, statusError("twilio", status, raw))
			continue
		}
		if r, ok := twilioReport(s.ProviderID, resp.Status, resp.ErrorCode); ok {
			out = append(out, r)
		}
	}
	return out, errs.join(nil)
}

// maxPollErrors is how many errors of texts a Poll returns; it counts the
// rest.
const maxPollErrors = 5

// pollErrors gathers the errors of the texts a Poll could not ask about.
type pollErrors struct {
	errs []error
	n    int
}

func (e *pollErrors) add(id string, err error) {
	e.n++
	if len(e.errs) < maxPollErrors {
		e.errs = append(e.errs, fmt.Errorf("%s: %w", id, err))
	}
}

// join returns the errors gathered and last, joined.
func (e *pollErrors) join(last error) error {
	errs := e.errs
	if e.n > len(e.errs) {
		errs = append(errs, fmt.Errorf("%d more texts not asked about", e.n-len(e.errs)))
	}
	return errors.Join(append(errs, last)...)
}

func twilioReport(sid, status string, code *int) (Report, bool) {
	switch status {
	case "delivered", "read":
		return Report{ProviderID: sid, Delivered: true}, true
	case "undelivered", "failed":
		r := Report{ProviderID: sid, Code: status}
		if code != nil {
			r.Code = strconv.Itoa(*code)
		}
		return r, true
	}
	return Report{}, false
}

// ErrBadSignature is a callback that the provider did not sign.
var ErrBadSignature = errors.New("sms: bad signature")

// TwilioCallback reads a status callback that Twilio posted to callbackURL,
// the exact URL it was given, after checking its X-Twilio-Signature with
// the account's auth token. ok is false for a status that is not an end.
func TwilioCallback(r *http.Request, callbackURL, authToken string) (report Report, ok bool, err error) {
	if err := r.ParseForm(); err != nil {
		return Report{}, false, err
	}
	want := TwilioSignature(authToken, callbackURL, r.PostForm)
	got := r.Header.Get("X-Twilio-Signature")
	if authToken == "" || !hmac.Equal([]byte(got), []byte(want)) {
		return Report{}, false, ErrBadSignature
	}
	var code *int
	if c, err := strconv.Atoi(r.PostForm.Get("ErrorCode")); err == nil {
		code = &c
	}
	report, ok = twilioReport(r.PostForm.Get("MessageSid"), r.PostForm.Get("MessageStatus"), code)
	return report, ok, nil
}

// TwilioSignature is the X-Twilio-Signature of a POST of params to url:
// the Base64 HMAC-SHA1, keyed with the auth token, of the URL followed by
// each parameter's name and value, sorted by name.
func TwilioSignature(authToken, url string, params url.Values) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var b strings.Builder
	b.WriteString(url)
	for _, k := range keys {
		values := slices.Clone(params[k])
		slices.Sort(values)
		for _, v := range values {
			b.WriteString(k)
			b.WriteString(v)
		}
	}
	mac := hmac.New(sha1.New, []byte(authToken))
	mac.Write([]byte(b.String()))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}
