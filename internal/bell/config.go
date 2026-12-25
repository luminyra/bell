// Package bell assembles and runs the bell process: its configuration, its
// adapters and the servers, relays and workers that srv runs.
package bell

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/netip"
	"os"
	"slices"
	"syscall"
	"time"

	"github.com/luminyra/beam/platforms"
	"github.com/luminyra/bell/internal/adapter/chat"
	"github.com/luminyra/bell/internal/adapter/outbound"
	"github.com/luminyra/bell/internal/adapter/sms"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/cask"
	"github.com/luminyra/codec/toml"
	"github.com/luminyra/conf"
	"github.com/luminyra/conf/consul"
	discovery "github.com/luminyra/disc/consul"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/hail"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/workload"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"
)

// Config is the whole configuration. bell reads it at start; a change while
// it runs is logged and waits for the next start.
type Config struct {
	// Apps are the ward apps bell serves, each with its keys and providers.
	Apps []App `toml:"apps" reload:"restart"`
	Auth Auth  `toml:"auth" env:"AUTH" reload:"restart"`
	Ward Ward  `toml:"ward" env:"WARD" reload:"restart"`
	// Console serves the API of bell's web console to its operators.
	Console   Console          `toml:"console" env:"CONSOLE" reload:"restart"`
	Templates Templates        `toml:"templates" reload:"restart"`
	Limits    []outbound.Limit `toml:"limits" reload:"restart"`
	Database  cask.PoolConfig  `toml:"database" env:"DATABASE" reload:"restart"`
	Delivery  Delivery         `toml:"delivery" env:"DELIVERY" reload:"restart"`
	Webhooks  Webhooks         `toml:"webhooks" env:"WEBHOOKS" reload:"restart"`
	Events    Events           `toml:"events" env:"EVENTS" reload:"restart"`
	// Till words till's events as notices to its customers.
	Till Till `toml:"till" env:"TILL" reload:"restart"`
	// Coffer words coffer's events as notices to those who may approve, and
	// to those whose agents asked.
	Coffer Coffer `toml:"coffer" env:"COFFER" reload:"restart"`
	// NATS carries bell's events, with events.enabled, and those of till,
	// coffer and ward, with till.enabled, coffer.enabled and
	// ward.events.enabled. bell starts and serves without it, and catches up
	// once it is there.
	NATS      dovenats.Connection `toml:"nats" env:"NATS" reload:"restart"`
	Retention Retention           `toml:"retention" env:"RETENTION" reload:"restart"`
	Reports   Reports             `toml:"reports" env:"REPORTS" reload:"restart"`
	HTTP      HTTP                `toml:"http" env:"HTTP" reload:"restart"`
	GRPC      GRPC                `toml:"grpc" env:"GRPC" reload:"restart"`
	Internal  Internal            `toml:"internal" env:"INTERNAL" reload:"restart"`
	Log       sl.Config           `toml:"log" env:"LOG" reload:"restart"`
	Telemetry telemetry.Config    `toml:"telemetry" env:"TELEMETRY" reload:"restart"`
	Lifecycle srv.Config          `toml:"lifecycle" env:"LIFECYCLE" reload:"restart"`
	// Discovery registers bell's gRPC address in Consul while it is ready,
	// and resolves a disc:///ward address.
	Discovery discovery.ServiceConfig `toml:"discovery" env:"DISCOVERY" reload:"restart"`
	// Identity is bell's identity among the platform's services: both
	// listeners serve mutual TLS with it, and bell calls ward with it.
	Identity workload.Config `toml:"identity" env:"IDENTITY" reload:"restart"`
}

