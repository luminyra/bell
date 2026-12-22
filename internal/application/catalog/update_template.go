package catalog

import (
	"context"

	"github.com/luminyra/bell/internal/application/audit"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
)

// UpdateTemplate replaces the draft of a template that is still at Revision,
// or returns notify.ErrTemplateChanged. What is live stays. The same update
// made again, as after a lost answer, returns the template as it is.
type UpdateTemplate struct {
	App      string
	Name     string
	Revision int64
	Content  templates.Definition
}

// Validate checks that the content can be stored.
func (c UpdateTemplate) Validate() error {
	if c.Revision < 1 {
		return notify.Invalid("revision", "Name the revision that you read.")
	}
	return checkContent(c.Content)
}

type updateTemplate struct{ s *Service }

func (h updateTemplate) Handle(ctx context.Context, c UpdateTemplate) (Template, error) {
	t, err := h.s.Store.Template(ctx, c.App, c.Name, true)
	if err != nil {
		return Template{}, err
	}
	unchanged := same(t.Content, c.Content)
	switch {
	case unchanged && (t.Revision == c.Revision || t.Revision == c.Revision+1):
		return t, nil
	case t.Revision != c.Revision:
		return Template{}, notify.ErrTemplateChanged
	}
	t.Content, t.Revision, t.UpdateTime = c.Content, t.Revision+1, h.s.now()
	if err := h.s.Store.SaveTemplate(ctx, t); err != nil {
		return Template{}, err
	}
	return t, h.s.audit(ctx, t, audit.UpdateTemplate, map[string]any{"revision": t.Revision})
}

// Update replaces the draft of a template that is still at revision.
func (s *Service) Update(ctx context.Context, app, name string, revision int64, content templates.Definition) (Template, error) {
	return s.useCases().update.Handle(ctx, UpdateTemplate{App: app, Name: name, Revision: revision, Content: content})
}
