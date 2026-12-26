package bell

import (
	"cmp"
	"maps"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/luminyra/bell/internal/port/reports"
	tillport "github.com/luminyra/bell/internal/port/till"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/hail"
	larkevent "github.com/luminyra/lark/event"
	murmurevent "github.com/luminyra/murmur/event"
	"github.com/luminyra/seal/box"
	"github.com/luminyra/seal/pass"
	"github.com/luminyra/veto"
)

func at(list string, i int) string { return list + "[" + strconv.Itoa(i) + "]" }

func address(p *veto.Collector, field, addr string) {
	if _, _, err := net.SplitHostPort(addr); err != nil {
		p.Addf(field, "must be host:port")
	}
}

// target checks the address of a service that bell calls: host:port, or a
// disc:/// name when discovery resolves it.
func target(p *veto.Collector, field, addr string, discovered bool) {
	name, ok := strings.CutPrefix(addr, "disc:///")
	switch {
	case !ok:
		address(p, field, addr)
	case !discovered:
		p.Addf(field, "disc:/// needs discovery.enabled")
	case name == "" || strings.ContainsAny(name, "/?#"):
		p.Addf(field, "must be disc:/// and a service name")
	}
}

func webhookSecrets(p *veto.Collector, field string, secrets []string) {
	for i, s := range secrets {
		if _, err := hail.ParseSecret(s); err != nil {
			p.Addf(at(field, i), "must be a webhook secret (whsec_..., at least 16 bytes)")
		}
	}
}

func httpURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

func appID(s string) bool { return s != "" && !strings.ContainsAny(s, "/ \t") }

// Validate reports every invalid setting at once, as a *veto.Error. The
// sections check themselves, in methods that conf does not call a second
// time; the rest relates one to another.
func (c *Config) Validate() error {
	var p veto.Collector
	if _, err := c.keyring(); err != nil {
		p.Addf("", "%s", err.Error())
	}
	p.Check("ward", c.Ward.validate())
	if c.Ward.Address != "" {
		target(&p, "ward.address", c.Ward.Address, c.Discovery.Enabled)
	}
	if len(c.Ward.Texts.Secrets) > 0 && c.Internal.Disabled {
		p.Addf("ward.texts", "is served on the internal listener, which is disabled")
	}
	if len(c.Ward.Mail.Secrets) > 0 {
		if c.Internal.Disabled {
			p.Addf("ward.mail", "is served on the internal listener, which is disabled")
		}
		switch {
		case !appID(c.Ward.Mail.App):
			p.Addf("ward.mail.app", "must be the ID of the app whose email sends ward's mail")
		case c.Ward.Mail.App == c.Console.App:
			p.Addf("ward.mail.app", "must not be console.app, for which bell sends nothing but the notices of reports")
		}
		if len(c.Ward.Texts.Secrets) > 0 && c.Ward.Mail.Path == c.Ward.Texts.Path {
			p.Addf("ward.mail.path", "must differ from ward.texts.path")
		}
		if c.Ward.Webhook.Configured() && c.Ward.Mail.Path == c.Ward.Webhook.Path {
			p.Addf("ward.mail.path", "must differ from ward.webhook.path")
		}
	}
	if c.Ward.Webhook.Configured() {
		if c.Internal.Disabled {
			p.Addf("ward.webhook", "is served on the internal listener, which is disabled")
		}
		if len(c.Ward.Texts.Secrets) > 0 && c.Ward.Webhook.Path == c.Ward.Texts.Path {
			p.Addf("ward.webhook.path", "must differ from ward.texts.path")
		}
	}
	p.Check("database", c.Database.Validate())
	address(&p, "http.addr", c.HTTP.Addr)
	address(&p, "grpc.addr", c.GRPC.Addr)
	if !c.Internal.Disabled {
		address(&p, "internal.addr", c.Internal.Addr)
	}
	p.Check("auth", c.Auth.validate())
	p.Check("console", c.Console.validate())
	if d := c.Delivery; d.Interval <= 0 || d.Concurrency < 1 || d.MaxAttempts < 1 || d.RetryDelay <= 0 || d.MaxRetryDelay < d.RetryDelay {
		p.Addf("delivery", "interval, concurrency, max_attempts and retry_delay must be positive, and max_retry_delay at least retry_delay")
	} else if open := cmp.Or(c.Database.MaxOpenConns, 20); open > 0 && open <= c.relays() {
		p.Addf("database.max_open_conns", "must be above delivery.concurrency and, with events, events.concurrency together")
	}
	if c.Webhooks.Lifetime <= 0 || c.Webhooks.Timeout <= 0 {
		p.Addf("webhooks", "lifetime and timeout must be positive")
	}
	p.Check("events", c.Events.validate())
	p.Check("till", c.Till.validate())
	p.Check("coffer", c.Coffer.validate())
	for name, r := range map[string]Reported{"lark": c.lark(), "murmur": c.murmur()} {
		p.Check(name, r.validate())
		if r.Enabled && c.Console.App == "" {
			p.Addf(name+".enabled", "needs console.app: the reports go to those of its users who hold one of %s.roles", name)
		}
		if r.Enabled && c.Ward.Address == "" {
			p.Addf(name+".enabled", "needs ward.address, to find who holds one of %s.roles", name)
		}
	}
	if c.Events.Enabled || c.Till.Enabled || c.Coffer.Enabled || c.Lark.Enabled || c.Murmur.Enabled || c.Ward.Events.Enabled {
		p.Check("", veto.Field("nats.url", c.NATS.URL, veto.Required, dovenats.CheckURL))
	}
	if r := c.Retention; r.Notifications <= 0 || r.WardMail <= 0 || r.ReadInbox <= 0 || r.Audit <= 0 || r.Every <= 0 {
		p.Addf("retention", "notifications, ward_mail, read_inbox, audit and every must be positive")
	}
	if c.Reports.Every <= 0 || c.Reports.Window <= 0 || c.Reports.Batch <= 0 {
		p.Addf("reports", "every, window and batch must be positive")
	}
	return p.Err()
}

