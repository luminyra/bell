package bell

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	adminv1 "github.com/luminyra/bell/api/gen/go/bell/admin/v1"
	bellv1 "github.com/luminyra/bell/api/gen/go/bell/v1"
	"github.com/luminyra/bell/event"
	"github.com/luminyra/bell/internal/adapter/channels"
	"github.com/luminyra/bell/internal/adapter/persistence/migrations"
	"github.com/luminyra/bell/internal/adapter/ward"
	"github.com/luminyra/bell/internal/application/catalog"
	"github.com/luminyra/bell/internal/application/console"
	"github.com/luminyra/bell/internal/application/notifications"
	cofferport "github.com/luminyra/bell/internal/port/coffer"
	"github.com/luminyra/bell/internal/port/hook"
	"github.com/luminyra/bell/internal/port/rpc"
	tillport "github.com/luminyra/bell/internal/port/till"
	wardport "github.com/luminyra/bell/internal/port/ward"
	"github.com/luminyra/cask"
	"github.com/luminyra/conf"
	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/hail"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/oteldove"
	"github.com/luminyra/obs/otelhail"
	"github.com/luminyra/obs/otelresil"
	"github.com/luminyra/obs/oteltrans"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/resil"
	"github.com/luminyra/srv"
	"github.com/luminyra/trans"
	"github.com/luminyra/trans/rest"
	"github.com/luminyra/trans/rpc/mw"
	wardsdk "github.com/luminyra/ward/sdk"
	"github.com/nats-io/nats.go/jetstream"
)

// Service is the assembled bell process. srv runs it: the internal
// listener first, so that bell answers /livez while it migrates; then the
// migrations, the relays, the webhook dispatcher, housekeeping and the API
// server. The container closes the resources after Run returns.
type Service struct {
	lifecycle *srv.App
	logger    *slog.Logger
}

// Watch reports a changed configuration as one that waits for a restart.
// Call Watch before Run.
func (s *Service) Watch(live *conf.Live[Config]) {
	live.OnError(func(err error) {
		if errors.Is(err, conf.ErrRestart) {
			s.logger.Warn("configuration change takes effect after a restart", slog.Any("error", err))
			return
		}
		s.logger.Error("configuration not reloaded; the previous one stays", slog.Any("error", err))
	})
	s.lifecycle.Add(srv.Worker("config", live.Run))
}

// Run serves until ctx ends, then shuts down gracefully.
func (s *Service) Run(ctx context.Context) error { return s.lifecycle.Run(ctx) }

func registerService(c *ioc.Container) {
	c.Provide(func(c *ioc.Container) (*Service, error) {
		cfg, logger, db := c.Need[Config](), c.Need[*slog.Logger](), c.Need[*cask.DB]()
		service := c.Need[*notifications.Service]()
		life := cfg.Lifecycle
		life.Logger = logger
		announcer := c.Need[membership]().announcer
		if announcer != nil && life.WithdrawTimeout == 0 {
			// The announcer withdraws the registration before the service
			// drains, within its own timeout.
			life.WithdrawTimeout = cmp.Or(cfg.Discovery.Announce.Timeout, 5*time.Second)
		}
		lifecycle, err := srv.New(life)
		if err != nil {
			return nil, srv.UsageError(err)
		}
		lifecycle.Check("postgres", db.Ping)
		s := &Service{lifecycle: lifecycle, logger: logger}

		addrs := map[string]func() net.Addr{}
		if !cfg.Internal.Disabled {
			routes := map[string]http.Handler{"GET /metrics": c.Need[*telemetry.Instruments]().PrometheusHandler()}
			if len(cfg.Ward.Texts.Secrets) > 0 {
				routes["POST "+cfg.Ward.Texts.Path] = wardTexts(cfg, service, logger)
			}
			if w := cfg.Ward.Webhook; w.Configured() {
				h, err := wardsdk.Webhook{
					Events: wardport.Deletions(service), Secrets: w.Secrets, AppSecrets: w.AppSecrets,
					Logger: logger.With(slog.String("source", "ward webhook")),
				}.Handler()
				if err != nil {
					return nil, srv.UsageError(fmt.Errorf("ward.webhook: %w", err))
				}
				routes["POST "+w.Path] = h
			}
			if h := twilioReports(cfg, service, logger); len(h.Apps) > 0 {
				routes["POST /hooks/sms/twilio/{app}"] = h
			}
			internal := lifecycle.InternalServer(cfg.Internal.Addr, routes)
			addrs["internal"] = internal.Addr
			lifecycle.Add(srv.Serve("internal", internal))
		}
		server, err := newServer(c, lifecycle)
		if err != nil {
			return nil, err
		}
		addrs["http"], addrs["grpc"] = server.HTTPAddr, server.GRPCAddr
		dispatcher, err := newDispatcher(c)
		if err != nil {
			return nil, err
		}
		lifecycle.Add(
			srv.Hook("migrations", func(ctx context.Context) error { return db.Migrate(ctx, migrations.FS) }, nil),
			srv.Serve("relay", newRelay(c)),
			srv.Serve("webhooks", dispatcher),
			srv.Worker("jobs", newJobs(c).run),
		)
		if !cfg.hearsDeletions() {
			logger.Warn("neither ward.events nor ward.webhook is set: bell keeps what it has of users that ward deletes")
		}
		if cfg.Events.Enabled {
			lifecycle.Add(srv.Serve("events", newEventRelay(c)))
		}
		if cfg.Till.Enabled {
			consumer, err := newTillConsumer(c)
			if err != nil {
				return nil, err
			}
			lifecycle.Add(srv.Serve("till", consumer))
		}
		if cfg.Coffer.Enabled {
			consumer, err := newCofferConsumer(c)
			if err != nil {
				return nil, err
			}
			lifecycle.Add(srv.Serve("coffer", consumer))
		}
		if cfg.Ward.Events.Enabled {
			consumer, err := newWardConsumer(c)
			if err != nil {
				return nil, err
			}
			lifecycle.Add(srv.Serve("ward", consumer))
		}
		lifecycle.Add(srv.Serve("server", server))
		if announcer != nil {
			// Last, so that the registration is withdrawn first.
			lifecycle.Add(srv.Serve("announce", announcer))
		}
		started := c.Need[Options]().Started
		lifecycle.Add(srv.Hook("started", func(context.Context) error {
			bound := map[string]net.Addr{}
			for name, addr := range addrs {
				if a := addr(); a != nil {
					bound[name] = a
					logger.Info("listening", slog.String("listener", name), slog.String("address", a.String()))
				}
			}
			logger.Info("serving", slog.Any("apps", cfg.AppIDs()))
			if started != nil {
				started(bound)
			}
			return nil
		}, nil))
		return s, nil
	})
}