// App is a ward app that bell serves.
type App struct {
	// ID is the app's ID, the aud of its access tokens.
	ID string `toml:"id"`
	// Name is what the console calls the app. Empty is its ID.
	Name string `toml:"name"`
	// Keys are the bk_ keys its backends call bell with. List the old and
	// the new one while a key rotates.
	Keys []string `toml:"keys" secret:"true"`
	// AdminKeys are bk_ keys that may also edit the app's templates in the
	// database, for a console or a deployment. Empty, no one may.
	AdminKeys []string `toml:"admin_keys" secret:"true"`
	// SecretKey is one of the app's ward secret keys (sk_...), with which
	// bell reads users' verified addresses and push tokens. Without it,
	// users get no mail, texts or push notifications unless Send names an
	// address.
	SecretKey string `toml:"secret_key" secret:"true"`
	// DefaultLocale words notifications for users who chose no language.
	// Empty is templates.default_locale.
	DefaultLocale string `toml:"default_locale"`
	// Email sends the app's mail. Empty sends none.
	Email *Email `toml:"email"`
	// SMS sends the app's texts. Empty sends none.
	SMS *sms.Config `toml:"sms"`
	// SMSCountries, when not empty, are the calling codes texts may go to,
	// such as "+86".
	SMSCountries []string `toml:"sms_countries"`
	Push         AppPush  `toml:"push"`
	// Webhook is the app's endpoint, for the webhook channel and the events
	// it takes. Empty, or not enabled, sends no webhook.
	Webhook *AppWebhook `toml:"webhook"`
	// WeCom, DingTalk and Feishu send messages to people and groups of a
	// company, and WeChat the template messages of an Official Account.
	// Empty, or not enabled, sends none.
	WeCom    *chat.WeComConfig    `toml:"wecom"`
	DingTalk *chat.DingTalkConfig `toml:"dingtalk"`
	Feishu   *chat.FeishuConfig   `toml:"feishu"`
	WeChat   *chat.WeChatConfig   `toml:"wechat"`
}

// chatPlatform is one of an app's chat channels that is enabled.
type chatPlatform struct {
	channel  notify.Channel
	app      notifications.ChatApp
	validate func() error
	open     func(chat.Options) (chat.Sender, error)
}

// chats returns the enabled chat channels of a.
func (a App) chats() []chatPlatform {
	var out []chatPlatform
	if c := a.WeCom; c != nil && c.Enabled {
		out = append(out, chatPlatform{
			notify.WeCom, notifications.ChatApp{People: c.People(), Groups: slices.Sorted(maps.Keys(c.Groups))}, c.Validate,
			func(o chat.Options) (chat.Sender, error) { return chat.NewWeCom(*c, o) },
		})
	}
	if c := a.DingTalk; c != nil && c.Enabled {
		out = append(out, chatPlatform{
			notify.DingTalk, notifications.ChatApp{People: c.People(), Groups: slices.Sorted(maps.Keys(c.Groups))}, c.Validate,
			func(o chat.Options) (chat.Sender, error) { return chat.NewDingTalk(*c, o) },
		})
	}
	if c := a.Feishu; c != nil && c.Enabled {
		out = append(out, chatPlatform{
			notify.Feishu, notifications.ChatApp{People: c.People(), Groups: slices.Sorted(maps.Keys(c.Groups))}, c.Validate,
			func(o chat.Options) (chat.Sender, error) { return chat.NewFeishu(*c, o) },
		})
	}
	if c := a.WeChat; c != nil && c.Enabled {
		out = append(out, chatPlatform{
			notify.WeChat, notifications.ChatApp{People: true, Account: c.AppID}, c.Validate,
			func(o chat.Options) (chat.Sender, error) { return chat.NewWeChat(*c, o) },
		})
	}
	return out
}

// webhook returns the app's endpoint if it is enabled, else nil.
func (a App) webhook() *AppWebhook {
	if a.Webhook == nil || !a.Webhook.Enabled {
		return nil
	}
	return a.Webhook
}

// Email locates an app's mail server. Settings left empty take their
// defaults, which configuration tags do not reach inside the list of apps.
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

// SMTP returns the mailer's configuration, with the defaults filled in.
func (e Email) SMTP() smtp.Config {
	c := smtp.Config{Addr: e.Addr, Security: e.Security, Username: e.Username, Password: e.Password, From: e.From, Timeout: e.Timeout, LocalName: e.LocalName}
	if c.Security == "" {
		c.Security = smtp.StartTLS
	}
	if c.Timeout <= 0 {
		c.Timeout = 30 * time.Second
	}
	return c
}

// AppPush configures the push services of an app, as lark's do. Each
// provider is optional.
type AppPush struct {
	platforms.Config
	// TTL is how long push services keep a notification for an offline
	// device. Zero is a day.
	TTL time.Duration `toml:"ttl"`
}

// AppWebhook is an app's webhook endpoint.
type AppWebhook struct {
	// Enabled sends to the endpoint. One not enabled gets nothing, and its
	// other settings are not checked.
	Enabled bool   `toml:"enabled"`
	URL     string `toml:"url"`
	// Secrets sign each request, as Standard Webhooks describes: whsec_
	// secrets, each of which the endpoint may verify with.
	Secrets []string `toml:"secrets" secret:"true"`
	// Events are the event types the endpoint takes besides the
	// notifications of the webhook channel, such as delivery.finished or
	// inbox.*.
	Events []string `toml:"events"`
}

