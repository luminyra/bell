// Package providers knows what the settings of each channel mean: which there
// are and which of them are secrets, whether they are valid, and how to send
// with them. The settings come from the database, where operators change them
// in the console, so that every connection made with them goes through a guard
// that refuses the addresses of internal networks.
package providers

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/luminyra/beam/platforms"
	"github.com/luminyra/bell/event"
	"github.com/luminyra/bell/internal/adapter/channels"
	"github.com/luminyra/bell/internal/adapter/chat"
	"github.com/luminyra/bell/internal/adapter/sms"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/settings"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/conf/stored"
	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/hail"
	"github.com/luminyra/trans/client"
	"github.com/luminyra/veto"
)

// Email is an app's mail server.
type Email struct {
	// Addr is host:port.
	Addr string `toml:"addr"`
	// Security is starttls, tls or none. Empty is starttls.
	Security smtp.Security `toml:"security"`
	// Username, when set, logs in; Password is its password.
	Username string `toml:"username"`
	Password string `toml:"password" secret:"true"`
	// From is the sender, such as "Shop <no-reply@shop.example>".
	From string `toml:"from"`
	// Timeout bounds each delivery. Zero is 30 seconds.
	Timeout time.Duration `toml:"timeout"`
	// LocalName is the host name sent in EHLO. Empty is the machine's.
	LocalName string `toml:"local_name"`
}

// smtp returns the mailer's configuration, with the defaults filled in.
func (e Email) smtp() smtp.Config {
	return smtp.Config{
		Addr: e.Addr, Security: cmp.Or(e.Security, smtp.StartTLS), Username: e.Username, Password: e.Password, From: e.From,
		Timeout: cmp.Or(e.Timeout, 30*time.Second), LocalName: e.LocalName,
	}
}

func (e Email) validate() error {
	var p veto.Collector
	if e.Addr == "" {
		p.Addf("addr", "must be the mail server's host:port")
	}
	if e.From == "" {
		p.Addf("from", "must be the sender, such as Shop <no-reply@shop.example>")
	}
	if p.Err() == nil {
		p.Check("", e.smtp().Validate())
	}
	return p.Err()
}

// SMS is an app's SMS provider: exactly one of those of sms.Config.
type SMS struct {
	sms.Config
	// Countries, when not empty, are the calling codes texts may go to, such
	// as +86.
	Countries []string `toml:"countries"`
}

func (s SMS) validate() error {
	var p veto.Collector
	for _, code := range s.Countries {
		if len(code) < 2 || code[0] != '+' || strings.Trim(code[1:], "0123456789") != "" {
			p.Addf("countries", "must be calling codes such as +86")
			break
		}
	}
	p.Check("", s.Validate())
	return p.Err()
}

// Push is an app's push services, each optional.
type Push struct {
	platforms.Config
	// TTL is how long push services keep a notification for an offline
	// device. Zero is a day.
	TTL time.Duration `toml:"ttl"`
}

func (c Push) validate() error {
	if !c.Configured() {
		return errors.New("needs one of apns, apns_sandbox, fcm and wns")
	}
	return c.Validate()
}

// Webhook is an app's endpoint, for the webhook channel and the events it
// takes.
type Webhook struct {
	// URL is where bell posts. It is a secret because its path or query may
	// hold one.
	URL string `toml:"url" secret:"true"`
	// Secret signs each request, as Standard Webhooks describes: a whsec_
	// secret. PreviousSecret signs too, while the endpoint moves from it.
	Secret         string `toml:"secret" secret:"true"`
	PreviousSecret string `toml:"previous_secret" secret:"true"`
	// Events are the event types the endpoint takes besides the notifications
	// of the webhook channel, such as delivery.finished or inbox.*.
	Events []string `toml:"events"`
}

func (w Webhook) validate() error {
	var p veto.Collector
	if u, err := url.Parse(w.URL); err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
		p.Addf("url", "must be an http or https URL")
	}
	if _, err := hail.ParseSecret(w.Secret); err != nil {
		p.Addf("secret", "must be a webhook secret (whsec_..., at least 16 bytes)")
	}
	if w.PreviousSecret != "" {
		if _, err := hail.ParseSecret(w.PreviousSecret); err != nil {
			p.Addf("previous_secret", "must be a webhook secret (whsec_..., at least 16 bytes)")
		}
	}
	for _, e := range w.Events {
		prefix, wild := strings.CutSuffix(e, "*")
		if !slices.ContainsFunc([]event.Type{event.InboxCreated, event.InboxUpdated, event.InboxRead, event.DeliveryFinished}, func(t event.Type) bool {
			return string(t) == e || wild && strings.HasPrefix(string(t), prefix)
		}) {
			p.Addf("events", "must be event types of bell: inbox.created, inbox.updated, inbox.read, delivery.finished, or a prefix such as inbox.*")
			break
		}
	}
	return p.Err()
}