func wardTexts(cfg Config, service *notifications.Service, logger *slog.Logger) http.Handler {
	h := &hook.WardTexts{Sender: service, Apps: cfg.AppIDs(), Logger: logger}
	for _, s := range cfg.Ward.Texts.Secrets {
		if secret, err := hail.ParseSecret(s); err == nil {
			h.Secrets = append(h.Secrets, secret)
		}
	}
	return h.Handler()
}

// twilioReports takes the status callbacks of the apps whose Twilio
// account has a status_callback.
func twilioReports(cfg Config, service *notifications.Service, logger *slog.Logger) *hook.TwilioReports {
	h := &hook.TwilioReports{Reporter: service, Apps: map[string]hook.TwilioApp{}, Logger: logger}
	for _, a := range cfg.Apps {
		if a.SMS != nil && a.SMS.Twilio != nil && a.SMS.Twilio.StatusCallback != "" {
			h.Apps[a.ID] = hook.TwilioApp{URL: a.SMS.Twilio.StatusCallback, AuthToken: a.SMS.Twilio.CallbackToken()}
		}
	}
	return h
}

// smsPollers are the SMS providers to ask about delivery reports: those of
// Alibaba Cloud and Tencent Cloud, and Twilio's without a status callback.
func smsPollers(cfg Config, senders *channels.Senders) map[string]notifications.SMSPoller {
	out := map[string]notifications.SMSPoller{}
	for _, a := range cfg.Apps {
		p, ok := senders.Apps[a.ID].SMS.(notifications.SMSPoller)
		if !ok || a.SMS != nil && a.SMS.Twilio != nil && a.SMS.Twilio.StatusCallback != "" {
			continue
		}
		out[a.ID] = p
	}
	return out
}

