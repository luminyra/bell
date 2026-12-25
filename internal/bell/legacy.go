package bell

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/beam/platforms"
	"github.com/luminyra/bell/internal/adapter/chat"
	"github.com/luminyra/bell/internal/adapter/persistence"
	"github.com/luminyra/bell/internal/adapter/persistence/migrations"
	"github.com/luminyra/bell/internal/adapter/providers"
	"github.com/luminyra/bell/internal/adapter/sms"
	"github.com/luminyra/bell/internal/application/catalog"
	"github.com/luminyra/bell/internal/application/settings"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/cask"
	"github.com/luminyra/codec/toml"
	"github.com/luminyra/conf/stored"
	"github.com/luminyra/errs"
	"github.com/luminyra/glot"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"
	"github.com/luminyra/wake"
)

// What a configuration file held before the apps, their channels and their
// templates moved to the database. Only bell import reads it.

type legacyConfig struct {
	Apps      []legacyApp     `toml:"apps"`
	Templates legacyTemplates `toml:"templates"`
	Limits    []legacyLimit   `toml:"limits"`
}

type legacyApp struct {
	ID            string           `toml:"id"`
	Name          string           `toml:"name"`
	Keys          []string         `toml:"keys"`
	AdminKeys     []string         `toml:"admin_keys"`
	SecretKey     string           `toml:"secret_key"`
	DefaultLocale string           `toml:"default_locale"`
	Email         *providers.Email `toml:"email"`
	SMS           *sms.Config      `toml:"sms"`
	SMSCountries  []string         `toml:"sms_countries"`
	Push          legacyPush       `toml:"push"`
	Webhook       *legacyWebhook   `toml:"webhook"`
	WeCom         *legacyWeCom     `toml:"wecom"`
	DingTalk      *legacyDingTalk  `toml:"dingtalk"`
	Feishu        *legacyFeishu    `toml:"feishu"`
	WeChat        *legacyWeChat    `toml:"wechat"`
}

type legacyPush struct {
	platforms.Config
	TTL time.Duration `toml:"ttl"`
}

type legacyWebhook struct {
	Enabled bool     `toml:"enabled"`
	URL     string   `toml:"url"`
	Secrets []string `toml:"secrets"`
	Events  []string `toml:"events"`
}

type (
	legacyWeCom struct {
		Enabled bool `toml:"enabled"`
		chat.WeComConfig
	}
	legacyDingTalk struct {
		Enabled bool `toml:"enabled"`
		chat.DingTalkConfig
	}
	legacyFeishu struct {
		Enabled bool `toml:"enabled"`
		chat.FeishuConfig
	}
	legacyWeChat struct {
		Enabled bool `toml:"enabled"`
		chat.WeChatConfig
	}
)

type legacyTemplates struct {
	Dir           string               `toml:"dir"`
	DefaultLocale string               `toml:"default_locale"`
	Categories    []templates.Category `toml:"categories"`
	List          []templates.Template `toml:"list"`
}

type legacyLimit struct {
	Channel notify.Channel `toml:"channel"`
	Per     string         `toml:"per"`
	Limit   int            `toml:"limit"`
	Window  time.Duration  `toml:"window"`
}

// movedKeys are the tables that bell import reads.
var movedKeys = []string{"apps", "templates", "limits"}

// readLegacy reads what moved out of a configuration file, whose other
// settings are none of its business. private says that the file let webhooks
// reach internal networks.
func readLegacy(path string) (cfg legacyConfig, private bool, err error) {
	data, err := os.ReadFile(path) //nolint:gosec // the operator names the file.
	if err != nil {
		return cfg, false, err
	}
	var all map[string]any
	if err := toml.Unmarshal(data, &all); err != nil {
		return cfg, false, fmt.Errorf("%s: %w", path, err)
	}
	if w, ok := all["webhooks"].(map[string]any); ok {
		private, _ = w["allow_private_networks"].(bool)
	}
	maps.DeleteFunc(all, func(key string, _ any) bool { return !slices.Contains(movedKeys, key) })
	if data, err = toml.Marshal(all); err != nil {
		return cfg, false, fmt.Errorf("%s: %w", path, err)
	}
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return cfg, false, fmt.Errorf("%s: %w", path, err)
	}
	if len(cfg.Apps) == 0 {
		return cfg, false, fmt.Errorf("%s has no [[apps]]: there is nothing to import", path)
	}
	return cfg, private, nil
}

