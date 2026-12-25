// Package live keeps the settings of every app in memory, ready to send with.
// The sending path reads nothing else: not the database, and not what an
// operator is changing.
//
// Each replica asks once a second whether the settings have changed, and then
// reads them all. When it cannot, it goes on with those that it has. A channel
// that cannot be opened, because its secrets were sealed with a key that is
// gone or because the settings are no good to this version of bell, keeps
// sending as it did before, while the others move on.
package live

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/luminyra/bell/event"
	"github.com/luminyra/bell/internal/adapter/channels"
	"github.com/luminyra/bell/internal/adapter/chat"
	"github.com/luminyra/bell/internal/adapter/providers"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/operators"
	"github.com/luminyra/bell/internal/application/settings"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/conf/stored"
	"github.com/luminyra/hail"
)

// Source is where the settings are, as *persistence.Store.
type Source interface {
	SettingsRevision(ctx context.Context) (int64, error)
	Everything(ctx context.Context) (settings.Everything, error)
}

// Opener opens channels, as *providers.Providers does.
type Opener interface {
	Open(c notify.Channel, values map[string]string) (providers.Opened, error)
	Describe(v settings.Version) settings.Summary
}

// Config is what a Settings needs.
type Config struct {
	Source  Source
	Secrets stored.Sealer
	Opener  Opener
	// ConsoleApp is the app that operators sign in to. What the database has for
	// it that would make it an app like others is not used: see
	// settings.Service.ConsoleApp.
	ConsoleApp string
	// Opened, when set, may change a channel that was opened, such as to a
	// fake of a test.
	Opened func(app string, c notify.Channel, o *providers.Opened)
	Logger *slog.Logger
}

// Settings are the settings in use. Its methods are safe for concurrent use.
type Settings struct {
	Config
	*stored.Follower[snapshot]
}

// snapshot is the settings as of a revision. It does not change.
type snapshot struct {
	apps map[string]*app
	ids  []string // of the apps that are on.
	keys map[string]settings.Key
}

type app struct {
	settings.App
	wardKey    string
	wardKeyErr error
	// known says that the settings of App can be used: they are as stored, or
	// with a Problem those from before.
	known    bool
	channels map[notify.Channel]*channel
	use      notifications.App
	senders  channels.App
}

// channel is a channel that is turned on.
type channel struct {
	version settings.Version // the one that opened is of.
	opened  providers.Opened
	usable  bool
	// problem is why the live version is not in use.
	problem error
	summary settings.Summary
}

// New returns settings without an app. Call Refresh before anything is sent,
// and Run while bell serves.
func New(cfg Config) *Settings {
	cfg.Logger = cmp.Or(cfg.Logger, slog.Default())
	s := &Settings{Config: cfg}
	s.Follower = &stored.Follower[snapshot]{Revision: cfg.Source.SettingsRevision, Logger: cfg.Logger,
		Load: func(ctx context.Context, old *snapshot) (*snapshot, error) {
			all, err := cfg.Source.Everything(ctx)
			if err != nil {
				return nil, err
			}
			if old == nil {
				old = &snapshot{}
			}
			next := s.next(ctx, old, all)
			cfg.Logger.InfoContext(ctx, "settings in use", slog.Any("apps", next.ids))
			return next, nil
		}}
	return s
}

// now returns the settings in use, those of no app before they were loaded.
func (s *Settings) now() *snapshot {
	if now := s.Get(); now != nil {
		return now
	}
	return &snapshot{}
}

