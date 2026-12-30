package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/luminyra/bell/internal/application/settings"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/cask"
	"github.com/luminyra/conf/stored"
	"github.com/luminyra/ward/sdk/go/apps"
)

var _ settings.Store = (*Store)(nil)

// Touch counts up the revision of all settings, whose row stays locked until
// the transaction of ctx ends.
func (s *Store) Touch(ctx context.Context) error {
	_, err := s.db.Exec(ctx, "UPDATE settings_revision SET revision = revision + 1")
	return err
}

// SettingsRevision returns the revision of all settings.
func (s *Store) SettingsRevision(ctx context.Context) (int64, error) {
	return s.db.Get[int64](ctx, "SELECT revision FROM settings_revision")
}

// Everything returns all that the sending path needs, as of one moment.
func (s *Store) Everything(ctx context.Context) (settings.Everything, error) {
	var out settings.Everything
	err := s.db.TxWith(ctx, sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}, func(ctx context.Context) error {
		var err error
		if out.Apps, err = s.Apps(ctx); err != nil {
			return err
		}
		if out.Keys, err = s.keys(ctx, "", nil); err != nil {
			return err
		}
		out.Channels, err = s.channels(ctx, "", nil)
		return err
	})
	return out, err
}

type appPO struct {
	ID          string    `db:"app_id"`
	Enabled     bool      `db:"enabled"`
	Settings    []byte    `db:"settings"`
	WardKey     string    `db:"ward_key"`
	WardKeyHint string    `db:"ward_key_hint"`
	Revision    int64     `db:"revision"`
	CreatedAt   time.Time `db:"created_at"`
	UpdatedAt   time.Time `db:"updated_at"`
}

const appColumns = "app_id, enabled, settings, ward_key, ward_key_hint, revision, created_at, updated_at"

// appSettings is the settings column of apps.
type appSettings struct {
	DefaultLocale string         `json:"default_locale"`
	Categories    []categoryJSON `json:"categories,omitempty"`
	Limits        []limitJSON    `json:"limits,omitempty"`
}

type categoryJSON struct {
	Name     string `json:"name"`
	Required bool   `json:"required,omitempty"`
}

type limitJSON struct {
	Channel       notify.Channel `json:"channel"`
	Per           string         `json:"per"`
	Limit         int            `json:"limit"`
	WindowSeconds int64          `json:"window_seconds"`
}

// domain returns the app of a row. What cannot be used of it is its Problem, and
// no error: the other apps go on.
func (po appPO) domain() settings.App {
	a := settings.App{
		ID: po.ID, Enabled: po.Enabled, WardKey: po.WardKey, WardKeyHint: po.WardKeyHint, Revision: po.Revision,
		CreateTime: po.CreatedAt.UTC(), UpdateTime: po.UpdatedAt.UTC(),
	}
	var x appSettings
	if err := json.Unmarshal(po.Settings, &x); err != nil {
		a.Problem = fmt.Errorf("%w: %w", settings.ErrUnreadable, err)
		return a
	}
	a.DefaultLocale = x.DefaultLocale
	for _, c := range x.Categories {
		a.Categories = append(a.Categories, templates.Category(c))
	}
	for _, l := range x.Limits {
		a.Limits = append(a.Limits, settings.Limit{Channel: l.Channel, Per: l.Per, Limit: l.Limit, Window: time.Duration(l.WindowSeconds) * time.Second})
	}
	a.Problem = a.Check()
	return a
}

func appArgs(a settings.App) (cask.Args, error) {
	x := appSettings{DefaultLocale: a.DefaultLocale}
	for _, c := range a.Categories {
		x.Categories = append(x.Categories, categoryJSON(c))
	}
	for _, l := range a.Limits {
		x.Limits = append(x.Limits, limitJSON{Channel: l.Channel, Per: l.Per, Limit: l.Limit, WindowSeconds: int64(l.Window / time.Second)})
	}
	data, err := json.Marshal(x)
	return cask.Args{
		"app": a.ID, "enabled": a.Enabled, "settings": string(data), "ward_key": a.WardKey, "hint": a.WardKeyHint, "revision": a.Revision,
		"created": a.CreateTime, "updated": a.UpdateTime,
	}, err
}