func (w Webhook) endpoint() *hail.Endpoint {
	ep := &hail.Endpoint{URL: w.URL, Types: append([]string{string(event.Notification)}, w.Events...)}
	for _, s := range []string{w.Secret, w.PreviousSecret} {
		if secret, err := hail.ParseSecret(s); err == nil {
			ep.Secrets = append(ep.Secrets, secret)
		}
	}
	return ep
}

// inbox has no settings: the inbox is only turned on and off.
type inbox struct{}

func (inbox) validate() error { return nil }

type validator interface{ validate() error }

type (
	weCom    struct{ chat.WeComConfig }
	dingTalk struct{ chat.DingTalkConfig }
	feishu   struct{ chat.FeishuConfig }
	weChat   struct{ chat.WeChatConfig }
)

func (c weCom) validate() error    { return c.Validate() }
func (c dingTalk) validate() error { return c.Validate() }
func (c feishu) validate() error   { return c.Validate() }
func (c weChat) validate() error   { return c.Validate() }

// empty returns a pointer to the empty settings of c.
func empty(c notify.Channel) any {
	switch c {
	case notify.Email:
		return &Email{}
	case notify.SMS:
		return &SMS{}
	case notify.Push:
		return &Push{}
	case notify.Inbox:
		return &inbox{}
	case notify.Webhook:
		return &Webhook{}
	case notify.WeCom:
		return &weCom{}
	case notify.DingTalk:
		return &dingTalk{}
	case notify.Feishu:
		return &feishu{}
	case notify.WeChat:
		return &weChat{}
	}
	return nil
}

var shapes = func() map[notify.Channel]stored.Shape {
	out := map[notify.Channel]stored.Shape{}
	for _, c := range notify.Channels {
		out[c] = stored.ShapeFor(empty(c))
	}
	return out
}()

// calls reports whether bell calls the URL that a setting holds.
func calls(s stored.Setting) bool {
	switch s.Name[strings.LastIndexByte(s.Name, '.')+1:] {
	case "endpoint", "accounts_endpoint", "token_url", "url":
		return true
	}
	return false
}

// Options are what the providers of all apps share.
type Options struct {
	// Allow are the internal networks that may be reached all the same.
	Allow []netip.Prefix
	// Pacer keeps to the rate limits of the chat platforms, as in
	// chat.Options.
	Pacer func(name string, limit int, window time.Duration) (chat.Pacer, error)
	// Logger receives what the mail servers' clients report.
	Logger *slog.Logger
}

// Providers implements settings.Providers, and opens channels.
type Providers struct {
	guard       *client.Guard
	http, http2 *http.Client
	chat        chat.Options
	logger      *slog.Logger
}

var _ settings.Providers = (*Providers)(nil)

// New returns the providers.
func New(o Options) (*Providers, error) {
	guard, err := client.NewGuard(client.GuardConfig{Allow: o.Allow, MaxRedirects: -1})
	if err != nil {
		return nil, err
	}
	p := &Providers{guard: guard, http: guard.Client(nil), logger: cmp.Or(o.Logger, slog.Default())}
	p.http.Timeout = 10 * time.Second
	// APNs speaks only HTTP/2.
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.Protocols = new(http.Protocols)
	base.Protocols.SetHTTP2(true)
	p.http2 = guard.Client(base)
	p.http2.Timeout = 30 * time.Second
	p.chat = chat.Options{Client: p.http, Pacer: o.Pacer}
	return p, nil
}

// HTTP is the client that posts webhooks. It has no timeout of its own.
func (p *Providers) HTTP() *http.Client {
	c := *p.http
	c.Timeout = 0
	return &c
}

// Shape says which settings c has, and which of them are secrets.
func (p *Providers) Shape(c notify.Channel) stored.Shape { return shapes[c] }

// SentTo returns the settings that say to which server a secret is sent: those
// of its own provider.
func (p *Providers) SentTo(c notify.Channel, secret string) []string {
	if c == notify.Email {
		return []string{"addr", "security"}
	}
	prefix := ""
	if i := strings.LastIndexByte(secret, '.'); i >= 0 {
		prefix = secret[:i+1]
	}
	var out []string
	for x := range shapes[c].All() {
		// A URL that is a secret, such as a group robot's, is its own server.
		if rest, ok := strings.CutPrefix(x.Name, prefix); ok && calls(x) && !x.Secret && !strings.Contains(rest, ".") {
			out = append(out, x.Name)
		}
	}
	return out
}

