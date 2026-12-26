// Package bell assembles and runs the bell process: its configuration, its
// adapters and the servers, relays and workers that srv runs.
package bell

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"os"
	"syscall"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/codec/toml"
	"github.com/luminyra/conf"
	"github.com/luminyra/conf/consul"
	discovery "github.com/luminyra/disc/consul"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/seal/workload"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"
)

// Config is what bell needs to start. The apps, their keys and their channels
// are in the database, where the console changes them. bell reads it at start; a change while
// it runs is logged and waits for the next start.
type Config struct {
	// Secrets are the keys that seal what bell keeps of others' secrets.
	Secrets safe.Config `toml:"secrets" env:"SECRETS" reload:"restart"`
	// Channels is what holds for the channels of every app. Their settings
	// are in the database.
	Channels Channels `toml:"channels" env:"CHANNELS" reload:"restart"`
	Auth     Auth     `toml:"auth" env:"AUTH" reload:"restart"`
	Ward     Ward     `toml:"ward" env:"WARD" reload:"restart"`
	// Console serves the API of bell's web console to its operators.
	Console  Console         `toml:"console" env:"CONSOLE" reload:"restart"`
	Database cask.PoolConfig `toml:"database" env:"DATABASE" reload:"restart"`
	Delivery Delivery        `toml:"delivery" env:"DELIVERY" reload:"restart"`
	Webhooks Webhooks        `toml:"webhooks" env:"WEBHOOKS" reload:"restart"`
	Events   Events          `toml:"events" env:"EVENTS" reload:"restart"`
	// Till words till's events as notices to its customers.
	Till Till `toml:"till" env:"TILL" reload:"restart"`
	// Coffer words coffer's events as notices to those who may approve, and
	// to those whose agents asked.
	Coffer Coffer `toml:"coffer" env:"COFFER" reload:"restart"`
	// Lark and Murmur tell operators of the reports that users make in them.
	Lark   Reported `toml:"lark" env:"LARK" reload:"restart"`
	Murmur Reported `toml:"murmur" env:"MURMUR" reload:"restart"`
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

// Scheme starts bell's sealed values: "benc1:<key ID>:<base64url>", the text
// form of seal/safe under bell's own label.
const Scheme = "benc1"

// keyring returns the keys that seal the secrets of channels and the apps'
// ward keys in the database: the current one seals, and it and the previous
// ones open.
func (c *Config) keyring() (*safe.Keyring, error) {
	ring, err := c.Secrets.Keyring()
	if err != nil {
		return nil, fmt.Errorf("secrets.%w", err)
	}
	return ring.WithScheme(Scheme), nil
}

// Channels is what holds for the channels of every app.
type Channels struct {
	// AllowNetworks are the internal networks that channels may call, such as
	// that of a mail server of one's own. bell refuses every other address
	// that is not public, since channels are set up in the console: whoever may
	// do that could otherwise have bell call what only bell can reach.
	AllowNetworks []netip.Prefix `toml:"allow_networks" env:"ALLOW_NETWORKS"`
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
	// discovery.enabled. Without it, apps have no ward key: bell looks no
	// users up, and sends mail, texts and push notifications only to the
	// addresses that Send names.
	Address string `toml:"address" env:"ADDRESS"`
	// Insecure calls ward without TLS, inside a private network only.
	Insecure bool          `toml:"insecure" env:"INSECURE"`
	Timeout  time.Duration `toml:"timeout" env:"TIMEOUT" default:"5s"`
	// Texts receives what ward posts to its sms.url, on the internal
	// listener.
	Texts WardTexts `toml:"texts" env:"TEXTS"`
	// Mail receives what ward posts to its mail.bell.url, on the internal
	// listener.
	Mail WardMail `toml:"mail" env:"MAIL"`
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
	// every app that bell serves.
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

// WardMail receives ward's mail, which ward words, and sends it through the
// mail server of one of the apps. The text of a mail with a link or a code is
// sealed with the key of Config.Secrets while it waits.
type WardMail struct {
	// Path is where ward posts: set ward's mail.bell.url to
	// http://<bell>:<internal port><path>.
	Path string `toml:"path" env:"PATH" default:"/hooks/ward/mail"`
	// Secrets are ward's mail.bell.secret, a whsec_ secret; the old and the
	// new one while it rotates. Empty turns the endpoint off.
	Secrets []string `toml:"secrets" env:"SECRETS" secret:"true"`
	// App is the ID of the app whose email, set up in the console, sends the
	// mail of every ward app, and under which it is recorded. While that
	// cannot be used, bell takes no mail and ward keeps it.
	App string `toml:"app" env:"APP"`
	// Alert says how much mail ward usually hands over at most.
	Alert WardMailAlert `toml:"alert" env:"ALERT"`
}

// WardMailAlert has bell log an error when ward hands over more than Limit
// mails within Window. They are sent all the same.
type WardMailAlert struct {
	// Limit of zero raises no alert.
	Limit  int           `toml:"limit" env:"LIMIT"`
	Window time.Duration `toml:"window" env:"WINDOW" default:"1h"`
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

// Reported reads from its JetStream stream, on bell's NATS, the reports that
// users make in a service, lark or murmur, and tells those who may settle them:
// the holders of Roles in the app of the console, which the consoles of both
// services sign in to as well. What they are told closes once it is settled.
type Reported struct {
	Enabled bool `toml:"enabled" env:"ENABLED"`
	// SubjectPrefix is the service's events.subject_prefix, and Stream its
	// events.stream. Empty takes its default.
	SubjectPrefix string `toml:"subject_prefix" env:"SUBJECT_PREFIX"`
	Stream        string `toml:"stream" env:"STREAM"`
	// Group names the durable consumer that bell's replicas share.
	Group string `toml:"group" env:"GROUP" default:"bell"`
	// Concurrency is how many events are handled at once.
	Concurrency int `toml:"concurrency" env:"CONCURRENCY" default:"2"`
	// Roles are the service's console.admin_roles, whose holders settle reports.
	// Empty takes its default, lark.admin or murmur.admin.
	Roles []string `toml:"roles" env:"ROLES"`
	// URL is the page of a report in a console, with {app} and {report} in the
	// place of the IDs. Empty puts no link in the notices.
	URL string `toml:"url" env:"URL"`
}

// Retention says how long records are kept.
type Retention struct {
	// Notifications are deleted with their deliveries after this long, and
	// the marks of the threads that were closed.
	Notifications time.Duration `toml:"notifications" env:"NOTIFICATIONS" default:"720h"`
	// WardMail is how long the records of ward's mail are kept, which tell
	// who changed a password or an address, and when.
	WardMail time.Duration `toml:"ward_mail" env:"WARD_MAIL" default:"168h"`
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

// relays returns the database connections that the relays may hold at once.
func (c *Config) relays() int {
	n := c.Delivery.Concurrency
	if c.Events.Enabled {
		n += c.Events.Concurrency
	}
	return n
}