func (w Ward) validate() error {
	var p veto.Collector
	if w.Timeout <= 0 {
		p.Addf("timeout", "must be positive")
	}
	if !strings.HasPrefix(w.Texts.Path, "/") {
		p.Addf("texts.path", "must start with /")
	}
	webhookSecrets(&p, "texts.secrets", w.Texts.Secrets)
	if !strings.HasPrefix(w.Mail.Path, "/") {
		p.Addf("mail.path", "must start with /")
	}
	webhookSecrets(&p, "mail.secrets", w.Mail.Secrets)
	if a := w.Mail.Alert; a.Limit < 0 || a.Limit > 0 && a.Window < time.Second {
		p.Addf("mail.alert", "limit must not be negative, and window at least a second")
	}
	if e := w.Events; e.Enabled {
		consumer(&p, "events.", e.SubjectPrefix, e.Stream, e.Group)
	}
	if !strings.HasPrefix(w.Webhook.Path, "/") {
		p.Addf("webhook.path", "must start with /")
	}
	webhookSecrets(&p, "webhook.secrets", w.Webhook.Secrets)
	for _, app := range slices.Sorted(maps.Keys(w.Webhook.AppSecrets)) {
		webhookSecrets(&p, "webhook.app_secrets."+app, w.Webhook.AppSecrets[app])
	}
	return p.Err()
}

func (a Auth) validate() error {
	var p veto.Collector
	if !httpURL(a.Issuer) {
		p.Addf("issuer", "must be ward's public URL, such as https://auth.example.com")
	}
	// ward's keys are read from the issuer unless jwks_url says otherwise.
	field, keys := "issuer", a.Issuer
	if a.JWKSURL != "" {
		field, keys = "jwks_url", a.JWKSURL
		if !httpURL(keys) {
			p.Addf(field, "must be an http or https URL")
		}
	}
	if u, err := url.Parse(keys); err == nil && u.Scheme == "http" && !a.JWKS.AllowHTTP && !veto.Loopback(u.Hostname()) {
		p.Addf(field, "must be https to read ward's keys, or set auth.jwks.allow_http")
	}
	p.Check("jwks", a.JWKS.Validate())
	if a.Leeway < 0 {
		p.Addf("leeway", "must not be negative")
	}
	for i, s := range a.GatewaySecrets {
		if b, err := box.DecodeBase64(s); err != nil || len(b) < pass.MinSecretSize {
			p.Addf(at("gateway_secrets", i), "must be base64 of at least %d bytes", pass.MinSecretSize)
		}
	}
	return p.Err()
}

func (k Console) validate() error {
	var p veto.Collector
	if k.App == "" {
		if len(k.CORSOrigins) > 0 {
			p.Addf("app", "must name the console's ward app for cors_origins to mean anything")
		}
		return p.Err()
	}
	if !appID(k.App) {
		p.Addf("app", "must be an app ID without slashes or spaces")
	}
	for i, r := range k.AdminRoles {
		role(&p, at("admin_roles", i), r)
	}
	for i, r := range k.ViewerRoles {
		role(&p, at("viewer_roles", i), r)
	}
	if len(k.AdminRoles)+len(k.ViewerRoles) == 0 {
		p.Addf("admin_roles", "must name a role, or no one could sign in")
	}
	for i, o := range k.CORSOrigins {
		u, err := url.Parse(o)
		if err != nil || !httpURL(o) || strings.Contains(u.Host, "*") || u.Scheme+"://"+u.Host != o || strings.ToLower(o) != o {
			p.Addf(at("cors_origins", i), "must be an origin such as https://bell-console.example.com, without a path or wildcard")
		}
	}
	return p.Err()
}

