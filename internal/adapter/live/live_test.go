package live_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/luminyra/bell/internal/adapter/live"
	"github.com/luminyra/bell/internal/adapter/providers"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/settings"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/conf/stored"
	"github.com/luminyra/hail"
	"github.com/luminyra/seal/safe"
)

type source struct {
	revision int64
	all      settings.Everything
}

func (s *source) SettingsRevision(context.Context) (int64, error)         { return s.revision, nil }
func (s *source) Everything(context.Context) (settings.Everything, error) { return s.all, nil }

func ring(t *testing.T, id string) *safe.Keyring {
	t.Helper()
	k, err := safe.Config{Key: safe.GenerateKey(), KeyID: id}.Keyring()
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// A webhook that cannot be used goes on as before, or has its events wait when
// there is no before; and it is used again once it can be.
func TestBrokenWebhook(t *testing.T) {
	keys, lost := ring(t, "1"), ring(t, "2")
	opener, err := providers.New(providers.Options{})
	if err != nil {
		t.Fatal(err)
	}
	hook := func(sealer stored.Sealer, number int) settings.Configured {
		v := settings.Version{App: "shop", Channel: notify.Webhook, Number: number}
		v.Values, err = stored.Seal(sealer, v.Binding(), map[string]string{"events": "inbox.*"},
			map[string]string{"url": "https://shop.example.com/hook", "secret": hail.NewSecret().Encode()})
		if err != nil {
			t.Fatal(err)
		}
		return settings.Configured{Channel: settings.Channel{App: "shop", Channel: notify.Webhook, Enabled: true, Live: number, Latest: number}, Version: v}
	}
	src := &source{revision: 1, all: settings.Everything{Apps: []settings.App{{ID: "shop", Enabled: true}}, Channels: []settings.Configured{hook(lost, 1)}}}
	s := live.New(live.Config{Source: src, Secrets: keys, Opener: opener, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	check := func(when string, number int, broken bool, want error) {
		t.Helper()
		if err := s.Refresh(t.Context()); err != nil {
			t.Fatal(err)
		}
		if inUse, problem := s.Problem("shop", notify.Webhook); inUse != number || (problem != nil) != broken {
			t.Errorf("%s: version %d in use, %v", when, inUse, problem)
		}
		if _, err := s.Endpoint(t.Context(), "shop"); !errors.Is(err, want) {
			t.Errorf("%s: the endpoint: %v, want %v", when, err, want)
		}
		if !s.Accepts("shop", "inbox.created") || !s.Accepts("shop", "notification") || s.Accepts("shop", "delivery.finished") {
			t.Errorf("%s: takes other events than it is set to", when)
		}
	}
	change := func(c settings.Configured) {
		src.revision++
		src.all.Channels = []settings.Configured{c}
	}
	check("broken at the start", 0, true, notifications.ErrUnusable)
	change(hook(keys, 2))
	check("repaired", 0, false, nil)
	change(hook(lost, 3))
	check("broken later", 2, true, nil)

	src.revision++
	src.all.Channels = nil
	if err := s.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Endpoint(t.Context(), "shop"); !errors.Is(err, hail.ErrNoEndpoint) || s.Accepts("shop", "notification") {
		t.Errorf("deleted: %v", err)
	}
}

// An app that is off keeps its place, and has no key and no channel. The
// console's own app is never served.
func TestApps(t *testing.T) {
	keys := ring(t, "1")
	opener, err := providers.New(providers.Options{})
	if err != nil {
		t.Fatal(err)
	}
	off := settings.App{ID: "off"}
	seal := func(a *settings.App, keys *safe.Keyring, key string) {
		if err := a.SealWardKey(keys, key); err != nil {
			t.Fatal(err)
		}
	}
	seal(&off, keys, "sk_off")
	lost := settings.App{ID: "lost", Enabled: true}
	seal(&lost, ring(t, "2"), "sk_lost")
	operators := settings.App{ID: "console", Enabled: true}
	seal(&operators, keys, "sk_console")
	src := &source{all: settings.Everything{Apps: []settings.App{off, lost, operators},
		Keys: []settings.Key{{App: "off", Digest: "a"}, {App: "lost", Digest: "b", Admin: true}, {App: "console", Digest: "c"}}}}
	s := live.New(live.Config{Source: src, Secrets: keys, Opener: opener, ConsoleApp: "console", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if s.Loaded() || s.Serves("lost") {
		t.Error("known before anything was read")
	}
	if err := s.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if ids := s.UserApps(); len(ids) != 1 || ids[0] != "lost" || s.Serves("off") {
		t.Errorf("serves %v", ids)
	}
	// Operators sign in to console. It was an app like others before: neither
	// its backend nor its key at ward, which does more than read, is used.
	if key, err := s.WardKey("console"); !s.Serves("console") || key != "" || err == nil || strings.Contains(err.Error(), "sk_") {
		t.Errorf("the console's app: %v", err)
	}
	if app, admin, ok := s.Key("b"); app != "lost" || !admin || !ok {
		t.Errorf("key: %s %v %v", app, admin, ok)
	}
	for _, digest := range []string{"a", "c", ""} {
		if _, _, ok := s.Key(digest); ok {
			t.Errorf("takes the key %q", digest)
		}
	}
	// Nor is a channel but those of what operators are told, however it came
	// into the database.
	src.all.Channels = nil
	for _, c := range notify.Channels {
		src.all.Channels = append(src.all.Channels, settings.Configured{Channel: settings.Channel{App: "console", Channel: c, Enabled: true}, Version: settings.Version{App: "console", Channel: c}})
	}
	src.revision++
	if err := s.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if a, _ := s.App("console"); !a.Email || !a.Push || a.NoInbox || a.SMS || a.Webhook || len(a.Chats) != 0 || s.Accepts("console", "notification") {
		t.Errorf("the channels of the console's app: %+v", a)
	}
	src.all.Channels = nil
	reads := settings.App{ID: "console", Enabled: true}
	seal(&reads, keys, "rk_console")
	src.all.Apps[2] = reads
	src.revision++
	if err := s.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if key, err := s.WardKey("console"); key != "rk_console" || err != nil {
		t.Errorf("a key that reads: %v", err)
	}
	if key, err := s.WardKey("off"); key != "sk_off" || err != nil {
		t.Errorf("ward key: %v", err)
	}
	if _, err := s.WardKey("lost"); !errors.Is(err, stored.ErrSealed) {
		t.Errorf("a ward key that cannot be opened: %v", err)
	}
}

// The settings of an app that cannot be read hold back nothing else. The app
// goes on with those from before, or waits when there are none.
func TestUnreadableApp(t *testing.T) {
	opener, err := providers.New(providers.Options{})
	if err != nil {
		t.Fatal(err)
	}
	bad := settings.App{ID: "blog", Enabled: true, Problem: settings.ErrUnreadable}
	good := settings.App{ID: "blog", Enabled: true, DefaultLocale: "zh-CN", Limits: []settings.Limit{{Channel: notify.Email, Per: "app", Limit: 1}}}
	shop := settings.App{ID: "shop", Enabled: true, DefaultLocale: "en"}
	src := &source{revision: 1}
	s := live.New(live.Config{Source: src, Secrets: ring(t, "1"), Opener: opener, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	load := func(apps ...settings.App) {
		t.Helper()
		src.revision++
		src.all.Apps = apps
		if err := s.Refresh(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when string, unusable bool, locale string, problem error) {
		t.Helper()
		a, ok := s.App("blog")
		now, known := s.InUse("blog")
		if !ok || !s.Serves("blog") || a.Unusable != unusable || a.DefaultLocale != locale || !errors.Is(now.Problem, problem) || known == unusable {
			t.Errorf("%s: %+v, in use %+v %v", when, a, now, known)
		}
	}
	load(bad, shop)
	check("at the start", true, "", nil)
	if a, _ := s.App("shop"); a.Unusable || a.DefaultLocale != "en" {
		t.Errorf("another app: %+v", a)
	}
	load(bad, settings.App{ID: "shop", DefaultLocale: "en"})
	if s.Serves("shop") {
		t.Error("another app is not turned off")
	}
	load(good)
	check("repaired", false, "zh-CN", nil)
	for range 2 {
		load(bad)
		check("broken later", false, "zh-CN", settings.ErrUnreadable)
		if len(s.Limits("blog")) != 1 {
			t.Error("its limits are lost")
		}
	}
	bad.Enabled = false
	load(bad)
	if s.Serves("blog") {
		t.Error("it cannot be turned off")
	}
}
