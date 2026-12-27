package settings

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/bell/internal/application/audit"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/conf/stored"
	"github.com/luminyra/glot"
	"github.com/luminyra/wake"
)

// FallbackLocale is the default language of an app that names none.
const FallbackLocale = "en"

var (
	appID        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
	categoryName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
)

// CreateApp adds an app of ward to those that bell serves, with nothing but
// its inbox set up.
type CreateApp struct {
	App string
	// DefaultLocale is en when it is empty.
	DefaultLocale string
}

// Validate checks the ID and the locale.
func (c CreateApp) Validate() error {
	if !appID.MatchString(c.App) {
		return notify.Invalid("app_id", "Give the app's ID at ward: letters, digits, dots, hyphens, colons and underscores.")
	}
	_, err := locale(c.DefaultLocale)
	return err
}

func locale(tag string) (string, error) {
	l, ok := glot.Canonical(cmp.Or(tag, FallbackLocale))
	if !ok {
		return "", notify.Invalid("default_locale", "The language must be a tag such as en or zh-CN.")
	}
	return l, nil
}

type createApp struct{ s *Service }

func (h createApp) Handle(ctx context.Context, c CreateApp) (App, error) {
	l, err := locale(c.DefaultLocale)
	if err != nil {
		return App{}, err
	}
	return h.s.AddApp(ctx, App{ID: c.App, Enabled: true, DefaultLocale: l})
}

// AddApp stores a new app with its inbox on, in the transaction of ctx.
func (s *Service) AddApp(ctx context.Context, a App) (App, error) {
	if err := s.Store.Touch(ctx); err != nil {
		return App{}, err
	}
	switch _, err := s.Store.App(ctx, a.ID); {
	case err == nil:
		return App{}, notify.ErrAppExists
	case !errors.Is(err, notify.ErrUnknownApp):
		return App{}, err
	}
	now := s.now()
	revision, err := s.Store.SettingsRevision(ctx)
	if err != nil {
		return App{}, err
	}
	a.Revision, a.CreateTime, a.UpdateTime = revision, now, now
	if err := s.Store.AddApp(ctx, a); err != nil {
		return App{}, err
	}
	if err := audit.Record(ctx, s.Audit, a.ID, audit.CreateApp, audit.App, a.ID, nil); err != nil {
		return App{}, err
	}
	_, err = s.AddChannel(ctx, a.ID, notify.Inbox, nil, nil, true)
	return a, err
}

// CreateApp adds an app, once ward says that it has it.
func (s *Service) CreateApp(ctx context.Context, c CreateApp) (App, error) {
	if err := c.Validate(); err != nil {
		return App{}, err
	}
	if s.Ward != nil {
		has, err := s.Ward.Has(ctx, c.App)
		if err != nil {
			return App{}, fmt.Errorf("%w: %w", notify.ErrWardUnavailable, err)
		}
		if !has {
			return App{}, notify.Invalid("app_id", "ward has no app with this ID.")
		}
	}
	return changed(ctx, s, s.useCases().createApp, c)
}

// UpdateApp replaces the settings of an app that was read at Revision, else it
// is notify.ErrSettingsChanged.
type UpdateApp struct {
	App           string
	Revision      int64
	Enabled       bool
	DefaultLocale string
	Categories    []templates.Category
	Limits        []Limit
}

// Validate checks the settings.
func (c UpdateApp) Validate() error {
	if _, err := locale(c.DefaultLocale); err != nil {
		return err
	}
	if len(c.Categories) > MaxList || len(c.Limits) > MaxList {
		return notify.Invalid("categories", "An app may have up to 50 categories and 50 limits.")
	}
	seen := map[string]bool{}
	for _, x := range c.Categories {
		switch {
		case !categoryName.MatchString(x.Name):
			return notify.Invalid("categories", "A category's name must be 1 to 64 lower-case letters, digits, dots, hyphens and underscores.")
		case seen[x.Name]:
			return notify.Invalid("categories", "The category "+x.Name+" is listed twice.")
		case x.Name == templates.Security.Name && !x.Required:
			return notify.Invalid("categories", "Users cannot opt out of security: sign-in codes are in it.")
		}
		seen[x.Name] = true
	}
	limited := map[Limit]bool{}
	for _, l := range c.Limits {
		if err := l.Validate(); err != nil {
			return err
		}
		l.Limit = 0
		if limited[l] {
			return notify.Invalid("limits", "Two limits have the same channel, scope and window.")
		}
		limited[l] = true
	}
	return nil
}

