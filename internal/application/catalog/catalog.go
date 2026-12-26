// Package catalog is the use cases of the templates that an app keeps in the
// database: writing them as drafts, previewing them with sample data,
// publishing them as numbered versions and rolling back to one. It also
// finds the template that words a notification, for package notifications.
//
// An app's template in the database takes the place of the built-in template
// of the same name, texts included, for that app and while a version of it is
// live. A draft words nothing until it is published. A
// published version never changes, so the replicas keep the versions they
// read in memory; which one is live is read from the database each time.
package catalog

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/luminyra/bell/internal/application/audit"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/writ"
)

// The limits of templates in the database.
const (
	// MaxTemplates bounds the templates of an app.
	MaxTemplates = 500
	// MaxContent bounds the size of a template with its texts, as JSON.
	MaxContent = 256 << 10
	// DefaultPageSize and MaxPageSize are the sizes of pages of templates
	// and versions.
	DefaultPageSize = 50
	MaxPageSize     = 100

	// maxCached bounds the versions a replica keeps in memory.
	maxCached = 200
)

// Template is an app's template in the database, with its draft.
type Template struct {
	App     string
	Name    string
	Content templates.Definition
	// Revision counts the changes of the draft, from 1.
	Revision int64
	// Live is the published version that words notifications, 0 for none,
	// and Latest the last one published.
	Live, Latest int
	CreateTime   time.Time
	UpdateTime   time.Time
}

// Version is a published version of a template.
type Version struct {
	App     string
	Name    string
	Number  int
	Content templates.Definition
	// Locale is the default locale it was published with, which words what
	// its other locales lack.
	Locale string
	// Revision is that of the draft it was published from.
	Revision   int64
	CreateTime time.Time
}

// Store keeps templates and their versions.
type Store interface {
	Tx(ctx context.Context, fn func(ctx context.Context) error) error
	// CreateTemplate stores a new template, or returns
	// notify.ErrTemplateExists.
	CreateTemplate(ctx context.Context, t Template) error
	// Template returns a template, or notify.ErrUnknownTemplate. lock keeps
	// others from changing it until the transaction of ctx ends.
	Template(ctx context.Context, app, name string, lock bool) (Template, error)
	// Templates lists up to limit templates of app by name, after a name,
	// without their texts.
	Templates(ctx context.Context, app, after string, limit int) ([]Template, error)
	CountTemplates(ctx context.Context, app string) (int, error)
	// SaveTemplate updates a template that the transaction has locked.
	SaveTemplate(ctx context.Context, t Template) error
	// LiveVersion returns the number of the live version of a template, 0
	// for one that has none or does not exist.
	LiveVersion(ctx context.Context, app, name string) (int, error)
	AddVersion(ctx context.Context, v Version) error
	// Version returns a version, or notify.ErrUnknownVersion.
	Version(ctx context.Context, app, name string, number int) (Version, error)
	// VersionOf returns the version published from a revision of the draft,
	// or notify.ErrUnknownVersion.
	VersionOf(ctx context.Context, app, name string, revision int64) (Version, error)
	// Versions lists up to limit versions, the newest first, before a number
	// unless it is 0, without their texts.
	Versions(ctx context.Context, app, name string, before, limit int) ([]Version, error)
}

// Service is the use cases.
type Service struct {
	Store Store
	// Builtin are the templates that come with bell.
	Builtin *templates.Set
	// Base returns the default locale and the categories of an app's
	// templates. Nil gives every app those of Builtin.
	Base func(app string) templates.Base
	// ConsoleApp is the app that operators sign in to, which has the built-in
	// templates alone: whoever words what operators are told could send them to
	// a page of their own.
	ConsoleApp string
	// Layers are the outermost layers of every use case.
	Layers []writ.Layer
	// Commit runs each command in a transaction. Nil runs it in one of the
	// Store.
	Commit writ.Layer
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// Audit records each change in the transaction that makes it, by whom
	// the wake.Origin in the context names. Nil records nothing.
	Audit  audit.Recorder
	Logger *slog.Logger

	once sync.Once
	uc   useCases

	mu     sync.Mutex
	cached map[key]templates.Resolved
}

type key struct {
	app, name string
	version   int
}

var _ notifications.Templates = (*Service)(nil)

type useCases struct {
	create   writ.Command[CreateTemplate, Template]
	update   writ.Command[UpdateTemplate, Template]
	publish  writ.Command[PublishTemplate, Template]
	rollback writ.Command[RollbackTemplate, Template]

	get      writ.Query[GetTemplate, Template]
	list     writ.Query[ListTemplates, TemplatePage]
	preview  writ.Query[PreviewTemplate, Preview]
	version  writ.Query[GetVersion, Version]
	versions writ.Query[ListVersions, VersionPage]
}

func (s *Service) useCases() *useCases {
	s.once.Do(func() {
		commit := s.Commit
		if commit == nil {
			commit = writ.Transaction(s.Store)
		}
		writes := append(slices.Clone(s.Layers), writ.Validate(), commit)
		reads := append(slices.Clone(s.Layers), writ.Validate())
		s.uc = useCases{
			create:   writ.NewCommand("templates.Create", createTemplate{s}, writes...),
			update:   writ.NewCommand("templates.Update", updateTemplate{s}, writes...),
			publish:  writ.NewCommand("templates.Publish", publishTemplate{s}, writes...),
			rollback: writ.NewCommand("templates.Rollback", rollbackTemplate{s}, writes...),

			get:      writ.NewQuery("templates.Get", writ.Func[GetTemplate, Template](s.getTemplate), reads...),
			list:     writ.NewQuery("templates.List", writ.Func[ListTemplates, TemplatePage](s.listTemplates), reads...),
			preview:  writ.NewQuery("templates.Preview", writ.Func[PreviewTemplate, Preview](s.previewTemplate), reads...),
			version:  writ.NewQuery("templates.GetVersion", writ.Func[GetVersion, Version](s.getVersion), reads...),
			versions: writ.NewQuery("templates.ListVersions", writ.Func[ListVersions, VersionPage](s.listVersions), reads...),
		}
	})
	return &s.uc
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) logger() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