// Check reports the first thing wrong with values, without showing any.
func (p *Providers) Check(c notify.Channel, values map[string]string) error {
	_, err := p.parse(c, values)
	return err
}

func (p *Providers) parse(c notify.Channel, values map[string]string) (any, error) {
	cfg := empty(c)
	if cfg == nil {
		return nil, notify.Invalid("channel", "Name a channel.")
	}
	if err := stored.Fill(cfg, values); err != nil {
		return nil, settings.Refused(err)
	}
	if err := cfg.(validator).validate(); err != nil {
		if bad, ok := errors.AsType[*veto.Error](err); ok && len(bad.Violations) > 0 {
			v := bad.Violations[0]
			return nil, notify.Invalid(cmp.Or(v.Field, "settings"), sentence(cmp.Or(v.Field, "The channel"), v.Message))
		}
		first, _, _ := strings.Cut(err.Error(), "\n")
		return nil, notify.Invalid("settings", sentence("", first))
	}
	for _, name := range slices.Sorted(maps.Keys(values)) {
		x, _ := shapes[c].Find(name)
		if !calls(x) {
			continue
		}
		u, err := url.Parse(values[name])
		if err == nil && u.User != nil && !x.Secret {
			return nil, notify.Invalid(name, "The URL must not hold a user name or a password: it is no secret.")
		}
		if err != nil {
			return nil, notify.Invalid(name, "Write a whole URL, such as https://api.example.com.")
		}
		if oddAddress(u.Hostname()) {
			return nil, notify.Invalid(name, oddMessage)
		}
		if p.guard.CheckURL(u) != nil || !p.reachable(u.Hostname()) {
			return nil, notify.InternalAddress(name)
		}
	}
	if e, ok := cfg.(*Email); ok {
		host, _, err := net.SplitHostPort(e.Addr)
		if err != nil || oddAddress(host) {
			return nil, notify.Invalid("addr", oddMessage)
		}
		if !p.reachable(host) {
			return nil, notify.InternalAddress("addr")
		}
	}
	if s, ok := cfg.(*SMS); ok && s.Twilio != nil {
		// Only Twilio calls it, but it is stored and shown in the open.
		if u, err := url.Parse(s.Twilio.StatusCallback); err == nil && u.User != nil {
			return nil, notify.Invalid("twilio.status_callback", "The URL must not hold a user name or a password: it is no secret.")
		}
	}
	return cfg, nil
}

const oddMessage = "Write the server as a name, or as an IP address in its usual form, such as 8.8.8.8."

// oddAddress reports a host that is an IP address in a form that some programs
// read and others do not, such as 127.1, 0x7f000001 or 2130706433: what ends in
// a number is no name. The guard refuses them when they are called, which is
// late to hear of it.
func oddAddress(host string) bool {
	if _, err := netip.ParseAddr(host); err == nil {
		return false
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	last := host[strings.LastIndexByte(host, '.')+1:]
	hex, isHex := strings.CutPrefix(last, "0x")
	return strings.Trim(last, "0123456789") == "" || isHex && strings.Trim(hex, "0123456789abcdef") == ""
}

// reachable refuses hosts that are certain to be internal. What a name stands
// for is checked when it is connected to.
func (p *Providers) reachable(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		host = "127.0.0.1"
	}
	ip, err := netip.ParseAddr(host)
	return err != nil || p.guard.CheckAddr(netip.AddrPortFrom(ip, 443)) == nil
}

func sentence(subject, message string) string {
	message = strings.TrimSpace(subject + " " + message)
	if message != "" {
		message = strings.ToUpper(message[:1]) + message[1:]
	}
	return strings.TrimSuffix(message, ".") + "."
}

// Opened is a channel that is ready to send. Only what belongs to it is set.
type Opened struct {
	Mailer    channels.Mailer
	SMS       sms.Sender
	Countries []string
	// Poller asks the SMS provider about delivery reports. It is nil when the
	// provider posts them, which CallbackURL and CallbackToken check.
	Poller                     notifications.SMSPoller
	CallbackURL, CallbackToken string
	Push                       channels.PushSender
	PushTTL                    time.Duration
	Chat                       chat.Sender
	ChatApp                    notifications.ChatApp
	Endpoint                   *hail.Endpoint
}

