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
	"slices"
	"strings"
	"time"

	"github.com/luminyra/bell/internal/adapter/persistence"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"
	"github.com/luminyra/ward/sdk/leavers"
)

// DeleteUsers looks for the users and machines of an app whom ward deleted
// without bell hearing of it, and with -yes deletes what bell keeps of them,
// as the event would have. args are what follows "bell user delete":
// APP [ID...] [-yes] and the flags of the configuration, and with one ID also
// -email and -phone, the addresses that were that user's.
func DeleteUsers(ctx context.Context, args []string, o Options, stdout io.Writer) (err error) {
	app, ids, yes, flags, err := leavers.Args(args)
	if err != nil {
		return srv.UsageError(fmt.Errorf("bell user delete: %w", err))
	}
	email, flags, err := cutFlag(flags, "email")
	if err != nil {
		return srv.UsageError(err)
	}
	phone, flags, err := cutFlag(flags, "phone")
	if err != nil {
		return srv.UsageError(err)
	}
	if email+phone != "" && len(ids) != 1 {
		return srv.UsageError(errors.New("bell user delete: name one ID with -email or -phone, that of the user whose address it was"))
	}
	out := o.Log
	if out == nil {
		out = os.Stderr
	}
	live, err := WatchConfig(flags, o.Lookup, out)
	if err != nil {
		return err
	}
	cfg := *live.Get()
	if !slices.Contains(cfg.AppIDs(), app) {
		return srv.UsageError(fmt.Errorf("bell serves no app %q: name one of apps[].id", app))
	}
	key := cfg.SecretKeys()[app]
	if key == "" {
		return srv.UsageError(fmt.Errorf("the app %q has no secret_key in the configuration, without which bell cannot ask ward who is still there: "+
			"set apps[].secret_key to one of the app's sk_ keys at ward, and ward.address, and run this again", app))
	}

	// The report is for the operator; the log keeps to what goes wrong.
	cfg.Log.Level = slog.LevelWarn
	logger := sl.New(out, cfg.Log, telemetry.LogMiddleware())
	slog.SetDefault(logger)
	c := ioc.New()
	Register(c, live, o, logger)
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		err = errors.Join(err, c.Close(ctx))
	}()
	store, err := c.Resolve[*persistence.Store]()
	if err != nil {
		return err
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

	user := func(id string) notifications.DeletedUser {
		return notifications.DeletedUser{App: app, ID: id, Email: email, Phone: phone, Time: time.Now()}
	}
	err = leavers.Sweep{
		Ward: cfg.Auth.ward(), App: app, Key: key, Client: client,
		IDs: ids, Yes: yes, Out: stdout,
		Known: func(ctx context.Context) ([]string, error) { return store.Users(ctx, app) },
		Describe: func(ctx context.Context, id string) (string, error) {
			kept, err := store.Kept(ctx, user(id))
			if err == nil && kept == (notifications.Erased{}) {
				err = leavers.ErrUnknown
			}
			return words(kept), err
		},
		Delete: func(ctx context.Context, id string) (string, error) {
			erased, err := service.EraseUser(ctx, user(id))
			return words(erased), err
		},
	}.Run(ctx)
	if errors.Is(err, leavers.ErrUsage) {
		return srv.UsageError(err)
	}
	return err
}

// cutFlag takes the flag name and its value out of args. The flags of the
// configuration are not parsed here, so that theirs may still be wrong.
func cutFlag(args []string, name string) (value string, rest []string, err error) {
	for i := 0; i < len(args); i++ {
		flag, v, inline := strings.Cut(args[i], "=")
		if flag != "-"+name && flag != "--"+name {
			rest = append(rest, args[i])
			continue
		}
		if !inline {
			if i++; i < len(args) {
				v = args[i]
			}
		}
		if v == "" || strings.HasPrefix(v, "-") {
			return "", nil, fmt.Errorf("bell user delete: -%s needs a value", name)
		}
		value = v
	}
	return value, rest, nil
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