// Apps lists the apps by ID.
func (s *Store) Apps(ctx context.Context) ([]settings.App, error) {
	pos, err := s.db.List[appPO](ctx, "SELECT "+appColumns+" FROM apps ORDER BY app_id")
	if err != nil {
		return nil, err
	}
	out := make([]settings.App, len(pos))
	for i, po := range pos {
		out[i] = po.domain()
	}
	return out, nil
}

// App returns an app, or notify.ErrUnknownApp.
func (s *Store) App(ctx context.Context, id string) (settings.App, error) {
	po, err := s.db.Get[appPO](ctx, "SELECT "+appColumns+" FROM apps WHERE app_id = @app", cask.Args{"app": id})
	if errors.Is(err, cask.ErrNotFound) {
		return settings.App{}, notify.ErrUnknownApp
	}
	if err != nil {
		return settings.App{}, err
	}
	return po.domain(), nil
}

// AddApp stores a new app.
func (s *Store) AddApp(ctx context.Context, a settings.App) error {
	args, err := appArgs(a)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		INSERT INTO apps (`+appColumns+`)
		VALUES (@app, @enabled, @settings::jsonb, @ward_key, @hint, @revision, @created, @updated)`, args)
	return err
}

// SaveApp updates an app.
func (s *Store) SaveApp(ctx context.Context, a settings.App) error {
	args, err := appArgs(a)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		UPDATE apps SET enabled = @enabled, settings = @settings::jsonb, ward_key = @ward_key, ward_key_hint = @hint, revision = @revision,
			updated_at = @updated
		WHERE app_id = @app`, args)
	return err
}

// DeleteApp deletes an app with its keys, channels and templates.
func (s *Store) DeleteApp(ctx context.Context, id string) error {
	for _, query := range []string{
		"DELETE FROM template_versions WHERE app_id = @app", "DELETE FROM templates WHERE app_id = @app",
		"DELETE FROM test_sends WHERE app_id = @app", "DELETE FROM apps WHERE app_id = @app",
	} {
		if _, err := s.db.Exec(ctx, query, cask.Args{"app": id}); err != nil {
			return err
		}
	}
	return nil
}

// EmptyApp implements settings.Store. It locks the deliveries before the
// notifications, as those who end a delivery do.
func (s *Store) EmptyApp(ctx context.Context, id string, limit int) (int, error) {
	var out int64
	err := s.db.Tx(ctx, func(ctx context.Context) error {
		out = 0
		ids, err := s.db.List[string](ctx, "SELECT id FROM notifications WHERE app_id = @app ORDER BY id LIMIT @limit", cask.Args{"app": id, "limit": limit})
		if err != nil {
			return err
		}
		if len(ids) > 0 {
			args := cask.Args{"ids": ids}
			if _, err := s.db.Exec(ctx, "SELECT id FROM deliveries WHERE notification_id IN (@ids) ORDER BY id FOR UPDATE", args); err != nil {
				return err
			}
			if _, err := s.db.Exec(ctx, "DELETE FROM notifications WHERE id IN (@ids)", args); err != nil {
				return err
			}
			out = int64(len(ids))
			return nil
		}
		for _, x := range [][2]string{
			{"inbox_items", "app_id"}, {"preferences", "app_id"}, {"closed_threads", "app_id"}, {"test_sends", "app_id"},
			{"template_versions", "app_id"}, {"templates", "app_id"}, {"bell_webhooks", "tenant"},
		} {
			//nolint:gosec // the table and the column are constants
			r, err := s.db.Exec(ctx, "DELETE FROM "+x[0]+" WHERE ctid IN (SELECT ctid FROM "+x[0]+" WHERE "+x[1]+" = @app LIMIT @limit)", cask.Args{"app": id, "limit": limit})
			if err != nil {
				return err
			}
			if out, err = r.RowsAffected(); err != nil || out > 0 {
				return err
			}
		}
		return nil
	})
	return int(out), err
}

// AppUsed reports whether anything of the app's users is kept.
func (s *Store) AppUsed(ctx context.Context, id string) (bool, error) {
	return s.db.Get[bool](ctx, `
		SELECT EXISTS (SELECT 1 FROM notifications WHERE app_id = @app) OR EXISTS (SELECT 1 FROM inbox_items WHERE app_id = @app)
			OR EXISTS (SELECT 1 FROM preferences WHERE app_id = @app)`, cask.Args{"app": id})
}

