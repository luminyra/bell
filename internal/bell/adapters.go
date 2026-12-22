package bell

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // registers pgx
	"github.com/luminyra/beam"
	"github.com/luminyra/beam/apns"
	"github.com/luminyra/beam/fcm"
	"github.com/luminyra/beam/wns"
	"github.com/luminyra/bell/api/event"
	"github.com/luminyra/bell/internal/adapter/channels"
	"github.com/luminyra/bell/internal/adapter/chat"
	"github.com/luminyra/bell/internal/adapter/outbound"
	"github.com/luminyra/bell/internal/adapter/persistence"
	"github.com/luminyra/bell/internal/adapter/sms"
	"github.com/luminyra/bell/internal/adapter/templates"
	"github.com/luminyra/bell/internal/adapter/ward"
	"github.com/luminyra/bell/internal/application/catalog"
	"github.com/luminyra/bell/internal/application/console"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/cask"
	"github.com/luminyra/disc"
	discovery "github.com/luminyra/disc/consul"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/glot"
	"github.com/luminyra/hail"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/otelcask"
	"github.com/luminyra/obs/otelhail"
	"github.com/luminyra/obs/otelresil"
	"github.com/luminyra/obs/oteltrans"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/resil"
	"github.com/luminyra/seal/workload"
	"github.com/luminyra/srv"
	"github.com/luminyra/wake"
	wardsdk "github.com/luminyra/ward/sdk"
	"github.com/luminyra/writ"
	"github.com/luminyra/writ/otelwrit"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// The two outboxes: notifications to plan and deliveries to make, and the
// events for NATS.
type (
	workOutbox  struct{ *outbox.Outbox }
	eventOutbox struct{ *outbox.Outbox }
)

// natsConn is the NATS connection, which the container closes.
type natsConn struct{ *natsgo.Conn }

func (c natsConn) Close() error { c.Conn.Close(); return nil }

