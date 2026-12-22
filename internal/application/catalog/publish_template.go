package catalog

import (
	"context"
	"errors"

	"github.com/luminyra/bell/internal/application/audit"
	"github.com/luminyra/bell/internal/domain/notify"
)

// PublishTemplate makes the draft of a template at Revision a version, the
// next number, and that version live. The draft must be sound, as a template
// of the configuration must, and still be at Revision, else it is
// notify.ErrTemplateChanged. A revision published before gets no second
// version: its own becomes live again.
type PublishTemplate struct {
	App      string
	Name     string
	Revision int64
}

// Validate checks that a revision is named.
func (c PublishTemplate) Validate() error {
	if c.Revision < 1 {
		return notify.Invalid("revision", "Name the revision that you previewed.")
	}
	return nil
}

type publishTemplate struct{ s *Service }

func (h publishTemplate) Handle(ctx context.Context, c PublishTemplate) (Template, error) {
	t, err := h.s.Store.Template(ctx, c.App, c.Name, true)
	if err != nil {
		return Template{}, err
	}
	if t.Revision != c.Revision {
		return Template{}, notify.ErrTemplateChanged
	}
	if _, problems := h.s.Files.Compile(t.Name, t.Content); len(problems) > 0 {
		return Template{}, unpublishable(problems)
	}
	now := h.s.now()
	v, err := h.s.Store.VersionOf(ctx, t.App, t.Name, t.Revision)
	switch {
	case errors.Is(err, notify.ErrUnknownTemplate):
		t.Latest++
		v = Version{App: t.App, Name: t.Name, Number: t.Latest, Content: t.Content, Revision: t.Revision, CreateTime: now}
		if err := h.s.Store.AddVersion(ctx, v); err != nil {
			return Template{}, err
		}
	case err != nil:
		return Template{}, err
	case t.Live == v.Number:
		return t, nil
	}
	from := t.Live
	t.Live, t.UpdateTime = v.Number, now
	if err := h.s.Store.SaveTemplate(ctx, t); err != nil {
		return Template{}, err
	}
	return t, h.s.audit(ctx, t, audit.PublishTemplate, map[string]any{"revision": t.Revision, "version": t.Live, "previous": from})
}

// Publish makes the draft of a template at revision a live version.
func (s *Service) Publish(ctx context.Context, app, name string, revision int64) (Template, error) {
	return s.useCases().publish.Handle(ctx, PublishTemplate{App: app, Name: name, Revision: revision})
}