// movedApp is an app as it goes into the database.
type movedApp struct {
	settings.App
	name      string
	wardKey   string
	keys      []movedKey
	channels  []movedChannel
	templates map[string]templates.Definition
	notes     []string
}

type movedKey struct {
	name, secret string
	admin        bool
}

type movedChannel struct {
	channel        notify.Channel
	enabled        bool
	plain, secrets map[string]string
}

// move turns the old configuration into what the database holds. Every problem
// is reported, without a secret.
func (c legacyConfig) move(p *providers.Providers, dir string) ([]movedApp, error) {
	fallback := cmp.Or(c.Templates.DefaultLocale, settings.FallbackLocale)
	texts, problems := c.definitions(cmp.Or(dir, c.Templates.Dir), fallback)
	problem := func(format string, args ...any) { problems = append(problems, fmt.Errorf(format, args...)) }
	var limits []settings.Limit
	for i, l := range c.Limits {
		x := settings.Limit(l)
		if err := x.Validate(); err != nil {
			problem("limits[%d]: %s", i, public(err))
		}
		limits = append(limits, x)
	}
	seen, used := map[string]bool{}, map[string]bool{}
	var out []movedApp
	for i, a := range c.Apps {
		at := fmt.Sprintf("apps[%d]", i)
		locale, ok := glot.Canonical(cmp.Or(a.DefaultLocale, fallback))
		if !ok {
			problem("%s.default_locale: is no language", at)
		}
		if err := (settings.CreateApp{App: a.ID}).Validate(); err != nil {
			problem("%s.id: %s", at, public(err))
		}
		if seen[a.ID] {
			problem("%s.id: is listed twice", at)
		}
		seen[a.ID] = true
		x := movedApp{
			ID: a.ID, Enabled: true, DefaultLocale: locale, Categories: c.Templates.Categories, Limits: limits,
			name: a.Name, wardKey: a.SecretKey, templates: texts,
		}
		if err := (settings.SetWardKey{App: a.ID, Key: a.SecretKey}).Validate(); err != nil {
			problem("%s.secret_key: %s", at, public(err))
		}
		for _, list := range []struct {
			name  string
			keys  []string
			admin bool
		}{{"keys", a.Keys, false}, {"admin_keys", a.AdminKeys, true}} {
			for j, k := range list.keys {
				if !strings.HasPrefix(k, settings.KeyPrefix+"_") || len(k) < 35 {
					problem("%s.%s[%d]: must start with bk_ and be at least 35 characters long", at, list.name, j)
				}
				if used[k] {
					problem("%s.%s[%d]: is used twice", at, list.name, j)
				}
				used[k] = true
				x.keys = append(x.keys, movedKey{name: fmt.Sprintf("%s[%d]", list.name, j), secret: k, admin: list.admin})
			}
		}
		if len(x.keys) > settings.MaxKeys {
			problem("%s: has more than %d keys", at, settings.MaxKeys)
		}
		if err := (settings.UpdateApp{App: a.ID, Categories: x.Categories}).Validate(); err != nil {
			problem("templates.categories: %s", public(err))
		}
		channels, err := a.channels()
		if err != nil {
			problem("%s: %w", at, err)
		}
		for _, ch := range channels {
			values := maps.Clone(ch.plain)
			maps.Copy(values, ch.secrets)
			err := p.Check(ch.channel, values)
			switch {
			case err == nil:
				x.channels = append(x.channels, ch)
			case ch.enabled:
				problem("%s.%s: %s", at, ch.channel, public(err))
			default:
				x.notes = append(x.notes, fmt.Sprintf("%s was not enabled and is incomplete, so it is left out: %s", ch.channel, public(err)))
			}
		}
		out = append(out, x)
	}
	return out, errors.Join(problems...)
}