// Check returns why the settings of a cannot be used, nil when they can.
func (a App) Check() error {
	if a.DefaultLocale == "" {
		return fmt.Errorf("%w: they name no default language", ErrUnreadable)
	}
	if err := (UpdateApp{App: a.ID, DefaultLocale: a.DefaultLocale, Categories: a.Categories, Limits: a.Limits}).Validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnreadable, err)
	}
	return nil
}

// Validate checks a limit.
func (l Limit) Validate() error {
	switch {
	case !l.Channel.Valid():
		return notify.Invalid("limits", "Each limit needs a channel.")
	case l.Per != "recipient" && l.Per != "app":
		return notify.Invalid("limits", "A limit is per recipient or per app.")
	case l.Limit < 1 || l.Window < time.Second || l.Window > 31*24*time.Hour || l.Window%time.Second != 0:
		return notify.Invalid("limits", "A limit must be at least 1, in a window of 1 second to 31 days.")
	}
	return nil
}

type updateApp struct{ s *Service }

func (h updateApp) Handle(ctx context.Context, c UpdateApp) (App, error) {
	a, err := h.s.change(ctx, c.App)
	if err != nil {
		return App{}, err
	}
	if a.Revision != c.Revision {
		return App{}, notify.ErrSettingsChanged
	}
	l, err := locale(c.DefaultLocale)
	if err != nil {
		return App{}, err
	}
	used, err := h.s.Store.CategoriesInUse(ctx, a.ID)
	if err != nil {
		return App{}, err
	}
	for _, x := range a.Categories {
		if slices.Contains(used, x.Name) && !builtin(x.Name) && !slices.ContainsFunc(c.Categories, func(y templates.Category) bool { return x.Name == y.Name }) {
			return App{}, notify.Invalid("categories", "A live template is in the category "+x.Name+". Move it to another one first.")
		}
	}
	var fields []string
	note := func(name string, same bool) {
		if !same {
			fields = append(fields, name)
		}
	}
	note("enabled", a.Enabled == c.Enabled)
	note("default_locale", a.DefaultLocale == l)
	note("categories", slices.Equal(a.Categories, c.Categories))
	note("limits", slices.Equal(a.Limits, c.Limits))
	if a.Problem != nil {
		fields, a.Problem = []string{"default_locale", "categories", "limits"}, nil // whatever was there.
	}
	if len(fields) == 0 {
		return a, nil
	}
	a.Enabled, a.DefaultLocale, a.Categories, a.Limits = c.Enabled, l, c.Categories, c.Limits
	return h.s.saveApp(ctx, a, audit.UpdateApp, map[string]any{"fields": strings.Join(fields, ", "), "enabled": a.Enabled})
}

func builtin(category string) bool {
	return category == templates.Security.Name || category == templates.Billing.Name || category == templates.Approvals.Name || category == templates.Reports.Name
}

// change returns an app for a change of it or of what it has, with others kept
// from changing it until the transaction of ctx ends.
func (s *Service) change(ctx context.Context, id string) (App, error) {
	if err := s.Store.Touch(ctx); err != nil {
		return App{}, err
	}
	return s.Store.App(ctx, id)
}