func role(p *veto.Collector, field, name string) {
	if strings.TrimSpace(name) == "" {
		p.Addf(field, "must name a role")
	}
}

func (e Events) validate() error {
	if !e.Enabled {
		return nil
	}
	var p veto.Collector
	stream(&p, "", e.SubjectPrefix, e.Stream)
	if e.Interval <= 0 || e.Concurrency < 1 || e.MaxAge < 0 {
		p.Addf("", "interval and concurrency must be positive")
	}
	return p.Err()
}

func (t Till) validate() error {
	if !t.Enabled {
		return nil
	}
	var p veto.Collector
	consumer(&p, "", t.SubjectPrefix, t.Stream, t.Group)
	for i, e := range t.Events {
		if !tillport.Known(e) {
			p.Addf(at("events", i), "names no event type that bell words")
		}
	}
	if t.Concurrency < 1 {
		p.Addf("concurrency", "must be positive")
	}
	return p.Err()
}

func (k Coffer) validate() error {
	var p veto.Collector
	if k.CheckEvery <= 0 {
		p.Addf("check_every", "must be positive")
	}
	if !k.Enabled {
		return p.Err()
	}
	consumer(&p, "", k.SubjectPrefix, k.Stream, k.Group)
	if k.Concurrency < 1 {
		p.Addf("concurrency", "must be positive")
	}
	return p.Err()
}

// lark returns the settings of its reports with the defaults of lark.
func (c Config) lark() Reported {
	return c.Lark.defaults(larkevent.DefaultSubjectPrefix, "LARK_EVENTS", "lark.admin")
}

// murmur returns those of murmur.
func (c Config) murmur() Reported {
	return c.Murmur.defaults(murmurevent.DefaultSubjectPrefix, "MURMUR_EVENTS", "murmur.admin")
}

func (r Reported) defaults(prefix, stream, role string) Reported {
	r.SubjectPrefix, r.Stream = cmp.Or(r.SubjectPrefix, prefix), cmp.Or(r.Stream, stream)
	if len(r.Roles) == 0 {
		r.Roles = []string{role}
	}
	return r
}

// reviewers returns whom the reports of each service are for. It holds also
// when the service is no longer read: what was asked stays in inboxes.
func (c Config) reviewers() map[string][]string {
	return map[string][]string{reports.Lark: c.lark().Roles, reports.Murmur: c.murmur().Roles}
}

func (r Reported) validate() error {
	var p veto.Collector
	if slices.Contains(r.Roles, "") {
		p.Addf("roles", "must not be empty")
	}
	if !r.Enabled {
		return p.Err()
	}
	consumer(&p, "", r.SubjectPrefix, r.Stream, r.Group)
	if r.Concurrency < 1 {
		p.Addf("concurrency", "must be positive")
	}
	if r.URL != "" {
		if u, err := url.Parse(reports.Link(r.URL, "app", "1")); err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" {
			p.Addf("url", "must be the http or https address of a report in a console, with {app} and {report} for their IDs")
		}
	}
	return p.Err()
}

// stream checks where events are published, in the settings after at.
func stream(p *veto.Collector, at, prefix, name string) {
	if !validSubject(prefix) {
		p.Addf(at+"subject_prefix", "must be a NATS subject without wildcards")
	}
	if !validToken(name) {
		p.Addf(at+"stream", "must be a stream name without '.', '*', '>' or spaces")
	}
}

// consumer checks where events are read from, and as whom.
func consumer(p *veto.Collector, at, prefix, name, group string) {
	stream(p, at, prefix, name)
	if !validToken(group) {
		p.Addf(at+"group", "must be a consumer name without '.', '*', '>' or spaces")
	}
}

// validToken reports whether s is a non-empty NATS subject token.
func validToken(s string) bool {
	return s != "" && !strings.ContainsFunc(s, func(r rune) bool {
		return r <= ' ' || r == '.' || r == '*' || r == '>' || r > 0x7e
	})
}

// validSubject reports whether s is a NATS subject of literal tokens.
func validSubject(s string) bool {
	for t := range strings.SplitSeq(s, ".") {
		if !validToken(t) {
			return false
		}
	}
	return true
}