// public returns the message of err for people, with the setting it is about.
func public(err error) string {
	message, ok := errs.Public.Outer(err)
	if !ok {
		return err.Error()
	}
	if field, ok := notify.Field.Outer(err); ok && field != "settings" {
		return field + ": " + message
	}
	return message
}

// channels returns the channels that a has settings of.
func (a legacyApp) channels() ([]movedChannel, error) {
	var out []movedChannel
	add := func(c notify.Channel, enabled bool, cfg any) {
		plain, secrets := stored.Flatten(cfg)
		out = append(out, movedChannel{channel: c, enabled: enabled, plain: plain, secrets: secrets})
	}
	if a.Email != nil {
		add(notify.Email, true, *a.Email)
	}
	if a.SMS != nil {
		add(notify.SMS, true, providers.SMS{Config: *a.SMS, Countries: a.SMSCountries})
	}
	if a.Push.Configured() {
		add(notify.Push, true, providers.Push{Config: a.Push.Config, TTL: a.Push.TTL})
	}
	if w := a.Webhook; w != nil && !reflect.ValueOf(*w).IsZero() {
		if len(w.Secrets) > 2 {
			return nil, errors.New("webhook.secrets: has more than two, the current one and the one before; remove those no longer used")
		}
		hook := providers.Webhook{URL: w.URL, Events: w.Events}
		for i, s := range w.Secrets {
			if i == 0 {
				hook.Secret = s
			} else {
				hook.PreviousSecret = s
			}
		}
		add(notify.Webhook, w.Enabled, hook)
	}
	if w := a.WeCom; w != nil && !reflect.ValueOf(w.WeComConfig).IsZero() {
		add(notify.WeCom, w.Enabled, w.WeComConfig)
	}
	if d := a.DingTalk; d != nil && !reflect.ValueOf(d.DingTalkConfig).IsZero() {
		add(notify.DingTalk, d.Enabled, d.DingTalkConfig)
	}
	if f := a.Feishu; f != nil && !reflect.ValueOf(f.FeishuConfig).IsZero() {
		add(notify.Feishu, f.Enabled, f.FeishuConfig)
	}
	if w := a.WeChat; w != nil && !reflect.ValueOf(w.WeChatConfig).IsZero() {
		add(notify.WeChat, w.Enabled, w.WeChatConfig)
	}
	return out, nil
}

// definitions returns the templates of the configuration, and the built-in
// ones whose texts, channels or category it changed.
func (c legacyConfig) definitions(dir, fallback string) (map[string]templates.Definition, []error) {
	var sources []fs.FS
	if dir != "" {
		if _, err := os.Stat(dir); err != nil {
			return nil, []error{fmt.Errorf("templates.dir: %w; name it as it is here with -templates", err)}
		}
		sources = append(sources, os.DirFS(dir))
	}
	quiet := func(glot.Missing) {}
	old, err := templates.Load(templates.Options{Default: fallback, Templates: c.Templates.List, Categories: c.Templates.Categories, OnMissing: quiet}, sources...)
	if err != nil {
		return nil, []error{fmt.Errorf("templates: %w", err)}
	}
	builtin, err := templates.Load(templates.Options{OnMissing: quiet})
	if err != nil {
		return nil, []error{err}
	}
	var problems []error
	out, own := old.Definitions(), builtin.Definitions()
	for name, d := range out {
		if b, ok := own[name]; ok && reflect.DeepEqual(b, d) {
			delete(out, name)
			continue
		}
		if plurals := old.Plurals(name); len(plurals) > 0 {
			problems = append(problems, fmt.Errorf("templates: %s has plural forms, which the database cannot hold: %s; word it without them first", name, strings.Join(plurals, ", ")))
		}
	}
	return out, problems
}

