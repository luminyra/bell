// Package chat sends messages through the platforms people work and chat on:
// WeCom, DingTalk and Feishu (or Lark, its international edition), each to a
// person as a message of the company's own app or to a group through a group
// robot's webhook, and template messages of a WeChat Official Account. Each
// platform's API is called with the standard library, as its documentation
// describes.
package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Message is one message to one person or one group.
type Message struct {
	// ID identifies the message. The platforms that take one drop a second
	// message with the same ID, as when an answer was lost: Feishu, to a
	// person, for an hour, WeChat for ten minutes, DingTalk's group robots.
	ID string
	// To is the person: a WeCom or DingTalk user ID, a Feishu open_id or a
	// WeChat openid. Empty for a group.
	To string
	// Group names one of the configured group robots. Empty for a person.
	Group string
	// Text is the message, in plain text. WeChat sends none.
	Text string
	// Template, URL and Params are a WeChat template message's: the template's
	// ID, the page it opens, and the values of its keywords.
	Template string
	URL      string
	Params   []Param
}

// Param is the value of a keyword of a WeChat template.
type Param struct {
	Name  string
	Value string
}

// Sender sends a message and returns the ID the platform gave it, empty when
// it gives none.
type Sender interface {
	Send(ctx context.Context, m Message) (string, error)
}

// ErrRefused marks a message the platform will never take, such as one to
// someone outside the app's scope. Other errors may pass on a later attempt.
var ErrRefused = errors.New("chat: refused")

// Pacer says whether one more message may be sent to key now.
type Pacer interface {
	Allow(ctx context.Context, key string) bool
}

// Options are what the senders share.
type Options struct {
	// Client sends the requests. Nil means a client with a 10-second timeout.
	// Redirects are not followed: a request carries credentials.
	Client *http.Client
	// Pacer returns the pacer of a limit that a platform documents, such as 20
	// messages a minute per WeCom group robot. Nil sends without pacing.
	Pacer func(name string, limit int, window time.Duration) (Pacer, error)
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
}

func (o Options) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