func registerAdapters(c *ioc.Container) {
	c.Provide(func(c *ioc.Container) (*telemetry.Instruments, error) {
		cfg, o := c.Need[Config](), c.Need[Options]()
		tc := cfg.Telemetry
		tc.Prometheus = tc.Prometheus || !cfg.Internal.Disabled
		ins, err := telemetry.Setup(context.Background(), tc, telemetry.WithService("bell", o.Version), telemetry.WithErrorLogger(c.Need[baseLogger]().Logger))
		if err != nil {
			return nil, fmt.Errorf("telemetry: %w", err)
		}
		return ins, nil
	})
	c.Provide(func(c *ioc.Container) (*otelresil.Metrics, error) {
		return otelresil.New(c.Need[*telemetry.Instruments]()), nil
	})
	c.Provide(func(c *ioc.Container) (*cask.DB, error) {
		db, err := cask.Open("pgx", c.Need[Config]().Database, cask.Config{Dialect: cask.Postgres, Hook: otelcask.Hook(c.Need[*telemetry.Instruments]())})
		if err != nil {
			return nil, fmt.Errorf("database: %w", err)
		}
		return db, nil
	})
	c.Provide(func(c *ioc.Container) (*persistence.Store, error) { return persistence.New(c.Need[*cask.DB]()), nil })
	c.Provide(func(c *ioc.Container) (workOutbox, error) {
		box, err := outbox.New(c.Need[*cask.DB]().Pool(), outbox.Config{Table: "bell_outbox", Dialect: outbox.Postgres})
		return workOutbox{box}, err
	})
	c.Provide(func(c *ioc.Container) (eventOutbox, error) {
		box, err := outbox.New(c.Need[*cask.DB]().Pool(), outbox.Config{Table: "bell_events", Dialect: outbox.Postgres})
		return eventOutbox{box}, err
	})
	c.Provide(func(c *ioc.Container) (*hail.Queue, error) {
		db := c.Need[*cask.DB]()
		return hail.NewQueue(db.Pool(), hail.QueueConfig{Table: "bell_webhooks", TxOf: db.TxOf, Inject: otelhail.Inject(c.Need[*telemetry.Instruments]())})
	})
	c.Provide(func(c *ioc.Container) (*resil.SQLCounterStore, error) {
		return resil.NewSQLCounterStore(c.Need[*cask.DB]().Pool(), "bell_limits")
	})
	c.Provide(func(c *ioc.Container) (*outbound.Limits, error) {
		logger := c.Need[*slog.Logger]()
		return outbound.NewLimits(c.Need[*resil.SQLCounterStore](), c.Need[Config]().Limits, func(err error) {
			logger.Warn("rate limit counters unavailable; limiting each replica on its own", slog.Any("error", err))
		})
	})
	c.Provide(func(c *ioc.Container) (*templates.Set, error) {
		cfg, logger := c.Need[Config](), c.Need[*slog.Logger]()
		opts := cfg.templateOptions()
		opts.OnMissing = func(m glot.Missing) { logger.Warn("text missing", slog.String("missing", m.String())) }
		var sources []fs.FS
		if cfg.Templates.Dir != "" {
			sources = append(sources, os.DirFS(cfg.Templates.Dir))
		}
		set, err := templates.Load(opts, sources...)
		if err != nil {
			return nil, srv.UsageError(fmt.Errorf("templates: %w", err))
		}
		return set, nil
	})
	c.Provide(func(c *ioc.Container) (membership, error) {
		cfg, logger := c.Need[Config](), c.Need[*slog.Logger]()
		d, a, err := discovery.Join(cfg.Discovery, "bell", nil, logger)
		if err != nil {
			return membership{}, srv.UsageError(fmt.Errorf("discovery: %w", err))
		}
		id, err := workload.New(cfg.Identity, "bell", logger)
		if err != nil {
			return membership{}, srv.UsageError(fmt.Errorf("identity: %w", err))
		}
		return membership{discoverer: d, announcer: a, identity: id}, nil
	})
	c.Provide(func(c *ioc.Container) (*ward.Client, error) {
		cfg, o := c.Need[Config](), c.Need[Options]()
		if o.Ward != nil {
			return ward.New(o.Ward, cfg.SecretKeys(), cfg.Ward.Timeout), nil
		}
		opts := oteltrans.Client(c.Need[*telemetry.Instruments](), oteltrans.ClientConfig{
			Name: "ward", Discoverer: c.Need[membership]().discoverer, Timeout: cfg.Ward.Timeout, Metrics: c.Need[*otelresil.Metrics](),
			Identity: c.Need[membership]().identity,
		})
		client, err := ward.Dial(wardsdk.ClientConfig{Address: cfg.Ward.Address, SecretKeys: cfg.SecretKeys(), Insecure: cfg.Ward.Insecure}, opts, cfg.Ward.Timeout)
		if err != nil {
			return nil, fmt.Errorf("ward: %w", err)
		}
		return client, nil
	})
	c.Provide(func(c *ioc.Container) (*wardsdk.Verifier, error) {
		cfg := c.Need[Config]()
		return newVerifier(c, cfg.AppIDs(), cfg.Auth.GatewaySecrets)
	})
	c.Provide(func(c *ioc.Container) (consoleVerifier, error) {
		v, err := newVerifier(c, []string{c.Need[Config]().Console.App}, nil)
		return consoleVerifier{v}, err
	})
	c.Provide(func(c *ioc.Container) (*wake.Recorder, error) {
		store, err := wake.NewSQL(c.Need[*cask.DB](), wake.SQLConfig{Table: "bell_audit"})
		if err != nil {
			return nil, fmt.Errorf("audit: %w", err)
		}
		return wake.New(store, wake.Options{})
	})
	c.Provide(func(c *ioc.Container) (*channels.Senders, error) {
		cfg, o, logger := c.Need[Config](), c.Need[Options](), c.Need[*slog.Logger]()
		store := c.Need[*resil.SQLCounterStore]()
		apps, err := providers(cfg, o, logger, func(name string, limit int, window time.Duration) (chat.Pacer, error) {
			return resil.NewSharedLimiter(store, "bell.chat."+name, resil.SharedLimiterConfig{Limit: limit, Window: window, OnStoreError: func(err error) {
				logger.Warn("rate limit counters unavailable; limiting each replica on its own", slog.Any("error", err))
			}})
		})
		if err != nil {
			return nil, err
		}
		return &channels.Senders{Apps: apps, Devices: c.Need[*ward.Client](), Queue: c.Need[*hail.Queue](), Logger: logger}, nil
	})
	c.Provide(func(c *ioc.Container) (natsConn, error) {
		nc, err := dovenats.Connect(c.Need[Config]().NATS, dovenats.ConnectOptions{Name: "bell", Logger: c.Need[*slog.Logger]()})
		if err != nil {
			return natsConn{}, fmt.Errorf("nats: %w", err)
		}
		return natsConn{nc}, nil
	})
	c.Provide(func(c *ioc.Container) (jetstream.JetStream, error) {
		js, err := jetstream.New(c.Need[natsConn]().Conn)
		if err != nil {
			return nil, fmt.Errorf("nats: %w", err)
		}
		return js, nil
	})
	c.Provide(func(c *ioc.Container) (*outbound.Events, error) {
		cfg := c.Need[Config]()
		endpoints := cfg.endpoints()
		return &outbound.Events{
			Prefix: cfg.Events.SubjectPrefix, Queue: c.Need[*hail.Queue](),
			Accepts: func(app string, t event.Type) bool {
				ep, ok := endpoints[app]
				return ok && ep.Accepts(string(t))
			},
		}, nil
	})
	c.Provide(func(c *ioc.Container) (*catalog.Service, error) {
		db, logger := c.Need[*cask.DB](), c.Need[*slog.Logger]()
		return &catalog.Service{
			Store:  c.Need[*persistence.Store](),
			Files:  c.Need[*templates.Set](),
			Layers: []writ.Layer{otelwrit.Middleware(c.Need[*telemetry.Instruments]()), writ.Log(logger)},
			Commit: writ.Transaction(db),
			Audit:  c.Need[*wake.Recorder](),
			Logger: logger,
		}, nil
	})
	c.Provide(func(c *ioc.Container) (*console.Service, error) {
		cfg, logger := c.Need[Config](), c.Need[*slog.Logger]()
		return &console.Service{
			Store: c.Need[*persistence.Store](), Apps: cfg.consoleApps(c.Need[Options]()),
			Catalog: c.Need[*catalog.Service](), Notifications: c.Need[*notifications.Service](), Audit: c.Need[*wake.Recorder](),
			Layers: []writ.Layer{otelwrit.Middleware(c.Need[*telemetry.Instruments]()), writ.Log(logger)},
			Commit: writ.Transaction(c.Need[*cask.DB]()), Logger: logger,
		}, nil
	})
	c.Provide(func(c *ioc.Container) (*notifications.Service, error) {
		cfg, db, o, logger := c.Need[Config](), c.Need[*cask.DB](), c.Need[Options](), c.Need[*slog.Logger]()
		var events *outbox.Outbox
		if cfg.Events.Enabled {
			events = c.Need[eventOutbox]().Outbox
		}
		return &notifications.Service{
			Store:     c.Need[*persistence.Store](),
			Directory: c.Need[*ward.Client](),
			Senders:   c.Need[*channels.Senders](),
			Templates: c.Need[*catalog.Service](),
			Limits:    c.Need[*outbound.Limits](),
			Apps:      cfg.apps(o),
			Layers:    []writ.Layer{otelwrit.Middleware(c.Need[*telemetry.Instruments]()), writ.Log(logger)},
			Commit:    c.Need[*outbound.Events]().Commit(db, c.Need[workOutbox]().Outbox, events),
			Audit:     c.Need[*wake.Recorder](),
			Logger:    logger,
		}, nil
	})
}

