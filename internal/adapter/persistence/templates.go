package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/luminyra/bell/internal/application/catalog"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/cask"
)

var _ catalog.Store = (*Store)(nil)

type templatePO struct {
	App       string    `db:"app_id"`
	Name      string    `db:"name"`
	Content   []byte    `db:"content"`
	Revision  int64     `db:"revision"`
	Live      int       `db:"live"`
	Latest    int       `db:"latest"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
}

const templateColumns = "app_id, name, content, revision, live, latest, created_at, updated_at"

func (po templatePO) domain() (catalog.Template, error) {
	t := catalog.Template{
		App: po.App, Name: po.Name, Revision: po.Revision, Live: po.Live, Latest: po.Latest,
		CreateTime: po.CreatedAt.UTC(), UpdateTime: po.UpdatedAt.UTC(),
	}
	return t, json.Unmarshal(po.Content, &t.Content)
}

func templateArgs(t catalog.Template) (cask.Args, error) {
	content, err := json.Marshal(t.Content)
	return cask.Args{
		"app": t.App, "name": t.Name, "content": string(content), "revision": t.Revision, "live": t.Live, "latest": t.Latest,
		"created": t.CreateTime, "updated": t.UpdateTime,
	}, err
}

// CreateTemplate stores a new template, or returns notify.ErrTemplateExists.
func (s *Store) CreateTemplate(ctx context.Context, t catalog.Template) error {
	args, err := templateArgs(t)
	if err != nil {
		return err
	}
	result, err := s.db.Exec(ctx, `
		INSERT INTO templates (`+templateColumns+`)
		VALUES (@app, @name, @content::jsonb, @revision, @live, @latest, @created, @updated)
		ON CONFLICT (app_id, name) DO NOTHING`, args)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return orConflict(err, notify.ErrTemplateExists)
	}
	return nil
}

// Template returns a template, or notify.ErrUnknownTemplate, locked until
// the transaction of ctx ends when lock is set.
func (s *Store) Template(ctx context.Context, app, name string, lock bool) (catalog.Template, error) {
	query := "SELECT " + templateColumns + " FROM templates WHERE app_id = @app AND name = @name"
	if lock {
		query += " FOR UPDATE"
	}
	po, err := s.db.Get[templatePO](ctx, query, cask.Args{"app": app, "name": name})
	if errors.Is(err, cask.ErrNotFound) {
		return catalog.Template{}, notify.ErrUnknownTemplate
	}
	if err != nil {
		return catalog.Template{}, err
	}
	return po.domain()
}

// Templates lists up to limit templates of app by name, after a name,
// without their texts.
func (s *Store) Templates(ctx context.Context, app, after string, limit int) ([]catalog.Template, error) {
	pos, err := s.db.List[templatePO](ctx, "SELECT "+strings.Replace(templateColumns, "content", "content - 'texts' AS content", 1)+
		" FROM templates WHERE app_id = @app AND name > @after ORDER BY name LIMIT @limit",
		cask.Args{"app": app, "after": after, "limit": limit})
	if err != nil {
		return nil, err
	}
	out := make([]catalog.Template, len(pos))
	for i, po := range pos {
		if out[i], err = po.domain(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// CountTemplates counts the templates of app.
func (s *Store) CountTemplates(ctx context.Context, app string) (int, error) {
	return s.db.Get[int](ctx, "SELECT count(*) FROM templates WHERE app_id = @app", cask.Args{"app": app})
}

// SaveTemplate updates a template that the transaction of ctx has locked.
func (s *Store) SaveTemplate(ctx context.Context, t catalog.Template) error {
	args, err := templateArgs(t)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		UPDATE templates SET content = @content::jsonb, revision = @revision, live = @live, latest = @latest, updated_at = @updated
		WHERE app_id = @app AND name = @name`, args)
	return err
}