// newServer serves bell's API over gRPC and HTTP/JSON.
func newServer(c *ioc.Container, lifecycle *srv.App) (*rest.Server, error) {
	cfg, logger := c.Need[Config](), c.Need[*slog.Logger]()
	auth := rpc.NewAuth(cfg.AppIDs(), cfg.Keys(), cfg.AdminKeys(), c.Need[*wardsdk.Verifier]())
	id := c.Need[membership]().identity
	var operators *rpc.Operators
	var httpMiddleware []func(http.Handler) http.Handler
	crossOrigin := http.NewCrossOriginProtection()
	if k := cfg.Console; k.App != "" {
		operators = &rpc.Operators{Verifier: c.Need[consoleVerifier]().Verifier, AdminRoles: k.AdminRoles, ViewerRoles: k.ViewerRoles}
		if len(k.CORSOrigins) > 0 {
			httpMiddleware = append(httpMiddleware, consoleCORS(k.CORSOrigins))
		}
		for _, o := range k.CORSOrigins {
			if err := crossOrigin.AddTrustedOrigin(o); err != nil {
				return nil, srv.UsageError(fmt.Errorf("console.cors_origins: %w", err))
			}
		}
	}
	middleware := rpc.Middleware(auth, operators, logger)
	if id != nil {
		// The calling service, such as the gateway, by its certificate or
		// service token, apart from the app or user in authorization.
		middleware = append([]mw.Server{mw.Workload(id.Authenticate)}, middleware...)
		httpMiddleware = append(httpMiddleware, id.HTTP)
		lifecycle.Add(srv.Worker("identity", id.Run))
	}
	server := rest.NewServer(rest.ServerOptions{
		GRPCAddr: cfg.GRPC.Addr, HTTPAddr: cfg.HTTP.Addr, Logger: logger,
		GRPCTLS: id.ServerTLS(), TLSConfig: id.ServerTLS(), HTTPMiddleware: httpMiddleware,
		Middleware:      middleware,
		Gateway:         rest.Options{ForwardHeaders: rpc.ForwardHeaders, CrossOrigin: crossOrigin},
		Ready:           lifecycle.ReadyHandler(),
		Instrumentation: oteltrans.Instrumentation(c.Need[*telemetry.Instruments]()),
		TrustedProxies:  cfg.HTTP.TrustedProxies,
	})
	service := c.Need[*notifications.Service]()
	if err := bellv1.RegisterNotificationServiceTrans(server.Gateway(), &rpc.Notifications{Service: service, Auth: auth}); err != nil {
		return nil, err
	}
	if err := bellv1.RegisterTemplateServiceTrans(server.Gateway(), &rpc.Templates{Service: c.Need[*catalog.Service](), Auth: auth}); err != nil {
		return nil, err
	}
	if operators != nil {
		admin := &rpc.Admin{Console: c.Need[*console.Service](), Notifications: service, Catalog: c.Need[*catalog.Service]()}
		if err := adminv1.RegisterAdminServiceTrans(server.Gateway(), admin); err != nil {
			return nil, err
		}
	}
	err := bellv1.RegisterInboxServiceTrans(server.Gateway(), &rpc.Inbox{Service: service, Auth: auth})
	return server, err
}