func (s *Service) saveApp(ctx context.Context, a App, action string, attrs map[string]any) (App, error) {
	if a.Problem != nil {
		// Saving the row would write over what is there to be repaired.
		return App{}, notify.Invalid("app_id", "The settings of the app cannot be read. Save them anew first.")
	}
	var err error
	if a.Revision, err = s.Store.SettingsRevision(ctx); err != nil {
		return App{}, err
	}
	a.UpdateTime = s.now()
	if err := s.Store.SaveApp(ctx, a); err != nil {
		return App{}, err
	}
	return a, audit.Record(ctx, s.Audit, a.ID, action, audit.App, a.ID, attrs)
}

// UpdateApp replaces the settings of an app.
func (s *Service) UpdateApp(ctx context.Context, c UpdateApp) (App, error) {
	return changed(ctx, s, s.useCases().updateApp, c)
}

// SetWardKey sets the key with which bell asks ward about an app's users, or
// removes it when Key is empty.
type SetWardKey struct{ App, Key string }

// Validate checks that it looks like a key of ward's.
func (c SetWardKey) Validate() error {
	if c.Key != "" && (!strings.HasPrefix(c.Key, "sk_") && !ReadsOnly(c.Key) || len(c.Key) > 256 || strings.ContainsFunc(c.Key, func(r rune) bool { return r <= ' ' || r > '~' })) {
		return notify.Invalid("key", "Give one of the app's secret keys at ward, which start with rk_ or sk_.")
	}
	return nil
}

// ReadsOnly reports whether key is one of ward's that only reads: ward makes
// those with a prefix of their own, and takes a key for what its prefix says.
func ReadsOnly(key string) bool { return strings.HasPrefix(key, "rk_") }

// errFullKey refuses a key of the console's app that does more than read: with
// it, whoever got into bell could give anybody the roles of an operator, in every
// service whose console signs in to the app.
var errFullKey = notify.Invalid("key", "Operators sign in to this app, so bell takes only a key that reads. Create a read-only one at ward: it starts with rk_.")

type setWardKey struct{ s *Service }

func (h setWardKey) Handle(ctx context.Context, c SetWardKey) (App, error) {
	if c.Key != "" && c.App == h.s.ConsoleApp && !ReadsOnly(c.Key) {
		return App{}, errFullKey
	}
	a, err := h.s.change(ctx, c.App)
	if err != nil {
		return App{}, err
	}
	if err := a.SealWardKey(h.s.Secrets, c.Key); err != nil {
		return App{}, err
	}
	return h.s.saveApp(ctx, a, audit.SetWardKey, map[string]any{"set": c.Key != ""})
}

// SealWardKey sets the ward key of a, whose ID must be set.
func (a *App) SealWardKey(sealer stored.Sealer, key string) error {
	secrets := map[string]string{}
	if key != "" {
		secrets[wardKey] = key
	}
	v, err := stored.Seal(sealer, WardKeyBinding(a.ID), nil, secrets)
	a.WardKey, a.WardKeyHint = v.Sealed, v.Hints[wardKey]
	return err
}

// SetWardKey sets the ward key of an app, once ward says that it is one of
// the app's: to the key of another app, every user would be deleted.
func (s *Service) SetWardKey(ctx context.Context, c SetWardKey) (App, error) {
	if err := c.Validate(); err != nil {
		return App{}, err
	}
	if _, err := s.Store.App(ctx, c.App); err != nil {
		return App{}, err
	}
	if c.Key != "" && s.NoWardKeys {
		return App{}, notify.Invalid("key", "Set ward.address in bell's configuration file first: without it, bell cannot use the key.")
	}
	if c.Key != "" && s.Ward != nil {
		ok, readOnly, err := s.Ward.CheckKey(ctx, c.App, c.Key)
		if err != nil {
			return App{}, fmt.Errorf("%w: %w", notify.ErrWardUnavailable, err)
		}
		if !ok {
			return App{}, notify.Invalid("key", "ward does not take this as a secret key of the app.")
		}
		if c.App == s.ConsoleApp && !readOnly {
			return App{}, errFullKey
		}
	}
	return changed(ctx, s, s.useCases().setWardKey, c)
}