func (o Options) client() *http.Client {
	c := http.Client{Timeout: 10 * time.Second}
	if o.Client != nil {
		c = *o.Client
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &c
}

// limit is a rate that a platform documents.
type limit struct {
	n      int
	window time.Duration
}

// pace is the limits of one kind of recipient.
type pace struct {
	what   string
	pacers []Pacer
}

// pace returns the limits of what, such as "wecom.robot", smallest window
// first.
func (o Options) pace(what string, limits ...limit) (pace, error) {
	p := pace{what: what}
	if o.Pacer == nil {
		return p, nil
	}
	for _, l := range limits {
		pacer, err := o.Pacer(what+"."+l.window.String(), l.n, l.window)
		if err != nil {
			return p, err
		}
		p.pacers = append(p.pacers, pacer)
	}
	return p, nil
}

// wait returns an error, to be tried again later, when one more message to
// key would pass a limit.
func (p pace) wait(ctx context.Context, key string) error {
	for _, l := range p.pacers {
		if !l.Allow(ctx, key) {
			return fmt.Errorf("chat: %s: the platform's rate limit is reached; sent later", p.what)
		}
	}
	return nil
}

// Robot is a group robot, called a custom robot by DingTalk and Feishu and
// message push by WeCom.
type Robot struct {
	// URL is the robot's webhook URL, which holds its key.
	URL string `toml:"url" secret:"true"`
	// Secret signs each message, when the robot's security settings ask for a
	// signature. WeCom's robots have none.
	Secret string `toml:"secret" secret:"true"`
}

var groupName = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,63}$`)

// validRobots reports the first invalid robot, without its URL or secret.
func validRobots(robots map[string]Robot, signed bool) error {
	for name, r := range robots {
		switch {
		case !groupName.MatchString(name):
			return fmt.Errorf("groups: %q must be 1 to 64 lower-case letters, digits, '_', '.' and '-'", name)
		case r.URL == "":
			return fmt.Errorf("groups.%s needs the robot's webhook url", name)
		case r.Secret != "" && !signed:
			return fmt.Errorf("groups.%s: this platform's robots take no secret", name)
		}
		if err := validURL(r.URL); err != nil {
			return fmt.Errorf("groups.%s: url %w", name, err)
		}
	}
	return nil
}

// validURL accepts an https URL, or an http one of this machine. Its error
// does not show the URL.
func validURL(s string) error {
	u, err := url.Parse(s)
	if err == nil && u.Host != "" {
		if u.Scheme == "https" {
			return nil
		}
		ip, ipErr := netip.ParseAddr(u.Hostname())
		if u.Scheme == "http" && (u.Hostname() == "localhost" || ipErr == nil && ip.IsLoopback()) {
			return nil
		}
	}
	return errors.New("must be an https URL")
}

func validEndpoint(name, s string) error {
	if s == "" {
		return nil
	}
	if err := validURL(s); err != nil {
		return fmt.Errorf("%s %w", name, err)
	}
	return nil
}

// someButNotAll reports settings that belong together and are not all set.
func someButNotAll(values ...string) bool {
	set := 0
	for _, v := range values {
		if v != "" {
			set++
		}
	}
	return set > 0 && set < len(values)
}

// refused returns an error matching ErrRefused.
func refused(platform, code, message string) error {
	return fmt.Errorf("%w by %s: %s: %s", ErrRefused, platform, code, clean(message))
}

// later returns an error that a later attempt may get past.
func later(platform, code, message string) error {
	return fmt.Errorf("chat: %s: %s: %s", platform, code, clean(message))
}

// clean makes a platform's text fit for an error that is stored: valid
// UTF-8 without NUL, and short.
func clean(s string) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(strings.TrimSpace(s), ""), "\x00", "")
	if len(s) > 300 {
		s = strings.ToValidUTF8(s[:300], "")
	}
	return s
}

// noGroup refuses a message to a group that is no longer configured.
func noGroup(platform, name string) error {
	return refused(platform, "NoGroup", "no group robot is named "+name)
}

// noPeople refuses a message to a person by a platform that only has group
// robots configured.
func noPeople(platform string) error {
	return refused(platform, "NoApp", "no app is configured to send to people")
}

// tooLong refuses a text over a platform's limit rather than cut it, so that
// a fallback channel can carry all of it.
func tooLong(platform string, size, most int) error {
	return refused(platform, "TooLong", "the message has "+strconv.Itoa(size)+" bytes, more than the "+strconv.Itoa(most)+" allowed")
}

// answer is a platform's response.
type answer struct {
	status int
	body   []byte
}

// decode reads the JSON body into v. A response that is not JSON, or a 429
// or 5xx, is an error: refused for another 4xx.
func (a answer) decode(platform string, v any) error {
	busy := a.status == http.StatusTooManyRequests || a.status >= 500
	if err := json.Unmarshal(a.body, v); err != nil || busy {
		code := strconv.Itoa(a.status)
		if !busy && a.status >= 400 {
			return refused(platform, code, string(a.body))
		}
		return later(platform, code, string(a.body))
	}
	return nil
}

// postJSON posts body, a JSON document, to target.
func postJSON(ctx context.Context, client *http.Client, platform, target string, header http.Header, body []byte) (answer, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return answer{}, refused(platform, "BadURL", "the URL is invalid")
	}
	maps.Copy(req.Header, header)
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	return do(client, platform, req)
}

// do sends req and returns the status and at most 1 MiB of the body. Its
// error, one that a later attempt may not have, leaves out the URL, which
// holds a token or a key.
func do(client *http.Client, platform string, req *http.Request) (answer, error) {
	resp, err := client.Do(req)
	if err != nil {
		if e, ok := errors.AsType[*url.Error](err); ok {
			err = e.Err
		}
		return answer{}, fmt.Errorf("chat: %s: %w", platform, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return answer{}, fmt.Errorf("chat: %s: read response: %w", platform, err)
	}
	return answer{status: resp.StatusCode, body: body}, nil
}