// LiveVersion returns the number of the live version of a template, 0 for
// one that has none or does not exist.
func (s *Store) LiveVersion(ctx context.Context, app, name string) (int, error) {
	live, err := s.db.Get[int](ctx, "SELECT live FROM templates WHERE app_id = @app AND name = @name", cask.Args{"app": app, "name": name})
	if errors.Is(err, cask.ErrNotFound) {
		return 0, nil
	}
	return live, err
}

type versionPO struct {
	App       string    `db:"app_id"`
	Name      string    `db:"name"`
	Version   int       `db:"version"`
	Revision  int64     `db:"revision"`
	Content   []byte    `db:"content"`
	Locale    string    `db:"locale"`
	CreatedAt time.Time `db:"created_at"`
}

const versionColumns = "app_id, name, version, revision, content, locale, created_at"

func (po versionPO) domain() (catalog.Version, error) {
	v := catalog.Version{App: po.App, Name: po.Name, Number: po.Version, Locale: po.Locale, Revision: po.Revision, CreateTime: po.CreatedAt.UTC()}
	return v, json.Unmarshal(po.Content, &v.Content)
}

// AddVersion stores a new version.
func (s *Store) AddVersion(ctx context.Context, v catalog.Version) error {
	content, err := json.Marshal(v.Content)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, "INSERT INTO template_versions ("+versionColumns+") VALUES (@app, @name, @version, @revision, @content::jsonb, @locale, @created)",
		cask.Args{"app": v.App, "name": v.Name, "version": v.Number, "revision": v.Revision, "content": string(content), "locale": v.Locale, "created": v.CreateTime})
	return err
}

func (s *Store) version(ctx context.Context, where string, args cask.Args) (catalog.Version, error) {
	po, err := s.db.Get[versionPO](ctx, "SELECT "+versionColumns+" FROM template_versions WHERE app_id = @app AND name = @name AND "+where, args)
	if errors.Is(err, cask.ErrNotFound) {
		return catalog.Version{}, notify.ErrUnknownVersion
	}
	if err != nil {
		return catalog.Version{}, err
	}
	return po.domain()
}

// Version returns a version, or notify.ErrUnknownVersion.
func (s *Store) Version(ctx context.Context, app, name string, number int) (catalog.Version, error) {
	return s.version(ctx, "version = @version", cask.Args{"app": app, "name": name, "version": number})
}

// VersionOf returns the version published from a revision of the draft, or
// notify.ErrUnknownVersion.
func (s *Store) VersionOf(ctx context.Context, app, name string, revision int64) (catalog.Version, error) {
	return s.version(ctx, "revision = @revision", cask.Args{"app": app, "name": name, "revision": revision})
}

// Versions lists up to limit versions, the newest first, before a number
// unless it is 0, without their texts.
func (s *Store) Versions(ctx context.Context, app, name string, before, limit int) ([]catalog.Version, error) {
	pos, err := s.db.List[versionPO](ctx, "SELECT "+strings.Replace(versionColumns, "content", "content - 'texts' AS content", 1)+` FROM template_versions
		WHERE app_id = @app AND name = @name AND (@before = 0 OR version < @before) ORDER BY version DESC LIMIT @limit`,
		cask.Args{"app": app, "name": name, "before": before, "limit": limit})
	if err != nil {
		return nil, err
	}
	out := make([]catalog.Version, len(pos))
	for i, po := range pos {
		if out[i], err = po.domain(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// SetTemplateLocale sets the locale that every published version of an app's
// templates is complete in, for an import.
func (s *Store) SetTemplateLocale(ctx context.Context, app, locale string) error {
	_, err := s.db.Exec(ctx, "UPDATE template_versions SET locale = @locale WHERE app_id = @app", cask.Args{"app": app, "locale": locale})
	return err
}

// PinTemplate gives the notifications that a template outside the database
// worded to a version of the app's own, for an import: what waits is still to
// be worded.
func (s *Store) PinTemplate(ctx context.Context, app, name string, version int) error {
	_, err := s.db.Exec(ctx, `
		UPDATE notifications SET template_version = @version
		WHERE app_id = @app AND template = @name AND template_version = 0`, cask.Args{"app": app, "name": name, "version": version})
	return err
}