// describe says what is moved, without a secret.
func (a movedApp) describe(out io.Writer) {
	_, _ = fmt.Fprintf(out, "app %s\n  language    %s\n", a.ID, a.DefaultLocale)
	if a.name != "" && a.name != a.ID {
		_, _ = fmt.Fprintf(out, "  name        %q is left out: bell shows what ward calls the app\n", a.name)
	}
	admin := 0
	for _, k := range a.keys {
		if k.admin {
			admin++
		}
	}
	_, _ = fmt.Fprintf(out, "  keys        %d, and %d that may edit templates\n", len(a.keys)-admin, admin)
	_, _ = fmt.Fprintf(out, "  ward key    %s\n", map[bool]string{true: "yes", false: "none"}[a.wardKey != ""])
	names := []string{"inbox (on)"}
	for _, c := range a.channels {
		names = append(names, fmt.Sprintf("%s (%s)", c.channel, map[bool]string{true: "on", false: "off"}[c.enabled]))
	}
	_, _ = fmt.Fprintf(out, "  channels    %s\n", strings.Join(names, ", "))
	_, _ = fmt.Fprintf(out, "  limits      %d\n  categories  %d\n", len(a.Limits), len(a.Categories))
	_, _ = fmt.Fprintf(out, "  templates   %s\n", cmp.Or(strings.Join(slices.Sorted(maps.Keys(a.templates)), ", "), "none"))
	for _, n := range a.notes {
		_, _ = fmt.Fprintf(out, "  note        %s\n", n)
	}
}

const importUsage = "usage: bell import OLD.toml [-yes] [-templates DIR] [-config bell.toml]"

// Import moves the apps, channels, limits and templates of an old
// configuration file into the database that the new one names, once. Without
// -yes it says what it would move and writes nothing. args are what follows
// "bell import".
func Import(ctx context.Context, args []string, o Options, stdout io.Writer) (err error) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return srv.UsageError(errors.New(importUsage))
	}
	path, dir, yes, rest := args[0], "", false, []string(nil)
	for args = args[1:]; len(args) > 0; args = args[1:] {
		switch name, value, given := strings.Cut(strings.TrimPrefix(args[0], "-"), "="); {
		case args[0] == "-yes" || args[0] == "--yes":
			yes = true
		case name == "-templates" || name == "templates":
			if !given {
				if len(args) < 2 {
					return srv.UsageError(errors.New(importUsage))
				}
				args = args[1:]
				value = args[0]
			}
			dir = value
		default:
			rest = append(rest, args[0])
		}
	}
	old, private, err := readLegacy(path)
	if err != nil {
		return srv.UsageError(fmt.Errorf("bell import: %w", err))
	}
	out := o.Log
	if out == nil {
		out = os.Stderr
	}
	live, err := WatchConfig(rest, o.Lookup, out)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return fmt.Errorf("bell import: the new configuration, without [[apps]], [templates] and [[limits]] and with [secrets]: %w", err)
	}
	cfg := *live.Get()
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
	known, err := c.Resolve[*providers.Providers]()
	if err != nil {
		return err
	}
	apps, err := old.move(known, dir)
	if err != nil {
		return srv.UsageError(fmt.Errorf("bell import: %w", err))
	}
	for _, a := range apps {
		if a.ID == cfg.Console.App {
			return srv.UsageError(fmt.Errorf("bell import: %s is console.app, for which no backend sends: take it out of the file, and add it in the console", a.ID))
		}
		if a.wardKey != "" && cfg.Ward.Address == "" {
			return srv.UsageError(fmt.Errorf("bell import: %s has a secret_key, for which the new configuration needs ward.address", a.ID))
		}
		a.describe(stdout)
	}
	if private {
		_, _ = fmt.Fprintln(stdout, "note: webhooks.allow_private_networks is gone; list the networks that channels may call in channels.allow_networks")
	}
	store, err := c.Resolve[*persistence.Store]()
	if err != nil {
		return err
	}
	if !yes {
		have, err := store.Apps(ctx)
		if err != nil {
			return fmt.Errorf("bell import: read the apps in the database, which must have this version's tables: %w", err)
		}
		if err := absent(have, apps); err != nil {
			return err
		}
		_, _ = fmt.Fprintln(stdout, "nothing was written; run this again with -yes to import")
		return nil
	}
	db, err := c.Resolve[*cask.DB]()
	if err != nil {
		return err
	}
	if err := db.Migrate(ctx, migrations.FS); err != nil {
		return err
	}
	service, err := c.Resolve[*settings.Service]()
	if err != nil {
		return err
	}
	audit, err := c.Resolve[*wake.Recorder]()
	if err != nil {
		return err
	}
	builtin, err := c.Resolve[*templates.Set]()
	if err != nil {
		return err
	}
	base := templates.Base{Locale: cmp.Or(old.Templates.DefaultLocale, settings.FallbackLocale), Categories: old.Templates.Categories}
	words := &catalog.Service{Store: store, Builtin: builtin, Base: func(string) templates.Base { return base }, Audit: audit, Logger: logger}
	ctx = wake.WithOrigin(ctx, wake.Origin{Actor: wake.SystemActor("import")})
	if err := db.Tx(ctx, func(ctx context.Context) error {
		have, err := store.Apps(ctx)
		if err == nil {
			err = absent(have, apps)
		}
		for _, a := range apps {
			if err == nil {
				err = a.store(ctx, store, service, words)
			}
		}
		return err
	}); err != nil {
		return fmt.Errorf("bell import: nothing was written: %w", err)
	}
	_, _ = fmt.Fprintf(stdout, "imported %d apps\n", len(apps))
	return nil
}