// WardKeyRefused reports whether ward refuses the key that is stored for a, such
// as one that was revoked. bell then looks up none of the app's users.
func (s *Service) WardKeyRefused(ctx context.Context, a App) bool {
	if a.WardKey == "" || s.Ward == nil || s.NoWardKeys {
		return false
	}
	key, err := a.OpenWardKey(s.Secrets)
	return err == nil && s.Ward.Refuses(ctx, a.ID, key)
}

// DeleteApp deletes an app that has never been used, with its keys, channels
// and templates. One that has is notify.ErrAppInUse: its users may still have
// notifications, which must go when ward deletes them.
type DeleteApp struct{ App string }

type deleteApp struct{ s *Service }

func (h deleteApp) Handle(ctx context.Context, c DeleteApp) (struct{}, error) {
	a, err := h.s.change(ctx, c.App)
	if err != nil {
		return struct{}{}, err
	}
	used, err := h.s.Store.AppUsed(ctx, a.ID)
	if err != nil {
		return struct{}{}, err
	}
	if used {
		return struct{}{}, notify.ErrAppInUse
	}
	if err := h.s.Store.DeleteApp(ctx, a.ID); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, audit.Record(ctx, h.s.Audit, a.ID, audit.DeleteApp, audit.App, a.ID, nil)
}

// DeleteApp deletes an app that has never been used.
func (s *Service) DeleteApp(ctx context.Context, app string) error {
	_, err := changed(ctx, s, s.useCases().deleteApp, DeleteApp{App: app})
	return err
}

// appGone deletes an app that ward deleted, used or not, if bell serves it.
type appGone struct{ App string }

type appGoneHandler struct{ s *Service }

func (h appGoneHandler) Handle(ctx context.Context, c appGone) (struct{}, error) {
	a, err := h.s.change(ctx, c.App)
	if errors.Is(err, notify.ErrUnknownApp) {
		return struct{}{}, nil
	}
	if err != nil {
		return struct{}{}, err
	}
	if err := h.s.Store.DeleteApp(ctx, a.ID); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, audit.Record(ctx, h.s.Audit, a.ID, audit.DeleteApp, audit.App, a.ID, nil)
}

// AppGone deletes an app that ward deleted, and all that is kept of it: first
// the app with its keys, channels and templates, after which nothing of it is
// taken or sent, and then its notifications, inboxes and preferences, batch at a
// time. It looks once more after othersHear, for what another replica took on in
// the meantime. A run that ends early leaves the rest to the next, which finds it
// also without the app.
func (s *Service) AppGone(ctx context.Context, app string, batch int) error {
	if app == "" || app == s.ConsoleApp {
		return nil
	}
	ctx = wake.WithOrigin(ctx, wake.Origin{Actor: wake.SystemActor("ward")})
	if _, err := changed(ctx, s, s.useCases().appGone, appGone{App: app}); err != nil {
		return err
	}
	for _, wait := range []time.Duration{0, othersHear} {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return ctx.Err()
		}
		for n := 1; n > 0; {
			var err error
			if n, err = s.Store.EmptyApp(ctx, app, batch); err != nil {
				return err
			}
		}
	}
	return nil
}

// othersHear is how long after an app was deleted no replica takes anything for it
// any more: each asks for new settings every second.
const othersHear = 3 * time.Second

// Apps lists the apps by ID.
func (s *Service) Apps(ctx context.Context) ([]App, error) { return s.Store.Apps(ctx) }

// App returns an app, or notify.ErrUnknownApp.
func (s *Service) App(ctx context.Context, id string) (App, error) { return s.Store.App(ctx, id) }

// Names returns what ward calls the apps, and the ID of one that it has no
// name of or does not tell.
func (s *Service) Names(ctx context.Context, apps ...string) map[string]string {
	if s.Ward != nil {
		return s.Ward.Names(ctx, apps...)
	}
	out := map[string]string{}
	for _, id := range apps {
		out[id] = id
	}
	return out
}