// consoleCORS lets pages of origins call AdminService, and nothing else of
// bell's.
func consoleCORS(origins []string) func(http.Handler) http.Handler {
	cors := trans.CORS(trans.CORSConfig{
		AllowedOrigins: origins, AllowedMethods: []string{http.MethodGet, http.MethodPost, http.MethodPut},
		AllowedHeaders: []string{"Authorization", "Content-Type"}, MaxAge: time.Hour,
	})
	return func(next http.Handler) http.Handler {
		admin := cors(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/v1/admin/") {
				admin.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// newRelay plans and delivers what the work outbox holds, and ends what it
// gives up on.
func newRelay(c *ioc.Container) *outbox.Relay {
	cfg, service, box := c.Need[Config](), c.Need[*notifications.Service](), c.Need[workOutbox]()
	d := cfg.Delivery
	retry := c.Need[*otelresil.Metrics]().Retry("delivery", resil.Retry{Attempts: 1, Delay: d.RetryDelay, MaxDelay: d.MaxRetryDelay})
	return box.Relay(&notifications.Relay{Service: service}, outbox.RelayConfig{
		Interval: d.Interval, BatchSize: d.BatchSize, Concurrency: d.Concurrency, Retention: d.Retention,
		MaxAttempts: d.MaxAttempts, Retry: retry, DeadLetter: &notifications.DeadLetters{Service: service},
		Claimer: box.Claimer(), Logger: c.Need[*slog.Logger](),
	})
}

// newEventRelay publishes the committed events of the events outbox to NATS
// JetStream, each with the ID the outbox stamped as its message ID, which
// JetStream deduplicates on.
func newEventRelay(c *ioc.Container) *outbox.Relay {
	cfg, box := c.Need[Config](), c.Need[eventOutbox]()
	pub := dovenats.NewStreamPublisher(c.Need[jetstream.JetStream](), eventStream(cfg.Events))
	return box.Relay(pub, outbox.RelayConfig{
		Interval: cfg.Events.Interval, Concurrency: cfg.Events.Concurrency, Retention: cfg.Events.Retention,
		Retry:   c.Need[*otelresil.Metrics]().Retry("events", resil.Retry{Delay: 100 * time.Millisecond, MaxDelay: 30 * time.Second}),
		Claimer: box.Claimer(), Logger: c.Need[baseLogger]().Logger,
	})
}

// eventStream is the stream of the events, over every subject under the
// prefix, kept for MaxAge. It describes the one that bell creates: an
// existing stream is left as its owner configured it.
func eventStream(cfg Events) jetstream.StreamConfig {
	return jetstream.StreamConfig{
		Name: cfg.Stream, Description: "bell's events: inbox items, read marks and finished deliveries",
		Subjects: []string{cfg.SubjectPrefix + ".>"}, MaxAge: cfg.MaxAge, Storage: jetstream.FileStorage, Duplicates: 2 * time.Minute,
	}
}

// newTillConsumer words till's events as notices to its customers.
func newTillConsumer(c *ioc.Container) (*dove.Consumer, error) {
	cfg, logger := c.Need[Config](), c.Need[*slog.Logger]()
	t := cfg.Till
	return tillport.NewConsumer(c.Need[jetstream.JetStream](), tillport.Config{
		Stream: t.Stream, SubjectPrefix: t.SubjectPrefix, Group: t.Group, Concurrency: t.Concurrency,
		Middleware: []dove.Middleware{oteldove.Middleware(c.Need[*telemetry.Instruments]())},
	}, &tillport.Notices{Sender: c.Need[*notifications.Service](), Apps: cfg.AppIDs(), Events: t.Events, Logger: logger}, logger)
}

// newCofferConsumer words coffer's events as notices to those who may
// approve and to those whose agents asked.
func newCofferConsumer(c *ioc.Container) (*dove.Consumer, error) {
	cfg, logger := c.Need[Config](), c.Need[*slog.Logger]()
	k := cfg.Coffer
	return cofferport.NewConsumer(c.Need[jetstream.JetStream](), cofferport.Config{
		Stream: k.Stream, SubjectPrefix: k.SubjectPrefix, Group: k.Group, Concurrency: k.Concurrency,
		Middleware: []dove.Middleware{oteldove.Middleware(c.Need[*telemetry.Instruments]())},
	}, &cofferport.Notices{
		Service: c.Need[*notifications.Service](), Approvers: c.Need[*ward.Client](), Apps: cfg.AppIDs(), Logger: logger,
	}, logger)
}

// newWardConsumer deletes what bell keeps of the users that ward's events
// say are deleted.
func newWardConsumer(c *ioc.Container) (*dove.Consumer, error) {
	e := c.Need[Config]().Ward.Events
	return wardport.NewConsumer(c.Need[jetstream.JetStream](), wardport.Config{
		Stream: e.Stream, SubjectPrefix: e.SubjectPrefix, Group: e.Group,
		Middleware: []dove.Middleware{oteldove.Middleware(c.Need[*telemetry.Instruments]())},
	}, c.Need[*notifications.Service](), c.Need[*slog.Logger]())
}

// newDispatcher posts the queued webhooks to the apps' endpoints and records
// what came of those of the webhook channel.
func newDispatcher(c *ioc.Container) (*hail.Dispatcher, error) {
	cfg, logger, service := c.Need[Config](), c.Need[*slog.Logger](), c.Need[*notifications.Service]()
	ins := c.Need[*telemetry.Instruments]()
	endpoints := cfg.endpoints()
	var send hail.Handler
	if cfg.Webhooks.AllowPrivateNetworks {
		// The operator names the URLs; hail's default client refuses
		// internal addresses.
		base := http.DefaultTransport.(*http.Transport).Clone()
		base.MaxIdleConnsPerHost = hail.DefaultInFlight
		sender := &hail.Sender{UserAgent: "bell", Client: &http.Client{
			Transport:     base,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}}
		send = sender.Send
	} else {
		send = (&hail.Sender{UserAgent: "bell"}).Send
	}
	return hail.NewDispatcher(c.Need[*hail.Queue](), hail.ResolverFunc(func(_ context.Context, app string) (hail.Endpoint, error) {
		if ep, ok := endpoints[app]; ok {
			return ep, nil
		}
		return hail.Endpoint{}, hail.ErrNoEndpoint
	}), hail.DispatcherConfig{
		Lifetime: cfg.Webhooks.Lifetime, Timeout: cfg.Webhooks.Timeout, Logger: logger, Send: send,
		Middleware: []hail.Middleware{otelhail.Middleware(ins)}, Extract: otelhail.Extract(ins),
		OnOutcome: otelhail.OnOutcome(ins, func(ctx context.Context, o hail.Outcome) {
			if o.Event.Type != string(event.Notification) {
				return
			}
			var err error
			switch o.Result {
			case hail.Delivered:
				err = service.WebhookOutcome(ctx, o.Event.ID, true, "")
			case hail.Expired, hail.Discarded, hail.Filtered:
				cause := o.Result.String()
				if o.Err != nil {
					cause = o.Err.Error()
				}
				err = service.WebhookOutcome(ctx, o.Event.ID, false, cause)
			}
			if err != nil {
				logger.WarnContext(ctx, "webhook outcome not recorded", slog.String("delivery", o.Event.ID), slog.Any("error", err))
			}
		}),
	})
}