// base returns the default locale and the categories of app.
func (s *Service) base(app string) templates.Base {
	if s.Base == nil {
		return templates.Base{}
	}
	return s.Base(app)
}

// Locale returns the default locale of app.
func (s *Service) Locale(app string) string {
	return cmp.Or(s.base(app).Locale, s.Builtin.Locale())
}

// compile returns content as app's template named name, and its problems.
func (s *Service) compile(app, name string, content templates.Definition) (templates.Resolved, []error) {
	return s.Builtin.For(s.base(app)).Compile(name, content)
}

// Category returns the category of app named name, without a name when the
// app has none of that name.
func (s *Service) Category(app, name string) templates.Category {
	return s.Builtin.For(s.base(app)).Category(name)
}

// Categories returns the categories of app, the built-in ones included, by
// name.
func (s *Service) Categories(app string) []templates.Category {
	return s.Builtin.For(s.base(app)).Categories()
}

func (s *Service) builtinOnly(app string) bool { return app != "" && app == s.ConsoleApp }

// Live returns the live version of app's template named name, else the
// built-in template.
func (s *Service) Live(ctx context.Context, app, name string) (templates.Resolved, error) {
	if s.builtinOnly(app) {
		return s.At(ctx, app, name, 0)
	}
	version, err := s.Store.LiveVersion(ctx, app, name)
	if err != nil {
		return templates.Resolved{}, err
	}
	return s.At(ctx, app, name, version)
}

// At returns a version of app's template named name, or the built-in one for
// version 0.
func (s *Service) At(ctx context.Context, app, name string, version int) (templates.Resolved, error) {
	now := s.Builtin.For(s.base(app))
	if version == 0 || s.builtinOnly(app) {
		return now.At(ctx, app, name, 0)
	}
	k := key{app, name, version}
	s.mu.Lock()
	r, ok := s.cached[k]
	s.mu.Unlock()
	if ok {
		r.Set = r.Recategorized(now)
		return r, nil
	}
	v, err := s.Store.Version(ctx, app, name, version)
	if err != nil {
		return templates.Resolved{}, err
	}
	base := s.base(app)
	base.Locale = v.Locale
	r, problems := s.Builtin.For(base).Compile(name, v.Content)
	if len(problems) > 0 {
		// It was sound when published: its category has gone since.
		s.logger().WarnContext(ctx, "published template has problems", slog.String("app", app), slog.String("template", name),
			slog.Int("version", version), slog.Any("error", errors.Join(problems...)))
	}
	if r.Set == nil {
		return r, notify.ErrUnknownTemplate
	}
	r.Version = version
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cached == nil {
		s.cached = map[key]templates.Resolved{}
	}
	for old := range s.cached {
		if len(s.cached) < maxCached {
			break
		}
		delete(s.cached, old)
	}
	s.cached[k] = r
	return r, nil
}

// audit records that action succeeded on t, in the transaction of ctx.
func (s *Service) audit(ctx context.Context, t Template, action string, attrs map[string]any) error {
	return audit.Record(ctx, s.Audit, t.App, action, audit.Template, t.Name, attrs)
}

// Problems returns what keeps content from being published as app's template
// named name.
func (s *Service) Problems(app, name string, content templates.Definition) []string {
	_, problems := s.compile(app, name, content)
	out := make([]string, len(problems))
	for i, p := range problems {
		out[i] = p.Error()
	}
	return out
}

var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,99}$`)

// checkName checks the name of a new template.
func checkName(name string) error {
	if !validName.MatchString(name) {
		return notify.Invalid("name", "The name must be 1 to 100 lower-case letters, digits, dots, hyphens and underscores, and start with a letter or digit.")
	}
	if notify.WardMail(name) {
		return notify.Invalid("name", "Names with ward.mail. are those of ward's own mail.")
	}
	return nil
}

// checkContent checks that content can be stored, not that it can be
// published.
func checkContent(content templates.Definition) error {
	data, err := json.Marshal(content)
	if err != nil {
		return err
	}
	if len(data) > MaxContent {
		return notify.Invalid("content", "The template is larger than 256 KiB.")
	}
	if bytes.Contains(data, []byte(`\u0000`)) {
		return notify.Invalid("content", "The template must not hold NUL characters.")
	}
	return nil
}

// same reports whether a and b are equal, however their empty parts are
// written.
func same(a, b templates.Definition) bool {
	x, err1 := json.Marshal(a)
	y, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && bytes.Equal(x, y)
}

// unpublishable is the error of a template with problems.
func unpublishable(problems []error) error {
	lines := make([]string, len(problems))
	for i, p := range problems {
		lines[i] = p.Error()
	}
	return notify.Invalid("content", "The template cannot be published: "+strings.Join(lines, "; ")+".")
}

// pageSize returns the size of a page asked for as n, or an error.
func pageSize(n int) (int, error) {
	if n < 0 || n > MaxPageSize {
		return 0, notify.Invalid("page_size", "The page size must be from 0 to 100.")
	}
	if n == 0 {
		return DefaultPageSize, nil
	}
	return n, nil
}
