package sms

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/luminyra/bell/internal/application/notifications"
)

// TwilioConfig configures Twilio's Programmable Messaging.
type TwilioConfig struct {
	// AccountSID is the account, AC...
	AccountSID string `toml:"account_sid"`
	// Username and Password authenticate: an API key's SID and secret, or
	// empty Username with the account's auth token as Password.
	Username string `toml:"username"`
	Password string `toml:"password" secret:"true"`
	// From is the sending number in E.164 form, or empty with
	// MessagingServiceSID.
	From                string `toml:"from"`
	MessagingServiceSID string `toml:"messaging_service_sid"`
	// Endpoint is the API's base URL. Empty is https://api.twilio.com.
	Endpoint string `toml:"endpoint"`
	// StatusCallback, when set, is the public URL of bell's
	// /hooks/sms/twilio/<app> that Twilio posts delivery reports to; bell
	// then polls none. Empty polls each text's status instead.
	StatusCallback string `toml:"status_callback"`
	// AuthToken checks the callbacks' signatures. Empty is Password, which
	// is the auth token when Username is empty.
	AuthToken string `toml:"auth_token" secret:"true"`
}

// CallbackToken is the token Twilio signs callbacks with.
func (c TwilioConfig) CallbackToken() string {
	if c.AuthToken != "" {
		return c.AuthToken
	}
	if c.Username == "" {
		return c.Password
	}
	return ""
}

// Validate reports a missing setting.
func (c TwilioConfig) Validate() error {
	if c.AccountSID == "" || c.Password == "" {
		return errors.New("twilio needs account_sid and password")
	}
	if (c.From == "") == (c.MessagingServiceSID == "") {
		return errors.New("twilio needs one of from and messaging_service_sid")
	}
	if c.StatusCallback != "" {
		if u, err := url.Parse(c.StatusCallback); err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
			return errors.New("status_callback must be an http or https URL")
		}
		if c.CallbackToken() == "" {
			return errors.New("status_callback needs auth_token when username is an API key")
		}
	}
	return validEndpoint(c.Endpoint)
}

// Twilio sends texts through Twilio's Messages resource, as free text.
type Twilio struct {
	Config TwilioConfig
	Client *http.Client
}

// Send sends m.Text. The ID returned is the message's SID.
func (t *Twilio) Send(ctx context.Context, m notifications.SMSMessage) (string, error) {
	if m.Text == "" {
		return "", refused("twilio", "NoText", "the message has no text")
	}
	form := url.Values{"To": {m.To}, "Body": {m.Text}}
	if t.Config.StatusCallback != "" {
		form.Set("StatusCallback", t.Config.StatusCallback)
	}
	if t.Config.From != "" {
		form.Set("From", t.Config.From)
	} else {
		form.Set("MessagingServiceSid", t.Config.MessagingServiceSID)
	}
	endpoint := strings.TrimSuffix(cmp.Or(t.Config.Endpoint, "https://api.twilio.com"), "/") +
		"/2010-04-01/Accounts/" + url.PathEscape(t.Config.AccountSID) + "/Messages.json"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(cmp.Or(t.Config.Username, t.Config.AccountSID), t.Config.Password)
	status, raw, err := do(t.Client, req)
	if err != nil {
		return "", err
	}
	var resp struct {
		SID     string `json:"sid"`
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(raw, &resp)
	switch {
	case status/100 == 2 && resp.SID != "":
		return resp.SID, nil
	case retryable(status) || status/100 == 2:
		return "", statusError("twilio", status, raw)
	}
	return "", refused("twilio", strconv.Itoa(resp.Code), resp.Message)
}
