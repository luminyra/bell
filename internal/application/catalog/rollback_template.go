package catalog

import (
	"context"

	"github.com/luminyra/bell/internal/application/audit"
	"github.com/luminyra/bell/internal/domain/notify"
)

// RollbackTemplate makes Version, published before, the live one. Version 0
// makes none live, so that the template of the configuration, if there is
// one, words notifications again. The draft stays as it is.
type RollbackTemplate struct {
	App     string
	Name    string
	Version int
}

// Validate checks the version.
func (c RollbackTemplate) Validate() error {
	if c.Version < 0 {
		return notify.Invalid("version", "The version must not be negative.")
	}
	return nil
}

type rollbackTemplate struct{ s *Service }

func (h rollbackTemplate) Handle(ctx context.Context, c RollbackTemplate) (Template, error) {
	t, err := h.s.Store.Template(ctx, c.App, c.Name, true)
	if err != nil {
		return Template{}, err
	}
	if c.Version > t.Latest {
		return Template{}, notify.ErrUnknownVersion
	}
	if t.Live == c.Version {
		return t, nil
	}
	from := t.Live
	t.Live, t.UpdateTime = c.Version, h.s.now()
	if err := h.s.Store.SaveTemplate(ctx, t); err != nil {
		return Template{}, err
	}
	return t, h.s.audit(ctx, t, audit.RollbackTemplate, map[string]any{"version": t.Live, "previous": from})
}

// Rollback makes version, published before, the live one, or none with 0.
func (s *Service) Rollback(ctx context.Context, app, name string, version int) (Template, error) {
	return s.useCases().rollback.Handle(ctx, RollbackTemplate{App: app, Name: name, Version: version})
}