// CategoriesInUse returns the categories of the app's live templates.
func (s *Store) CategoriesInUse(ctx context.Context, id string) ([]string, error) {
	return s.db.List[string](ctx, `
		SELECT DISTINCT coalesce(v.content->>'category', '') FROM templates t
		JOIN template_versions v ON v.app_id = t.app_id AND v.name = t.name AND v.version = t.live
		WHERE t.app_id = @app`, cask.Args{"app": id})
}

type keyPO struct {
	ID        string    `db:"id"`
	App       string    `db:"app_id"`
	Name      string    `db:"name"`
	Digest    string    `db:"digest"`
	Hint      string    `db:"hint"`
	Admin     bool      `db:"admin"`
	CreatedAt time.Time `db:"created_at"`
	CreatedBy string    `db:"created_by"`
}

const keyColumns = "id, app_id, name, digest, hint, admin, created_at, created_by"

func (po keyPO) domain() settings.Key {
	return settings.Key{
		ID: po.ID, App: po.App, Name: po.Name, Digest: po.Digest, Hint: po.Hint, Admin: po.Admin, CreateTime: po.CreatedAt.UTC(), CreatedBy: po.CreatedBy,
	}
}

func (s *Store) keys(ctx context.Context, where string, args cask.Args) ([]settings.Key, error) {
	pos, err := s.db.List[keyPO](ctx, "SELECT "+keyColumns+" FROM app_keys "+where+" ORDER BY created_at, id", args)
	if err != nil {
		return nil, err
	}
	out := make([]settings.Key, len(pos))
	for i, po := range pos {
		out[i] = po.domain()
	}
	return out, nil
}

// Keys lists the keys of an app, the oldest first.
func (s *Store) Keys(ctx context.Context, app string) ([]settings.Key, error) {
	return s.keys(ctx, "WHERE app_id = @app", cask.Args{"app": app})
}

// AddKey stores a new key.
func (s *Store) AddKey(ctx context.Context, k settings.Key) error {
	_, err := s.db.Exec(ctx, "INSERT INTO app_keys ("+keyColumns+") VALUES (@id, @app, @name, @digest, @hint, @admin, @created, @by)", cask.Args{
		"id": k.ID, "app": k.App, "name": k.Name, "digest": k.Digest, "hint": k.Hint, "admin": k.Admin, "created": k.CreateTime, "by": k.CreatedBy,
	})
	return err
}

// DeleteKey deletes a key and returns it, or notify.ErrUnknownKey.
func (s *Store) DeleteKey(ctx context.Context, app, id string) (settings.Key, error) {
	po, err := s.db.Get[keyPO](ctx, "DELETE FROM app_keys WHERE app_id = @app AND id = @id RETURNING "+keyColumns, cask.Args{"app": app, "id": id})
	if errors.Is(err, cask.ErrNotFound) {
		return settings.Key{}, notify.ErrUnknownKey
	}
	return po.domain(), err
}

type channelPO struct {
	App       string    `db:"app_id"`
	Channel   string    `db:"channel"`
	Enabled   bool      `db:"enabled"`
	Live      int       `db:"live"`
	Latest    int       `db:"latest"`
	Revision  int64     `db:"revision"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`

	Settings  []byte    `db:"settings"`
	Secrets   string    `db:"secrets"`
	Hints     []byte    `db:"hints"`
	VersionOf int64     `db:"version_of"`
	VersionAt time.Time `db:"version_at"`
	VersionBy string    `db:"version_by"`
}

const channelQuery = `
	SELECT c.app_id, c.channel, c.enabled, c.live, c.latest, c.revision, c.created_at, c.updated_at,
		v.settings, v.secrets, v.hints, v.revision AS version_of, v.created_at AS version_at, v.created_by AS version_by
	FROM channels c JOIN channel_versions v ON v.app_id = c.app_id AND v.channel = c.channel AND v.version = c.live `