// next returns the snapshot of all, with what of old has not changed.
func (s *Settings) next(ctx context.Context, old *snapshot, all settings.Everything) *snapshot {
	next := &snapshot{apps: map[string]*app{}, keys: map[string]settings.Key{}}
	for _, a := range all.Apps {
		x := &app{App: a, known: a.Problem == nil, channels: map[notify.Channel]*channel{}}
		if a.Problem != nil {
			s.keep(ctx, x, old.apps[a.ID])
		}
		s.openWardKey(ctx, x, old.apps[a.ID])
		next.apps[a.ID] = x
		if a.Enabled {
			next.ids = append(next.ids, a.ID)
		}
	}
	for _, k := range all.Keys {
		if k.App == s.ConsoleApp {
			// It was an app like others before console.app named it.
			s.Config.Logger.ErrorContext(ctx, "a key is not taken: operators sign in to its app, for which no backend may send; revoke it in the console", slog.String("app", k.App), slog.String("key", k.ID))
			continue
		}
		if a := next.apps[k.App]; a != nil && a.Enabled {
			next.keys[k.Digest] = k
		}
	}
	for _, c := range all.Channels {
		if c.App == s.ConsoleApp && c.Enabled && !operators.Uses(c.Channel.Channel) {
			s.Config.Logger.ErrorContext(ctx, "a channel is not used: operators sign in to its app, and are told of what waits for them by the inbox, email and push alone; delete it in the console", slog.String("app", c.App), slog.String("channel", string(c.Channel.Channel)))
			continue
		}
		if a := next.apps[c.App]; a != nil && a.Enabled && c.Enabled {
			var before *channel
			if o := old.apps[c.App]; o != nil {
				before = o.channels[c.Channel.Channel]
			}
			a.channels[c.Channel.Channel] = s.open(ctx, c.Version, before)
		}
	}
	for _, a := range next.apps {
		a.compose()
	}
	return next
}

// keep has a, whose settings cannot be used, go on with those of old. Without
// any, nothing of the app is sent until it is repaired: its limits are not
// known, nor which categories nobody can opt out of.
func (s *Settings) keep(ctx context.Context, a, old *app) {
	log := s.Config.Logger.With(slog.String("app", a.ID), slog.Any("error", a.Problem))
	if old == nil || !old.known {
		log.ErrorContext(ctx, "the settings of an app cannot be used; its notifications wait")
		return
	}
	a.known, a.DefaultLocale, a.Categories, a.Limits = true, old.DefaultLocale, old.Categories, old.Limits
	log.ErrorContext(ctx, "the settings of an app cannot be used; those from before stay in use")
}

func (s *Settings) openWardKey(ctx context.Context, a, old *app) {
	if a.WardKey == "" {
		return
	}
	if old != nil && old.WardKey == a.WardKey && old.wardKeyErr == nil {
		a.wardKey = old.wardKey
		return
	}
	key, err := a.OpenWardKey(s.Secrets)
	if err == nil && a.ID == s.ConsoleApp && !settings.ReadsOnly(key) {
		s.Config.Logger.ErrorContext(ctx, "an app's ward key is not used: operators sign in to the app, and the key does more than read; set a read-only one in the console", slog.String("app", a.ID))
		a.wardKeyErr = fmt.Errorf("app %s: its ward key does more than read", a.ID)
		return
	}
	if err == nil {
		a.wardKey = key
		return
	}
	s.Config.Logger.ErrorContext(ctx, "an app's ward key cannot be opened with the keys of [secrets]", slog.String("app", a.ID))
	if old != nil && old.wardKey != "" {
		a.wardKey = old.wardKey
		return
	}
	a.wardKeyErr = fmt.Errorf("app %s: its ward key: %w", a.ID, stored.ErrSealed)
}

// open opens a version of a channel's settings, or returns before if it is of
// the same one, or if this one cannot be opened.
func (s *Settings) open(ctx context.Context, v settings.Version, before *channel) *channel {
	if before != nil && before.problem == nil && same(before.version, v) {
		return before
	}
	values, err := v.Reveal(s.Secrets)
	var opened providers.Opened
	if err == nil {
		opened, err = s.Opener.Open(v.Channel, values)
	}
	if err == nil {
		if s.Opened != nil {
			s.Opened(v.App, v.Channel, &opened)
		}
		return &channel{version: v, opened: opened, usable: true, summary: s.Opener.Describe(v)}
	}
	log := s.Config.Logger.With(slog.String("app", v.App), slog.String("channel", string(v.Channel)), slog.Int("version", v.Number))
	if before != nil && before.usable {
		log.ErrorContext(ctx, "the settings of a channel cannot be used; those from before stay in use", slog.Int("in_use", before.version.Number), slog.Any("error", err))
		kept := *before
		kept.problem = err
		return &kept
	}
	log.ErrorContext(ctx, "the settings of a channel cannot be used; what goes through it waits", slog.Any("error", err))
	return &channel{version: v, problem: err, summary: s.Opener.Describe(v)}
}