// Open returns the channel that values describe.
func (p *Providers) Open(c notify.Channel, values map[string]string) (Opened, error) {
	cfg, err := p.parse(c, values)
	if err != nil {
		return Opened{}, err
	}
	var out Opened
	switch cfg := cfg.(type) {
	case *Email:
		mail := cfg.smtp()
		mail.Dial = p.guard.DialContext
		out.Mailer, err = smtp.New(mail, p.logger)
	case *SMS:
		out.Countries = cfg.Countries
		out.SMS, err = sms.New(cfg.Config, p.http)
		if t := cfg.Twilio; t != nil && t.StatusCallback != "" {
			out.CallbackURL, out.CallbackToken = t.StatusCallback, t.CallbackToken()
		} else {
			out.Poller, _ = out.SMS.(notifications.SMSPoller)
		}
	case *Push:
		out.PushTTL = cfg.TTL
		long := p.HTTP()
		long.Timeout = 30 * time.Second
		if cfg.APNs != nil {
			cfg.APNs.Client = p.http2
		}
		if cfg.APNsSandbox != nil {
			cfg.APNsSandbox.Client = p.http2
		}
		if cfg.FCM != nil {
			cfg.FCM.Client = long
		}
		if cfg.WNS != nil {
			cfg.WNS.Client = long
		}
		out.Push, err = cfg.Router()
	case *Webhook:
		out.Endpoint = cfg.endpoint()
	case *weCom:
		out.ChatApp = notifications.ChatApp{People: cfg.People(), Groups: slices.Sorted(maps.Keys(cfg.Groups))}
		out.Chat, err = chat.NewWeCom(cfg.WeComConfig, p.chat)
	case *dingTalk:
		out.ChatApp = notifications.ChatApp{People: cfg.People(), Groups: slices.Sorted(maps.Keys(cfg.Groups))}
		out.Chat, err = chat.NewDingTalk(cfg.DingTalkConfig, p.chat)
	case *feishu:
		out.ChatApp = notifications.ChatApp{People: cfg.People(), Groups: slices.Sorted(maps.Keys(cfg.Groups))}
		out.Chat, err = chat.NewFeishu(cfg.FeishuConfig, p.chat)
	case *weChat:
		out.ChatApp = notifications.ChatApp{People: true, Account: cfg.AppID}
		out.Chat, err = chat.NewWeChat(cfg.WeChatConfig, p.chat)
	}
	if err != nil {
		return Opened{}, fmt.Errorf("%s: %w", c, err)
	}
	return out, nil
}

// Describe says how a version is set up, without its secrets.
func (p *Providers) Describe(v settings.Version) settings.Summary {
	var out settings.Summary
	cfg := empty(v.Channel)
	if cfg == nil || stored.Fill(cfg, v.Plain) != nil {
		return out
	}
	groups := map[string]bool{}
	for name := range v.Hints {
		if x, _ := shapes[v.Channel].Find(name); x.Entry != "" {
			groups[x.Entry] = true
		}
	}
	out.Groups = slices.Sorted(maps.Keys(groups))
	switch cfg := cfg.(type) {
	case *Email:
		out.Providers, out.Sender = []string{"smtp"}, cfg.From
	case *SMS:
		out.Countries = cfg.Countries
		switch {
		case cfg.Aliyun != nil:
			out.Providers, out.Sender = []string{"aliyun"}, cfg.Aliyun.SignName
		case cfg.Tencent != nil:
			out.Providers, out.Sender = []string{"tencent"}, cfg.Tencent.SignName
		case cfg.Twilio != nil:
			out.Providers, out.Sender = []string{"twilio"}, cmp.Or(cfg.Twilio.From, cfg.Twilio.MessagingServiceSID)
		}
	case *Push:
		for _, name := range []string{platforms.APNs, platforms.APNsSandbox, platforms.FCM, platforms.WNS} {
			has := func(all map[string]string) bool {
				for key := range all {
					if strings.HasPrefix(key, name+".") {
						return true
					}
				}
				return false
			}
			if has(v.Plain) || has(v.Hints) {
				out.Providers = append(out.Providers, name)
			}
		}
		if a := cmp.Or(cfg.APNs, cfg.APNsSandbox); a != nil {
			out.Sender = a.Topic
		}
	case *Webhook:
		if u, err := url.Parse(v.Hints["url"]); err == nil {
			out.Sender = u.Host
		}
	case *weCom:
		if out.People = cfg.People(); out.People {
			out.Sender = cfg.CorpID + " / " + strconv.FormatInt(cfg.AgentID, 10)
		}
	case *dingTalk:
		out.People, out.Sender = cfg.People(), cfg.ClientID
	case *feishu:
		out.People, out.Sender = cfg.People(), cfg.AppID
	case *weChat:
		out.People, out.Sender = true, cfg.AppID
	}
	return out
}
