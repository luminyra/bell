package catalog

import (
	"context"
	"maps"
	"slices"

	"github.com/luminyra/bell/internal/adapter/templates"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/domain/notify"
)

// GetTemplate reads a template with its draft.
type GetTemplate struct{ App, Name string }

func (s *Service) getTemplate(ctx context.Context, q GetTemplate) (Template, error) {
	return s.Store.Template(ctx, q.App, q.Name, false)
}

// Get returns a template of app with its draft.
func (s *Service) Get(ctx context.Context, app, name string) (Template, error) {
	return s.useCases().get.Handle(ctx, GetTemplate{App: app, Name: name})
}

// ListTemplates reads a page of an app's templates by name, after the name
// After.
type ListTemplates struct {
	App   string
	Size  int
	After string
}

// TemplatePage is a page of templates. Next is the After of the next page,
// empty on the last.
type TemplatePage struct {
	Templates []Template
	Next      string
}

func (s *Service) listTemplates(ctx context.Context, q ListTemplates) (TemplatePage, error) {
	size, err := pageSize(q.Size)
	if err != nil {
		return TemplatePage{}, err
	}
	list, err := s.Store.Templates(ctx, q.App, q.After, size+1)
	if err != nil || len(list) <= size {
		return TemplatePage{Templates: list}, err
	}
	return TemplatePage{Templates: list[:size], Next: list[size-1].Name}, nil
}

// List lists a page of the templates of app by name.
func (s *Service) List(ctx context.Context, app string, size int, after string) (TemplatePage, error) {
	return s.useCases().list.Handle(ctx, ListTemplates{App: app, Size: size, After: after})
}

// GetVersion reads a published version.
type GetVersion struct {
	App     string
	Name    string
	Version int
}

func (s *Service) getVersion(ctx context.Context, q GetVersion) (Version, error) {
	return s.Store.Version(ctx, q.App, q.Name, q.Version)
}

// Version returns a published version of a template of app.
func (s *Service) Version(ctx context.Context, app, name string, version int) (Version, error) {
	return s.useCases().version.Handle(ctx, GetVersion{App: app, Name: name, Version: version})
}

// ListVersions reads a page of a template's versions, the newest first,
// before the version Before.
type ListVersions struct {
	App    string
	Name   string
	Size   int
	Before int
}

// VersionPage is a page of versions. Next is the Before of the next page, 0
// on the last. Live is the live version.
type VersionPage struct {
	Versions []Version
	Next     int
	Live     int
}

func (s *Service) listVersions(ctx context.Context, q ListVersions) (VersionPage, error) {
	size, err := pageSize(q.Size)
	if err != nil {
		return VersionPage{}, err
	}
	t, err := s.Store.Template(ctx, q.App, q.Name, false)
	if err != nil {
		return VersionPage{}, err
	}
	list, err := s.Store.Versions(ctx, q.App, q.Name, q.Before, size+1)
	if err != nil || len(list) <= size {
		return VersionPage{Versions: list, Live: t.Live}, err
	}
	return VersionPage{Versions: list[:size], Next: list[size-1].Number, Live: t.Live}, nil
}

// Versions lists a page of the versions of a template, the newest first.
func (s *Service) Versions(ctx context.Context, app, name string, size, before int) (VersionPage, error) {
	return s.useCases().versions.Handle(ctx, ListVersions{App: app, Name: name, Size: size, Before: before})
}

// PreviewTemplate words a template with sample data as a notification would
// be, and sends nothing: its draft, or a published Version when that is not
// 0.
type PreviewTemplate struct {
	App     string
	Name    string
	Version int
	// Locale is the language to word it in; one that the template does not
	// have gives the default.
	Locale string
	Data   map[string]string
}

// Validate checks the version and the size of the data.
func (q PreviewTemplate) Validate() error {
	if q.Version < 0 {
		return notify.Invalid("version", "The version must not be negative.")
	}
	return notifications.CheckData(q.Data)
}

// Preview is a template worded with sample data.
type Preview struct {
	// Locale is the language it is worded in.
	Locale string
	// Channels are what each channel that the template reaches would send.
	Channels []ChannelPreview
	// Problems keep the template from being published.
	Problems []string
}

// ChannelPreview is what a channel would send.
type ChannelPreview struct {
	Channel notify.Channel
	Content templates.Content
	// Template and Params are the provider's template of a text or a WeChat
	// message and its parameters, when there is one.
	Template string
	Params   map[string]string
	// Error says why the channel cannot be worded, such as a value that the
	// data lacks.
	Error string
}

func (s *Service) previewTemplate(ctx context.Context, q PreviewTemplate) (Preview, error) {
	var content templates.Definition
	if q.Version > 0 {
		v, err := s.Store.Version(ctx, q.App, q.Name, q.Version)
		if err != nil {
			return Preview{}, err
		}
		content = v.Content
	} else {
		t, err := s.Store.Template(ctx, q.App, q.Name, false)
		if err != nil {
			return Preview{}, err
		}
		content = t.Content
	}
	r, problems := s.Files.Compile(q.Name, content)
	var out Preview
	for _, p := range problems {
		out.Problems = append(out.Problems, p.Error())
	}
	if r.Set == nil {
		return out, nil
	}
	out.Locale = r.Locale(q.Locale)
	for _, c := range r.Reachable(r.Template) {
		if !c.Valid() {
			continue
		}
		p := ChannelPreview{Channel: c}
		data := maps.Clone(q.Data)
		if data == nil {
			data = map[string]string{}
		}
		var err error
		if p.Content, err = r.Render(out.Locale, r.Template, c, data); err != nil {
			p.Content, p.Error = templates.Content{}, err.Error()
		}
		switch t := r.Template; c {
		case notify.SMS:
			if t.SMS.Template != "" {
				p.Template, p.Params = t.SMS.Template, map[string]string{}
				for _, name := range t.SMS.Params {
					p.Params[name] = data[name]
				}
			}
		case notify.WeChat:
			p.Template, p.Params = t.WeChat.Template, map[string]string{}
			for _, name := range slices.Sorted(maps.Keys(t.WeChat.Params)) {
				value, ok := data[t.WeChat.Params[name]]
				if !ok {
					p.Error = "the data lacks " + t.WeChat.Params[name] + ", the value of " + name
				}
				p.Params[name] = value
			}
		}
		out.Channels = append(out.Channels, p)
	}
	return out, nil
}

// Preview words a template with sample data.
func (s *Service) Preview(ctx context.Context, q PreviewTemplate) (Preview, error) {
	return s.useCases().preview.Handle(ctx, q)
}