func same(a, b settings.Version) bool {
	return a.Number == b.Number && a.Revision == b.Revision && b.Problem == nil && a.CreateTime.Equal(b.CreateTime) && a.Sealed == b.Sealed && maps.Equal(a.Plain, b.Plain)
}

// compose works out what the use cases and the senders are told of a.
func (a *app) compose() {
	a.use = notifications.App{DefaultLocale: a.DefaultLocale, Unusable: !a.known, NoInbox: true, Chats: map[notify.Channel]notifications.ChatApp{}}
	a.senders = channels.App{Chats: map[notify.Channel]chat.Sender{}, Unusable: map[notify.Channel]error{}}
	for c, x := range a.channels {
		if !x.usable {
			a.senders.Unusable[c] = notifications.ErrUnusable
		}
		switch c {
		case notify.Email:
			a.use.Email, a.senders.Mailer = true, x.opened.Mailer
		case notify.SMS:
			a.use.SMS, a.use.SMSCountries = true, x.summary.Countries
			a.senders.SMS = x.opened.SMS
		case notify.Push:
			a.use.Push, a.senders.Push, a.senders.PushTTL = true, x.opened.Push, x.opened.PushTTL
		case notify.Webhook:
			a.use.Webhook = true
		case notify.Inbox:
			a.use.NoInbox = false
		default:
			a.use.Chats[c] = x.opened.ChatApp
			if !x.usable {
				a.use.Chats[c] = notifications.ChatApp{People: x.summary.People, Groups: x.summary.Groups}
			}
			if x.opened.Chat != nil {
				a.senders.Chats[c] = x.opened.Chat
			}
		}
	}
}

// App returns what the use cases know of an app, and false for one that bell
// does not serve. One that is turned off has no channel.
func (s *Settings) App(id string) (notifications.App, bool) {
	a := s.now().apps[id]
	if a == nil {
		return notifications.App{}, false
	}
	return a.use, true
}

// Senders returns the providers of an app.
func (s *Settings) Senders(id string) channels.App {
	if a := s.now().apps[id]; a != nil {
		return a.senders
	}
	return channels.App{}
}

// Serves reports whether bell takes and sends notifications of an app now.
func (s *Settings) Serves(id string) bool {
	a := s.now().apps[id]
	return a != nil && a.Enabled
}

// Loaded reports whether the settings were read once. Until then, no app is
// known.
func (s *Settings) Loaded() bool { return s.Get() != nil }

// IDs lists the apps that Serves is true of.
func (s *Settings) IDs() []string { return slices.Clone(s.now().ids) }

// Key returns the app whose key has the digest, and whether it is one that may
// edit templates.
func (s *Settings) Key(digest string) (app string, admin, ok bool) {
	k, ok := s.now().keys[digest]
	return k.App, k.Admin, ok
}

// WardKey returns the key of an app at ward, empty for one that has none.
func (s *Settings) WardKey(id string) (string, error) {
	a := s.now().apps[id]
	if a == nil {
		return "", nil
	}
	return a.wardKey, a.wardKeyErr
}

// UserApps lists the apps whose users read their inbox by InboxService: those
// that Serves is true of, but for that of the operators, who read theirs by
// AdminService.
func (s *Settings) UserApps() []string {
	return slices.DeleteFunc(s.IDs(), func(id string) bool { return id == s.ConsoleApp })
}

// Limits returns the rate limits of an app.
func (s *Settings) Limits(id string) []settings.Limit {
	if a := s.now().apps[id]; a != nil {
		return a.Limits
	}
	return nil
}

