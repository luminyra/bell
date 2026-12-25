package catalog

import (
	"context"
	"fmt"

	"github.com/luminyra/bell/internal/application/audit"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
)

// CreateTemplate stores a new template of App with the draft Content, which
// need not be fit to publish yet. A name that App has in the database is
// notify.ErrTemplateExists; one of the configuration is free.
type CreateTemplate struct {
	App     string
	Name    string
	Content templates.Definition
}

// Validate checks the name and that the content can be stored.
func (c CreateTemplate) Validate() error {
	if err := checkName(c.Name); err != nil {
		return err
	}
	return checkContent(c.Content)
}

type createTemplate struct{ s *Service }

func (h createTemplate) Handle(ctx context.Context, c CreateTemplate) (Template, error) {
	if h.s.builtinOnly(c.App) {
		return Template{}, notify.Invalid("app_id", "Operators sign in to this app. bell words what it tells them, so the app has no templates of its own.")
	}
	n, err := h.s.Store.CountTemplates(ctx, c.App)
	if err != nil {
		return Template{}, err
	}
	if n >= MaxTemplates {
		return Template{}, notify.Invalid("name", fmt.Sprintf("An app has at most %d templates in the database.", MaxTemplates))
	}
	now := h.s.now()
	t := Template{App: c.App, Name: c.Name, Content: c.Content, Revision: 1, CreateTime: now, UpdateTime: now}
	if err := h.s.Store.CreateTemplate(ctx, t); err != nil {
		return Template{}, err
	}
	return t, h.s.audit(ctx, t, audit.CreateTemplate, map[string]any{"revision": t.Revision})
}

// Create stores a new template of app with the draft content.
func (s *Service) Create(ctx context.Context, app, name string, content templates.Definition) (Template, error) {
	return s.useCases().create.Handle(ctx, CreateTemplate{App: app, Name: name, Content: content})
}