// Endpoint returns the hail endpoint of w.
func (w AppWebhook) Endpoint() hail.Endpoint {
	ep := hail.Endpoint{URL: w.URL, Types: append([]string{"notification"}, w.Events...)}
	for _, s := range w.Secrets {
		if secret, err := hail.ParseSecret(s); err == nil {
			ep.Secrets = append(ep.Secrets, secret)
		}
	}
	return ep
}

// endpoints returns the enabled webhook endpoints of the apps by app ID.
// Only they are sent to.
func (c *Config) endpoints() map[string]hail.Endpoint {
	out := map[string]hail.Endpoint{}
	for _, a := range c.Apps {
		if w := a.webhook(); w != nil {
			out[a.ID] = w.Endpoint()
		}
	}
	return out
}

// Auth says how users are authenticated: by ward's access tokens, and by the
// Identity-* headers that quay signs.
type Auth struct {
	// Issuer is ward's issuer setting. ward's keys are read from
	// <issuer>/.well-known/jwks.json, unless JWKSURL says otherwise.
	Issuer  string          `toml:"issuer" env:"ISSUER" required:"true"`
	JWKSURL string          `toml:"jwks_url" env:"JWKS_URL"`
	JWKS    seal.JWKSConfig `toml:"jwks" env:"JWKS"`
	Leeway  time.Duration   `toml:"leeway" env:"LEEWAY" default:"30s"`
	// GatewaySecrets are the secrets with which quay signs the Identity-*
	// headers, each base64 of at least 32 bytes.
	GatewaySecrets []string `toml:"gateway_secrets" env:"GATEWAY_SECRETS" secret:"true"`
}

// Ward is where bell looks users up, and where ward's texts come from.
type Ward struct {
	// Address is ward's gRPC address, host:port, or disc:///ward with
	// discovery.enabled. Required when an app has a secret key.
	Address string `toml:"address" env:"ADDRESS"`
	// Insecure calls ward without TLS, inside a private network only.
	Insecure bool          `toml:"insecure" env:"INSECURE"`
	Timeout  time.Duration `toml:"timeout" env:"TIMEOUT" default:"5s"`
	// Texts receives what ward posts to its sms.url, on the internal
	// listener.
	Texts WardTexts `toml:"texts" env:"TEXTS"`
	// Events are ward's events over NATS JetStream, and Webhook receives its
	// webhooks. By either one bell hears of the users and machines that ward
	// deleted, and deletes what it keeps of them.
	Events  WardEvents  `toml:"events" env:"EVENTS"`
	Webhook WardWebhook `toml:"webhook" env:"WEBHOOK"`
}

// WardEvents reads user.deleted and machine.deleted from the stream that
// ward publishes to, on bell's NATS.
type WardEvents struct {
	Enabled bool `toml:"enabled" env:"ENABLED"`
	// Stream is ward's stream.
	Stream string `toml:"stream" env:"STREAM" default:"WARD_EVENTS"`
	// SubjectPrefix is ward's nats.subject_prefix.
	SubjectPrefix string `toml:"subject_prefix" env:"SUBJECT_PREFIX" default:"ward.events"`
	// Group names the durable consumer that bell's replicas share.
	Group string `toml:"group" env:"GROUP" default:"bell"`
}

// WardWebhook receives ward's webhooks on the internal listener, for
// deployments where ward does not publish to bell's NATS.
type WardWebhook struct {
	// Path is where ward posts: http://<bell>:<internal port><path>.
	Path string `toml:"path" env:"PATH" default:"/hooks/ward"`
	// Secrets are the whsec_ secrets of webhooks that take the events of
	// every app bell serves.
	Secrets []string `toml:"secrets" env:"SECRETS" secret:"true"`
	// AppSecrets are the whsec_ secrets of each app's own webhooks, by app
	// ID.
	AppSecrets map[string][]string `toml:"app_secrets" secret:"true"`
}

// Configured reports whether a secret is set, which turns the webhook on.
func (w WardWebhook) Configured() bool {
	if len(w.Secrets) > 0 {
		return true
	}
	for _, s := range w.AppSecrets {
		if len(s) > 0 {
			return true
		}
	}
	return false
}

// hearsDeletions reports whether bell learns of the users that ward deleted.
func (c *Config) hearsDeletions() bool { return c.Ward.Events.Enabled || c.Ward.Webhook.Configured() }

