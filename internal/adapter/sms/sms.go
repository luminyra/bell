// Package sms sends text messages through Alibaba Cloud SMS, Tencent Cloud
// SMS or Twilio. Each provider's API is called over HTTPS with the standard
// library, signed as its documentation describes.
package sms

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Message is one text to one phone number.
type Message struct {
	// To is a phone number in E.164 form, such as +8613800138000.
	To string
	// Text is the whole message, which Twilio sends as it is.
	Text string
	// Template names the provider's approved template, which Alibaba Cloud
	// and Tencent Cloud send in place of free text.
	Template string
	// Params are the values of the template, in its order: Alibaba Cloud
	// takes them by name, Tencent Cloud by position.
	Params []Param
}

// Param is a named value of a template.
type Param struct {
	Name  string
	Value string
}

// Sender sends a text and returns the ID the provider gave it.
type Sender interface {
	Send(ctx context.Context, m Message) (string, error)
}

// ErrRefused marks a message the provider will never take, such as one to
// an invalid number or with a template it has not approved. Other errors
// may pass on a later attempt.
var ErrRefused = errors.New("sms: refused")

// refused returns an error matching ErrRefused.
func refused(provider, code, message string) error {
	return fmt.Errorf("%w by %s: %s: %s", ErrRefused, provider, code, message)
}

// Config chooses and configures an app's provider: exactly one of its
// fields.
type Config struct {
	Aliyun  *AliyunConfig  `yaml:"aliyun"`
	Tencent *TencentConfig `yaml:"tencent"`
	Twilio  *TwilioConfig  `yaml:"twilio"`
}

// Validate reports an invalid configuration.
func (c Config) Validate() error {
	n := 0
	var err error
	if c.Aliyun != nil {
		n++
		err = c.Aliyun.Validate()
	}
	if c.Tencent != nil {
		n++
		err = errors.Join(err, c.Tencent.Validate())
	}
	if c.Twilio != nil {
		n++
		err = errors.Join(err, c.Twilio.Validate())
	}
	if n != 1 {
		return errors.New("must set exactly one of aliyun, tencent and twilio")
	}
	return err
}

// Templated reports whether the provider sends approved templates rather
// than free text.
func (c Config) Templated() bool { return c.Twilio == nil }

// New returns the provider that c configures. client sends its requests;
// nil means a client with a 10-second timeout.
func New(c Config, client *http.Client) (Sender, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	switch {
	case c.Aliyun != nil:
		return &Aliyun{Config: *c.Aliyun, Client: client}, nil
	case c.Tencent != nil:
		return &Tencent{Config: *c.Tencent, Client: client}, nil
	}
	return &Twilio{Config: *c.Twilio, Client: client}, nil
}

// do sends req and returns the status and at most 1 MiB of the body. A
// failure to reach the provider is an error that a later attempt may not
// have.
func do(client *http.Client, req *http.Request) (int, []byte, error) {
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("sms: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, nil, fmt.Errorf("sms: read response: %w", err)
	}
	return resp.StatusCode, body, nil
}

// statusError is a response that a later attempt may get past: a 5xx or 429.
func statusError(provider string, status int, body []byte) error {
	snippet := strings.TrimSpace(string(body))
	if len(snippet) > 200 {
		snippet = snippet[:200]
	}
	return fmt.Errorf("sms: %s answered %d: %s", provider, status, snippet)
}

// retryable reports whether an HTTP status is worth another attempt.
func retryable(status int) bool {
	return status == http.StatusTooManyRequests || status >= 500
}