func (po channelPO) domain() settings.Configured {
	v := channelVersionPO{
		App: po.App, Channel: po.Channel, Version: po.Live, Settings: po.Settings, Secrets: po.Secrets, Hints: po.Hints,
		Revision: po.VersionOf, CreatedAt: po.VersionAt, CreatedBy: po.VersionBy,
	}.domain()
	return settings.Configured{Channel: settings.Channel{
		App: po.App, Channel: notify.Channel(po.Channel), Enabled: po.Enabled, Live: po.Live, Latest: po.Latest, Revision: po.Revision,
		CreateTime: po.CreatedAt.UTC(), UpdateTime: po.UpdatedAt.UTC(),
	}, Version: v}
}

func (s *Store) channels(ctx context.Context, where string, args cask.Args) ([]settings.Configured, error) {
	pos, err := s.db.List[channelPO](ctx, channelQuery+where+" ORDER BY c.app_id, c.channel", args)
	if err != nil {
		return nil, err
	}
	out := make([]settings.Configured, len(pos))
	for i, po := range pos {
		out[i] = po.domain()
	}
	return out, nil
}

// Channels lists the channels that an app has set up.
func (s *Store) Channels(ctx context.Context, app string) ([]settings.Configured, error) {
	return s.channels(ctx, "WHERE c.app_id = @app", cask.Args{"app": app})
}

// Channel returns one, or notify.ErrUnknownChannel.
func (s *Store) Channel(ctx context.Context, app string, c notify.Channel) (settings.Configured, error) {
	list, err := s.channels(ctx, "WHERE c.app_id = @app AND c.channel = @channel", cask.Args{"app": app, "channel": string(c)})
	if err != nil {
		return settings.Configured{}, err
	}
	if len(list) == 0 {
		return settings.Configured{}, notify.ErrUnknownChannel
	}
	return list[0], nil
}

func channelArgs(c settings.Channel) cask.Args {
	return cask.Args{
		"app": c.App, "channel": string(c.Channel), "enabled": c.Enabled, "live": c.Live, "latest": c.Latest, "revision": c.Revision,
		"created": c.CreateTime, "updated": c.UpdateTime,
	}
}