// WardTexts receives ward's texts.
type WardTexts struct {
	// Path is where ward posts: set ward's sms.url to
	// http://<bell>:<internal port><path>.
	Path string `toml:"path" env:"PATH" default:"/hooks/ward/sms"`
	// Secrets are ward's sms.secret, a whsec_ secret; the old and the new
	// one while it rotates. Empty turns the endpoint off.
	Secrets []string `toml:"secrets" env:"SECRETS" secret:"true"`
}

// Console says who may use bell's web console, a static site of its own that
// calls AdminService from the browser.
type Console struct {
	// App is the ward app that operators sign in to, whose access tokens
	// AdminService takes. Empty, bell does not serve AdminService.
	App string `toml:"app" env:"APP"`
	// AdminRoles are the roles in that app that let someone read everything
	// and make changes, and ViewerRoles those that let them read, with
	// addresses masked.
	AdminRoles  []string `toml:"admin_roles" env:"ADMIN_ROLES" default:"bell.admin"`
	ViewerRoles []string `toml:"viewer_roles" env:"VIEWER_ROLES" default:"bell.viewer"`
	// CORSOrigins are the origins that the console is served from, such as
	// https://bell-console.example.com. Pages of others cannot call
	// AdminService.
	CORSOrigins []string `toml:"cors_origins" env:"CORS_ORIGINS"`
}

// Templates configures the templates and their texts.
type Templates struct {
	// Dir holds a TOML or JSON file of texts per locale, such as en.toml and
	// zh-CN.toml. Empty uses only the built-in texts.
	Dir string `toml:"dir"`
	// DefaultLocale holds every text, and words what no other locale can.
	DefaultLocale string `toml:"default_locale" default:"en"`
	// Categories group templates for users' opt-outs. security, billing and
	// approvals are built in, the first required.
	Categories []templates.Category `toml:"categories"`
	// List are the templates.
	List []templates.Template `toml:"list"`
}

// Delivery tunes the relay that plans and delivers.
type Delivery struct {
	// Interval is how often the relay looks for work. The replica that
	// accepts a notification wakes its relay at once.
	Interval  time.Duration `toml:"interval" env:"INTERVAL" default:"500ms"`
	BatchSize int           `toml:"batch_size" env:"BATCH_SIZE" default:"100"`
	// Concurrency is how many notifications and deliveries the relay works
	// on at once, each taking a database connection.
	Concurrency int `toml:"concurrency" env:"CONCURRENCY" default:"8"`
	// MaxAttempts bounds the tries of a delivery, and of planning, after
	// which it fails and its fallback, if any, is tried.
	MaxAttempts int `toml:"max_attempts" env:"MAX_ATTEMPTS" default:"8"`
	// RetryDelay and MaxRetryDelay are the waits between tries, doubling.
	RetryDelay    time.Duration `toml:"retry_delay" env:"RETRY_DELAY" default:"2s"`
	MaxRetryDelay time.Duration `toml:"max_retry_delay" env:"MAX_RETRY_DELAY" default:"5m"`
	// Retention is how long relayed outbox rows are kept.
	Retention time.Duration `toml:"retention" env:"RETENTION" default:"1h"`
}

// Webhooks tunes the dispatcher of apps' webhooks.
type Webhooks struct {
	// Lifetime is how long a webhook that keeps failing is tried.
	Lifetime time.Duration `toml:"lifetime" env:"LIFETIME" default:"24h"`
	Timeout  time.Duration `toml:"timeout" env:"TIMEOUT" default:"10s"`
	// AllowPrivateNetworks lets the apps' webhook URLs reach private,
	// loopback and link-local addresses, for apps on bell's own network.
	// Off, such addresses are refused against server-side request forgery.
	AllowPrivateNetworks bool `toml:"allow_private_networks" env:"ALLOW_PRIVATE_NETWORKS"`
}

// Events publishes inbox and delivery events to NATS JetStream.
type Events struct {
	Enabled bool `toml:"enabled" env:"ENABLED"`
	// SubjectPrefix comes before the app and the type in each subject.
	SubjectPrefix string `toml:"subject_prefix" env:"SUBJECT_PREFIX" default:"bell.events"`
	// Stream is created over <subject_prefix>.> when it is missing.
	Stream      string        `toml:"stream" env:"STREAM" default:"BELL_EVENTS"`
	MaxAge      time.Duration `toml:"max_age" env:"MAX_AGE" default:"168h"`
	Interval    time.Duration `toml:"interval" env:"INTERVAL" default:"500ms"`
	Concurrency int           `toml:"concurrency" env:"CONCURRENCY" default:"2"`
	Retention   time.Duration `toml:"retention" env:"RETENTION" default:"1h"`
}