func absent(have []settings.App, apps []movedApp) error {
	for _, a := range apps {
		if slices.ContainsFunc(have, func(x settings.App) bool { return x.ID == a.ID }) {
			return srv.UsageError(fmt.Errorf("bell import: the database has the app %s already; an import is done once, and changes are made in the console", a.ID))
		}
	}
	return nil
}

// store writes a in the transaction of ctx.
func (a movedApp) store(ctx context.Context, db *persistence.Store, s *settings.Service, words *catalog.Service) error {
	// What the app has published was written against the old default locale.
	if err := db.SetTemplateLocale(ctx, a.ID, words.Locale(a.ID)); err != nil {
		return err
	}
	app := a.App
	if err := app.SealWardKey(s.Secrets, a.wardKey); err != nil {
		return err
	}
	if _, err := s.AddApp(ctx, app); err != nil {
		return fmt.Errorf("app %s: %w", a.ID, err)
	}
	for _, k := range a.keys {
		if _, err := s.AddKey(ctx, a.ID, k.name, k.secret, k.admin); err != nil {
			return fmt.Errorf("app %s: %s: %w", a.ID, k.name, err)
		}
	}
	for _, c := range a.channels {
		if _, err := s.AddChannel(ctx, a.ID, c.channel, c.plain, c.secrets, c.enabled); err != nil {
			return fmt.Errorf("app %s: %s: %w", a.ID, c.channel, err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(a.templates)) {
		t, err := words.Create(ctx, a.ID, name, a.templates[name])
		if errors.Is(err, notify.ErrTemplateExists) {
			// The app's own words its notifications already, once it is live.
			if t, err = words.Get(ctx, a.ID, name); err == nil && t.Live == 0 {
				return fmt.Errorf("app %s: template %s: the database has a draft of it that is not published; publish it first, or the one of the configuration would be lost", a.ID, name)
			}
			if err == nil {
				continue
			}
		}
		if err == nil {
			t, err = words.Publish(ctx, a.ID, name, t.Revision)
		}
		if err == nil {
			err = db.PinTemplate(ctx, a.ID, name, t.Live)
		}
		if err != nil {
			return fmt.Errorf("app %s: template %s: %s", a.ID, name, public(err))
		}
	}
	return nil
}

// Keygen prints a new key for [secrets].
func Keygen(stdout io.Writer) error {
	_, err := fmt.Fprintln(stdout, safe.GenerateKey())
	return err
}