// consoleVerifier checks the access tokens of the console's app.
type consoleVerifier struct{ *wardsdk.Verifier }

// newVerifier checks ward's access tokens of apps and, with secrets, the
// identity headers that a gateway signed.
func newVerifier(c *ioc.Container, apps, secrets []string) (*wardsdk.Verifier, error) {
	cfg := c.Need[Config]()
	jwks := cfg.Auth.JWKS
	if id := c.Need[membership]().identity; id != nil {
		// ward's keys come from ward itself, over mutual TLS.
		jwks.Client = id.HTTPClient("ward")
	}
	v, err := wardsdk.NewVerifier(wardsdk.VerifierConfig{
		Issuer: cfg.Auth.Issuer, Apps: apps, JWKSURL: cfg.Auth.JWKSURL, JWKS: jwks, Leeway: cfg.Auth.Leeway, GatewaySecrets: secrets,
	})
	if err != nil {
		return nil, srv.UsageError(fmt.Errorf("auth: %w", err))
	}
	return v, nil
}

// providers makes each app's mailer, SMS provider, push services and chat
// platforms, or takes those of o. pacer keeps to the platforms' rate limits.
func providers(cfg Config, o Options, logger *slog.Logger, pacer func(string, int, time.Duration) (chat.Pacer, error)) (map[string]channels.App, error) {
	out := map[string]channels.App{}
	for _, a := range cfg.Apps {
		app := channels.App{PushTTL: a.Push.TTL, Chats: map[notify.Channel]chat.Sender{}}
		for _, x := range a.chats() {
			sender, err := x.open(chat.Options{Pacer: pacer})
			if err != nil {
				return nil, fmt.Errorf("app %s: %s: %w", a.ID, x.channel, err)
			}
			app.Chats[x.channel] = sender
		}
		switch {
		case o.Mailers[a.ID] != nil:
			app.Mailer = o.Mailers[a.ID]
		case a.Email != nil:
			mailer, err := smtp.New(a.Email.SMTP(), logger.With(slog.String("app", a.ID)))
			if err != nil {
				return nil, fmt.Errorf("app %s: email: %w", a.ID, err)
			}
			app.Mailer = mailer
		}
		switch {
		case o.SMS[a.ID] != nil:
			app.SMS = o.SMS[a.ID]
		case a.SMS != nil:
			sender, err := sms.New(*a.SMS, nil)
			if err != nil {
				return nil, fmt.Errorf("app %s: sms: %w", a.ID, err)
			}
			app.SMS = sender
		}
		switch {
		case o.Push[a.ID] != nil:
			app.Push = o.Push[a.ID]
		case a.Push.configured():
			router, err := pushRouter(a)
			if err != nil {
				return nil, err
			}
			app.Push = router
		}
		out[a.ID] = app
	}
	return out, nil
}