// Till reads the events of till, the payment service, from its JetStream
// stream on bell's NATS, and words those of the apps bell serves as notices
// to the customer: receipts, refunds, failed invoices, trials that end and
// subscriptions that ended.
type Till struct {
	Enabled bool `toml:"enabled" env:"ENABLED"`
	// SubjectPrefix is till's events.subject_prefix.
	SubjectPrefix string `toml:"subject_prefix" env:"SUBJECT_PREFIX" default:"till.events"`
	// Stream is till's events.stream.
	Stream string `toml:"stream" env:"STREAM" default:"TILL_EVENTS"`
	// Group names the durable consumer that bell's replicas share.
	Group string `toml:"group" env:"GROUP" default:"bell"`
	// Events are the event types worded: exact, or a prefix ending in *.
	// Empty is all of payment.succeeded, invoice.paid, refund.succeeded,
	// invoice.payment_failed, subscription.trial_ending and
	// subscription.canceled.
	Events []string `toml:"events" env:"EVENTS"`
	// Concurrency is how many events are handled at once.
	Concurrency int `toml:"concurrency" env:"CONCURRENCY" default:"4"`
}

// Coffer reads the events of coffer, the broker of credentials, from its
// JetStream stream on bell's NATS, and words those of the apps bell serves:
// a request for approval as notices to those who may decide, which change
// once it is settled, and the outcome as a notice to the person whose agent
// asked.
type Coffer struct {
	Enabled bool `toml:"enabled" env:"ENABLED"`
	// SubjectPrefix is coffer's events.subject_prefix.
	SubjectPrefix string `toml:"subject_prefix" env:"SUBJECT_PREFIX" default:"coffer.events"`
	// Stream is coffer's events.stream.
	Stream string `toml:"stream" env:"STREAM" default:"COFFER_EVENTS"`
	// Group names the durable consumer that bell's replicas share.
	Group string `toml:"group" env:"GROUP" default:"bell"`
	// Concurrency is how many events are handled at once.
	Concurrency int `toml:"concurrency" env:"CONCURRENCY" default:"4"`
	// CheckEvery is how often requests whose time is over, and those of people
	// who may no longer decide, are closed in the inboxes.
	CheckEvery time.Duration `toml:"check_every" env:"CHECK_EVERY" default:"1m"`
}

// Retention says how long records are kept.
type Retention struct {
	// Notifications are deleted with their deliveries after this long, and
	// the marks of the threads that were closed.
	Notifications time.Duration `toml:"notifications" env:"NOTIFICATIONS" default:"720h"`
	// ReadInbox items are deleted this long after they were read. Unread
	// items stay.
	ReadInbox time.Duration `toml:"read_inbox" env:"READ_INBOX" default:"2160h"`
	// Audit events are deleted after this long.
	Audit time.Duration `toml:"audit" env:"AUDIT" default:"8760h"`
	// Every is how often old records are deleted.
	Every time.Duration `toml:"every" env:"EVERY" default:"1h"`
}

// Reports configures how bell learns whether texts reached their phones.
// Alibaba Cloud's and Tencent Cloud's reports, and Twilio's without a
// status_callback, are polled.
type Reports struct {
	// Every is how often each app's provider is asked.
	Every time.Duration `toml:"every" env:"EVERY" default:"1m"`
	// Window is how long after sending a text waits for its report; after
	// that it stays sent.
	Window time.Duration `toml:"window" env:"WINDOW" default:"48h"`
	// Batch is how many texts of an app are asked about at a time.
	Batch int `toml:"batch" env:"BATCH" default:"100"`
}

// HTTP serves the HTTP/JSON API.
type HTTP struct {
	Addr           string         `toml:"addr" env:"ADDR" default:":8080"`
	TrustedProxies []netip.Prefix `toml:"trusted_proxies" env:"TRUSTED_PROXIES"`
}

// GRPC serves the gRPC API.
type GRPC struct {
	Addr string `toml:"addr" env:"ADDR" default:":9090"`
}

// Internal serves /metrics, /livez, /readyz and ward's texts, which clients
// must not reach.
type Internal struct {
	Addr     string `toml:"addr" env:"ADDR" default:":9100"`
	Disabled bool   `toml:"disabled" env:"DISABLED"`
}