// AddChannel stores a channel that the app does not have.
func (s *Store) AddChannel(ctx context.Context, c settings.Channel) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO channels (app_id, channel, enabled, live, latest, revision, created_at, updated_at)
		VALUES (@app, @channel, @enabled, @live, @latest, @revision, @created, @updated)`, channelArgs(c))
	return err
}

// SaveChannel updates a channel.
func (s *Store) SaveChannel(ctx context.Context, c settings.Channel) error {
	_, err := s.db.Exec(ctx, `
		UPDATE channels SET enabled = @enabled, live = @live, latest = @latest, revision = @revision, updated_at = @updated
		WHERE app_id = @app AND channel = @channel`, channelArgs(c))
	return err
}

// DeleteChannel deletes a channel with its versions.
func (s *Store) DeleteChannel(ctx context.Context, app string, c notify.Channel) error {
	_, err := s.db.Exec(ctx, "DELETE FROM channels WHERE app_id = @app AND channel = @channel", cask.Args{"app": app, "channel": string(c)})
	return err
}

type channelVersionPO struct {
	App       string    `db:"app_id"`
	Channel   string    `db:"channel"`
	Version   int       `db:"version"`
	Settings  []byte    `db:"settings"`
	Secrets   string    `db:"secrets"`
	Hints     []byte    `db:"hints"`
	Revision  int64     `db:"revision"`
	CreatedAt time.Time `db:"created_at"`
	CreatedBy string    `db:"created_by"`
}

const channelVersionColumns = "app_id, channel, version, settings, secrets, hints, revision, created_at, created_by"

// domain returns the version of a row, with a Problem when it cannot be used.
func (po channelVersionPO) domain() settings.Version {
	v := settings.Version{
		App: po.App, Channel: notify.Channel(po.Channel), Number: po.Version, Revision: po.Revision, Sealed: po.Secrets,
		CreateTime: po.CreatedAt.UTC(), CreatedBy: po.CreatedBy,
	}
	if err := errors.Join(json.Unmarshal(po.Settings, &v.Plain), json.Unmarshal(po.Hints, &v.Hints)); err != nil {
		v.Problem = fmt.Errorf("%w: %w", settings.ErrUnreadable, err)
	}
	return v
}

// AddChannelVersion stores a version of a channel's settings.
func (s *Store) AddChannelVersion(ctx context.Context, v settings.Version) error {
	plain, err := json.Marshal(v.Plain)
	if err != nil {
		return err
	}
	hints, err := json.Marshal(v.Hints)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, "INSERT INTO channel_versions ("+channelVersionColumns+`)
		VALUES (@app, @channel, @version, @settings::jsonb, @secrets, @hints::jsonb, @revision, @created, @by)`, cask.Args{
		"app": v.App, "channel": string(v.Channel), "version": v.Number, "settings": string(plain), "secrets": v.Sealed, "hints": string(hints),
		"revision": v.Revision, "created": v.CreateTime, "by": v.CreatedBy,
	})
	return err
}

// ChannelVersion returns a version, or notify.ErrUnknownChannelVersion.
func (s *Store) ChannelVersion(ctx context.Context, app string, c notify.Channel, number int) (settings.Version, error) {
	po, err := s.db.Get[channelVersionPO](ctx, "SELECT "+channelVersionColumns+` FROM channel_versions
		WHERE app_id = @app AND channel = @channel AND version = @version`, cask.Args{"app": app, "channel": string(c), "version": number})
	if errors.Is(err, cask.ErrNotFound) {
		return settings.Version{}, notify.ErrUnknownChannelVersion
	}
	if err != nil {
		return settings.Version{}, err
	}
	return po.domain(), nil
}

// ChannelVersions lists the versions of a channel, the newest first.
func (s *Store) ChannelVersions(ctx context.Context, app string, c notify.Channel) ([]settings.Version, error) {
	pos, err := s.db.List[channelVersionPO](ctx, "SELECT "+channelVersionColumns+` FROM channel_versions
		WHERE app_id = @app AND channel = @channel ORDER BY version DESC`, cask.Args{"app": app, "channel": string(c)})
	if err != nil {
		return nil, err
	}
	out := make([]settings.Version, len(pos))
	for i, po := range pos {
		out[i] = po.domain()
	}
	return out, nil
}

// PruneChannelVersions deletes all but the newest keep versions and the live
// one.
func (s *Store) PruneChannelVersions(ctx context.Context, app string, c notify.Channel, keep int) error {
	_, err := s.db.Exec(ctx, `
		DELETE FROM channel_versions v USING channels c
		WHERE c.app_id = v.app_id AND c.channel = v.channel AND v.app_id = @app AND v.channel = @channel
			AND v.version <> c.live AND v.version <= c.latest - @keep`, cask.Args{"app": app, "channel": string(c), "keep": keep})
	return err
}

// Reseal seals every secret again that was not sealed with the current key, so
// that the keys before it can go. It returns how many it sealed again, and how
// many it could not open. Those stay as they are.
func (s *Store) Reseal(ctx context.Context, keys stored.Resealer) (sealed, lost int, err error) {
	again := func(old stored.Values, binding, query string, args cask.Args) error {
		text, stale, err := old.Reseal(keys, binding)
		switch {
		case err != nil:
			lost++     // which the caller reports; the others go on.
			return nil //nolint:nilerr // see above.
		case !stale:
			return nil
		}
		// Only over what was read: somebody may have saved another meanwhile.
		args["old"], args["new"] = old.Sealed, text
		result, err := s.db.Exec(ctx, query, args)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		sealed += int(n)
		return err
	}
	list, err := s.Apps(ctx)
	if err != nil {
		return 0, 0, err
	}
	for _, a := range list {
		if err := again(stored.Values{Sealed: a.WardKey}, apps.WardKeyBinding(a.ID), "UPDATE apps SET ward_key = @new WHERE app_id = @app AND ward_key = @old",
			cask.Args{"app": a.ID}); err != nil {
			return sealed, lost, err
		}
	}
	pos, err := s.db.List[channelVersionPO](ctx, "SELECT "+channelVersionColumns+" FROM channel_versions WHERE secrets <> ''")
	if err != nil {
		return sealed, lost, err
	}
	for _, po := range pos {
		v := po.domain()
		if err := again(v.Values, v.Binding(), `
			UPDATE channel_versions SET secrets = @new WHERE app_id = @app AND channel = @channel AND version = @version AND secrets = @old`,
			cask.Args{"app": v.App, "channel": string(v.Channel), "version": v.Number}); err != nil {
			return sealed, lost, err
		}
	}
	return sealed, lost, nil
}
