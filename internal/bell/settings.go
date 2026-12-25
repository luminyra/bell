package bell

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/luminyra/bell/internal/adapter/channels"
	"github.com/luminyra/bell/internal/adapter/chat"
	"github.com/luminyra/bell/internal/adapter/live"
	"github.com/luminyra/bell/internal/adapter/persistence"
	"github.com/luminyra/bell/internal/adapter/providers"
	"github.com/luminyra/bell/internal/adapter/ward"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/settings"
	"github.com/luminyra/cask"
	"github.com/luminyra/hail"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/resil"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/srv"
	"github.com/luminyra/wake"
	"github.com/luminyra/writ"
	"github.com/luminyra/writ/otelwrit"
)

// registerSettings adds what the apps and their channels need: the use cases
// that change them in the database, and the settings in use.
func registerSettings(c *ioc.Container) {
	c.Provide(func(c *ioc.Container) (*safe.Keyring, error) {
		cfg := c.Need[Config]()
		keys, err := cfg.keyring()
		if err != nil {
			return nil, srv.UsageError(err)
		}
		return keys, nil
	})
	c.Provide(func(c *ioc.Container) (*providers.Providers, error) {
		logger, store := c.Need[*slog.Logger](), c.Need[*resil.SQLCounterStore]()
		return providers.New(providers.Options{
			Allow: c.Need[Config]().Channels.AllowNetworks, Logger: logger,
			Pacer: func(name string, limit int, window time.Duration) (chat.Pacer, error) {
				return resil.NewSharedLimiter(store, "bell.chat."+name, resil.SharedLimiterConfig{Limit: limit, Window: window, OnStoreError: func(err error) {
					logger.Warn("rate limit counters unavailable; limiting each replica on its own", slog.Any("error", err))
				}})
			},
		})
	})
	c.Provide(func(c *ioc.Container) (*live.Settings, error) {
		o := c.Need[Options]()
		return live.New(live.Config{
			Source: c.Need[*persistence.Store](), Secrets: c.Need[*safe.Keyring](), Opener: c.Need[*providers.Providers](),
			ConsoleApp: c.Need[Config]().Console.App, Opened: o.Opened, Logger: c.Need[*slog.Logger](),
		}), nil
	})
	c.Provide(func(c *ioc.Container) (*ward.Profiles, error) {
		cfg := c.Need[Config]()
		p := &ward.Profiles{URL: cfg.Auth.ward(), Timeout: cfg.Ward.Timeout}
		if id := c.Need[membership]().identity; id != nil {
			p.Client = id.HTTPClient("ward")
		}
		return p, nil
	})
	c.Provide(func(c *ioc.Container) (*settings.Service, error) {
		cfg, logger := c.Need[Config](), c.Need[*slog.Logger]()
		return &settings.Service{
			Store: c.Need[*persistence.Store](), Secrets: c.Need[*safe.Keyring](), Providers: c.Need[*providers.Providers](),
			Ward: c.Need[*ward.Profiles](), NoWardKeys: cfg.Ward.Address == "", ConsoleApp: cfg.Console.App,
			Changed: c.Need[*live.Settings]().Changed,
			Layers:  []writ.Layer{otelwrit.Middleware(c.Need[*telemetry.Instruments]()), writ.Log(logger)},
			Commit:  writ.Transaction(c.Need[*cask.DB]()), Audit: c.Need[*wake.Recorder](), Logger: logger,
		}, nil
	})
}

// loadSettings seals again what an earlier key sealed, and reads the settings for the
// first time.
func loadSettings(ctx context.Context, store *persistence.Store, keys *safe.Keyring, use *live.Settings, logger *slog.Logger) error {
	sealed, lost, err := store.Reseal(ctx, keys)
	switch {
	case err != nil:
		return err
	case lost > 0:
		logger.ErrorContext(ctx, "stored secrets cannot be opened with the keys of [secrets]; put the key that sealed them in secrets.previous, or enter them again in the console",
			slog.Int("count", lost))
	}
	if lost == 0 {
		logger.InfoContext(ctx, "every stored secret is sealed with the current key")
	}
	if sealed > 0 {
		logger.InfoContext(ctx, "sealed the stored secrets with the current key", slog.Int("count", sealed))
	}
	return use.Refresh(ctx)
}

// trials sends one message through a channel, apart from what is in use.
type trials struct {
	live    *live.Settings
	devices channels.Devices
	post    *hail.Sender
	logger  *slog.Logger
}

// Trial implements console.Trials.
func (t trials) Trial(v settings.Version) (notifications.Senders, notifications.App, error) {
	use, app, endpoint, err := t.live.Trial(v)
	if err != nil {
		return nil, use, err
	}
	senders := &channels.Senders{Apps: channels.AppMap{v.App: app}, Devices: t.devices, Logger: t.logger}
	return trial{senders, endpoint, t.post}, use, nil
}

type trial struct {
	*channels.Senders
	endpoint *hail.Endpoint
	post     *hail.Sender
}

// Webhook posts e at once, whatever types the endpoint takes.
func (t trial) Webhook(ctx context.Context, _ string, e hail.Event) error {
	return t.post.Send(ctx, hail.Delivery{Event: e, Endpoint: *t.endpoint, Attempt: 1})
}

// poster returns what posts webhooks. It follows no redirect, and reaches only
// the networks that channels may call.
func poster(p *providers.Providers) *hail.Sender {
	client := p.HTTP()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &hail.Sender{UserAgent: "bell", Client: client}
}