// Decode decodes a TOML document strictly.
func Decode(data []byte, v any) error { return toml.Unmarshal(data, v) }

// Program returns how bell loads its configuration: from a Consul key when
// BELL_CONSUL_KEY is set, then the file that -config or BELL_CONFIG names,
// then BELL_ variables; and the triggers that reload it besides SIGHUP.
func Program(lookup func(string) (string, bool)) (conf.Program, []conf.Trigger) {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	program := conf.Program{Name: "bell", Decode: Decode, Keys: "toml", Env: true, Lookup: lookup}
	key, ok := lookup("BELL_CONSUL_KEY")
	if !ok || key == "" {
		return program, nil
	}
	kv := consul.KVConfig{Key: key}
	kv.Addr, _ = lookup("BELL_CONSUL_ADDR")
	kv.Token, _ = lookup("BELL_CONSUL_TOKEN")
	program.Sources = []conf.Source{consul.KV(kv, Decode)}
	return program, []conf.Trigger{consul.Changes(kv)}
}

// Load reads and validates the configuration once, for bell check.
func Load(args []string, lookup func(string) (string, bool), out io.Writer) (Config, error) {
	program, _ := Program(lookup)
	program.Output = out
	cfg, err := program.Load[Config](args)
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		return cfg, srv.UsageError(err)
	}
	return cfg, err
}

// WatchConfig loads the configuration and watches it, so that a change is
// reported as waiting for a restart.
func WatchConfig(args []string, lookup func(string) (string, bool), out io.Writer) (*conf.Live[Config], error) {
	program, triggers := Program(lookup)
	program.Output = out
	live, err := program.Watch[Config](args, append(triggers, conf.Signal(syscall.SIGHUP))...)
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		return nil, srv.UsageError(err)
	}
	return live, err
}

// AppIDs returns the IDs of the apps.
func (c *Config) AppIDs() []string {
	ids := make([]string, len(c.Apps))
	for i, a := range c.Apps {
		ids[i] = a.ID
	}
	return ids
}

// SecretKeys returns the ward secret key of each app that has one.
func (c *Config) SecretKeys() map[string]string {
	out := map[string]string{}
	for _, a := range c.Apps {
		if a.SecretKey != "" {
			out[a.ID] = a.SecretKey
		}
	}
	return out
}

// Keys returns the backend keys of each app.
func (c *Config) Keys() map[string][]string {
	out := map[string][]string{}
	for _, a := range c.Apps {
		out[a.ID] = a.Keys
	}
	return out
}

// AdminKeys returns the admin keys of each app.
func (c *Config) AdminKeys() map[string][]string {
	out := map[string][]string{}
	for _, a := range c.Apps {
		out[a.ID] = a.AdminKeys
	}
	return out
}

// relays returns the database connections that the relays may hold at once.
func (c *Config) relays() int {
	n := c.Delivery.Concurrency
	if c.Events.Enabled {
		n += c.Events.Concurrency
	}
	return n
}

// templateOptions are the options of templates.Load.
func (c *Config) templateOptions() templates.Options {
	return templates.Options{Default: c.Templates.DefaultLocale, Templates: c.Templates.List, Categories: c.Templates.Categories}
}

// apps returns what the use cases know of each app, whose providers o may
// give.
func (c *Config) apps(o Options) map[string]notifications.App {
	out := map[string]notifications.App{}
	for _, a := range c.Apps {
		chats := map[notify.Channel]notifications.ChatApp{}
		for _, x := range a.chats() {
			chats[x.channel] = x.app
		}
		out[a.ID] = notifications.App{
			DefaultLocale: a.DefaultLocale,
			Email:         a.Email != nil || o.Mailers[a.ID] != nil,
			SMS:           a.SMS != nil || o.SMS[a.ID] != nil,
			Push:          a.Push.Configured() || o.Push[a.ID] != nil,
			Webhook:       a.webhook() != nil, SMSCountries: a.SMSCountries,
			Chats: chats,
		}
	}
	return out
}

// CheckTemplates loads the templates and texts of cfg, for bell check.
func CheckTemplates(cfg Config) error {
	var sources []fs.FS
	if cfg.Templates.Dir != "" {
		sources = append(sources, os.DirFS(cfg.Templates.Dir))
	}
	if _, err := templates.Load(cfg.templateOptions(), sources...); err != nil {
		return srv.UsageError(fmt.Errorf("templates: %w", err))
	}
	return nil
}