// pushRouter returns a beam router of the app's push services.
func pushRouter(a App) (*beam.Router, error) {
	senders := map[string]beam.Sender{}
	if c := a.Push.APNs; c != nil {
		s, err := apns.New(*c)
		if err != nil {
			return nil, fmt.Errorf("app %s: apns: %w", a.ID, err)
		}
		senders["apns"] = s
	}
	if c := a.Push.APNsSandbox; c != nil {
		sandbox := *c
		sandbox.Development = true
		s, err := apns.New(sandbox)
		if err != nil {
			return nil, fmt.Errorf("app %s: apns_sandbox: %w", a.ID, err)
		}
		senders["apns_sandbox"] = s
	}
	if c := a.Push.FCM; c != nil {
		s, err := fcm.New(*c)
		if err != nil {
			return nil, fmt.Errorf("app %s: fcm: %w", a.ID, err)
		}
		senders["fcm"] = s
	}
	if c := a.Push.WNS; c != nil {
		s, err := wns.New(*c)
		if err != nil {
			return nil, fmt.Errorf("app %s: wns: %w", a.ID, err)
		}
		senders["wns"] = s
	}
	return &beam.Router{Senders: senders}, nil
}

// membership is bell's place among the services: the discoverer of the
// disc:/// addresses it calls, and the announcer of its own, each nil
// without discovery, and its identity, nil without one.
type membership struct {
	discoverer disc.Discoverer
	announcer  *disc.Announcer
	identity   *workload.Identity
}
