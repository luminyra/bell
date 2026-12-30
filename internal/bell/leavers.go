package bell

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/luminyra/bell/internal/adapter/live"
	"github.com/luminyra/bell/internal/adapter/persistence"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"
	"github.com/luminyra/ward/sdk/go/leavers"
)

// DeleteUsers looks for the users and machines of an app whom ward deleted
// without bell hearing of it, and with -yes deletes what bell keeps of them,
// as the event would have. args are what follows "bell user delete":
// APP [ID...] [-yes] and the flags of the configuration.
func DeleteUsers(ctx context.Context, args []string, o Options, stdout io.Writer) (err error) {
	app, ids, yes, flags, err := leavers.Args(args)
	if err != nil {
		return srv.UsageError(fmt.Errorf("bell user delete: %w", err))
	}
	out := o.Log
	if out == nil {
		out = os.Stderr
	}
	conf, err := WatchConfig(flags, o.Lookup, out)
	if err != nil {
		return err
	}
	cfg := *conf.Get()
	// The report is for the operator; the log keeps to what goes wrong.
	cfg.Log.Level = slog.LevelWarn
	logger := sl.New(out, cfg.Log, telemetry.LogMiddleware())
	slog.SetDefault(logger)
	c := ioc.New()
	Register(c, conf, o, logger)
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		err = errors.Join(err, c.Close(ctx))
	}()
	store, err := c.Resolve[*persistence.Store]()
	if err != nil {
		return err
	}
	use, err := c.Resolve[*live.Settings]()
	if err != nil {
		return err
	}
	if err := use.Refresh(ctx); err != nil {
		return err
	}
	if _, ok := use.App(app); !ok {
		return srv.UsageError(fmt.Errorf("bell serves no app %q: name one of those in its console", app))
	}
	key, err := use.WardKey(app)
	if err != nil {
		return err
	}
	if key == "" {
		return srv.UsageError(fmt.Errorf("the app %q has no ward key, without which bell cannot ask ward who is still there: "+
			"set one of the app's sk_ keys in the console, and run this again", app))
	}
	service, err := c.Resolve[*notifications.Service]()
	if err != nil {
		return err
	}
	place, err := c.Resolve[membership]()
	if err != nil {
		return err
	}
	var client *http.Client
	if place.identity != nil {
		client = place.identity.HTTPClient("ward")
	}

	err = leavers.Sweep{
		Ward: cfg.Auth.ward(), App: app, Key: key, Client: client,
		IDs: ids, Yes: yes, Out: stdout,
		Known: func(ctx context.Context) ([]string, error) { return store.Users(ctx, app) },
		Describe: func(ctx context.Context, id string) (string, error) {
			kept, err := store.Kept(ctx, app, id)
			if err == nil && kept == (notifications.Erased{}) {
				err = leavers.ErrUnknown
			}
			return words(kept), err
		},
		Delete: func(ctx context.Context, id string) (string, error) {
			erased, err := service.EraseUser(ctx, notifications.DeletedUser{App: app, ID: id})
			return words(erased), err
		},
	}.Run(ctx)
	if errors.Is(err, leavers.ErrUsage) {
		return srv.UsageError(err)
	}
	return err
}

const wellKnownKeys = "/.well-known/jwks.json"

// ward returns where ward serves HTTP: beside the keys at jwks_url, which is
// how bell reaches ward when the issuer is not reachable from it, else at the
// issuer.
func (a Auth) ward() string {
	if origin, ok := strings.CutSuffix(a.JWKSURL, wellKnownKeys); ok {
		return origin
	}
	return a.Issuer
}

// words says what is kept of a user, or was deleted.
func words(e notifications.Erased) string {
	var parts []string
	for _, p := range []struct {
		n         int64
		one, many string
	}{
		{e.Notifications, "notification", "notifications"}, {e.InboxItems, "inbox item", "inbox items"}, {e.Preferences, "set of preferences", "sets of preferences"},
		{e.Webhooks, "webhook", "webhooks"}, {e.Events, "event", "events"},
	} {
		switch {
		case p.n == 1:
			parts = append(parts, "1 "+p.one)
		case p.n > 1:
			parts = append(parts, fmt.Sprintf("%d %s", p.n, p.many))
		}
	}
	return cmp.Or(strings.Join(parts, ", "), "nothing")
}