// Base returns what the templates of an app start from.
func (s *Settings) Base(id string) templates.Base {
	if a := s.now().apps[id]; a != nil {
		return templates.Base{Locale: a.DefaultLocale, Categories: a.Categories}
	}
	return templates.Base{}
}

func (s *Settings) channel(id string, c notify.Channel) *channel {
	if a := s.now().apps[id]; a != nil {
		return a.channels[c]
	}
	return nil
}

// Endpoint returns where the webhooks of an app go. It is hail.ErrNoEndpoint
// for one that has none, whose webhooks are dropped, and another error while
// there is one that cannot be used, for which they wait.
func (s *Settings) Endpoint(_ context.Context, id string) (hail.Endpoint, error) {
	c := s.channel(id, notify.Webhook)
	switch {
	case c == nil:
		return hail.Endpoint{}, hail.ErrNoEndpoint
	case !c.usable || !s.now().apps[id].known:
		return hail.Endpoint{}, notifications.ErrUnusable
	}
	return *c.opened.Endpoint, nil
}

// Accepts reports whether the endpoint of an app takes events of type t, also
// while it cannot be used: they wait for it then.
func (s *Settings) Accepts(id, t string) bool {
	c := s.channel(id, notify.Webhook)
	switch {
	case c == nil:
		return false
	case c.usable:
		return c.opened.Endpoint.Accepts(t)
	}
	types := []string{string(event.Notification)}
	for x := range strings.SplitSeq(c.version.Plain["events"], ",") {
		if x = strings.TrimSpace(x); x != "" {
			types = append(types, x)
		}
	}
	return (&hail.Endpoint{Types: types}).Accepts(t)
}

// Callback returns the URL that the SMS provider of an app posts its reports
// to, and the token that signs them; false when it posts none.
func (s *Settings) Callback(id string) (url, token string, ok bool) {
	c := s.channel(id, notify.SMS)
	if c == nil || c.opened.CallbackURL == "" {
		return "", "", false
	}
	return c.opened.CallbackURL, c.opened.CallbackToken, true
}

// Pollers returns the SMS providers to ask for reports, by app.
func (s *Settings) Pollers() map[string]notifications.SMSPoller {
	out := map[string]notifications.SMSPoller{}
	for id, a := range s.now().apps {
		if c := a.channels[notify.SMS]; c != nil && c.opened.Poller != nil {
			out[id] = c.opened.Poller
		}
	}
	return out
}

// Problem says why the live version of a channel is not in use, and which one
// is in its place, 0 for none. It is nil for a channel that is off, and for
// one in order.
func (s *Settings) Problem(id string, c notify.Channel) (inUse int, err error) {
	x := s.channel(id, c)
	if x == nil || x.problem == nil {
		return 0, nil
	}
	if x.usable {
		inUse = x.version.Number
	}
	return inUse, x.problem
}

// InUse returns an app with the settings that are in use, which are those from
// before while the stored ones cannot be read. It is false when there are none,
// and the app's notifications wait.
func (s *Settings) InUse(id string) (settings.App, bool) {
	a := s.now().apps[id]
	if a == nil || !a.known {
		return settings.App{}, false
	}
	return a.App, true
}

// Trial opens a version of a channel's settings to send through it once, and
// returns an app that has it and no other. Its endpoint is that of a webhook.
func (s *Settings) Trial(v settings.Version) (notifications.App, channels.App, *hail.Endpoint, error) {
	values, err := v.Reveal(s.Secrets)
	if err != nil {
		return notifications.App{}, channels.App{}, nil, err
	}
	opened, err := s.Opener.Open(v.Channel, values)
	if err != nil {
		return notifications.App{}, channels.App{}, nil, err
	}
	if s.Opened != nil {
		s.Opened(v.App, v.Channel, &opened)
	}
	a := &app{ID: v.App, Enabled: true, channels: map[notify.Channel]*channel{
		v.Channel: {version: v, opened: opened, usable: true, summary: s.Opener.Describe(v)},
	}}
	a.known = true
	a.compose()
	return a.use, a.senders, opened.Endpoint, nil
}
