package rpc

import (
	"context"
	"encoding/base64"
	"maps"
	"slices"
	"strconv"
	"strings"

	bellv1 "github.com/luminyra/bell/api/gen/go/bell/v1"
	"github.com/luminyra/bell/internal/application/catalog"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/glot"
)

// Templates implements TemplateService.
type Templates struct {
	bellv1.UnimplementedTemplateServiceServer
	Service *catalog.Service
	Auth    *Auth
}

// template returns t for a response, with its problems.
func (s *Templates) template(t catalog.Template, err error) (*bellv1.Template, error) {
	return withProblems(s.Service, t, err)
}

func withProblems(service *catalog.Service, t catalog.Template, err error) (*bellv1.Template, error) {
	if err != nil {
		return nil, err
	}
	out := templateOf(t)
	out.Problems = service.Problems(t.App, t.Name, t.Content)
	return out, nil
}

func (s *Templates) CreateTemplate(ctx context.Context, r *bellv1.CreateTemplateRequest) (*bellv1.Template, error) {
	app, err := s.Auth.Admin(ctx)
	if err != nil {
		return nil, err
	}
	content, err := definition(r.GetContent())
	if err != nil {
		return nil, err
	}
	return s.template(s.Service.Create(ctx, app, r.GetName(), content))
}

func (s *Templates) UpdateTemplate(ctx context.Context, r *bellv1.UpdateTemplateRequest) (*bellv1.Template, error) {
	app, err := s.Auth.Admin(ctx)
	if err != nil {
		return nil, err
	}
	content, err := definition(r.GetContent())
	if err != nil {
		return nil, err
	}
	return s.template(s.Service.Update(ctx, app, r.GetName(), r.GetRevision(), content))
}

func (s *Templates) GetTemplate(ctx context.Context, r *bellv1.GetTemplateRequest) (*bellv1.Template, error) {
	app, err := s.Auth.Admin(ctx)
	if err != nil {
		return nil, err
	}
	return s.template(s.Service.Get(ctx, app, r.GetName()))
}

func (s *Templates) ListTemplates(ctx context.Context, r *bellv1.ListTemplatesRequest) (*bellv1.ListTemplatesResponse, error) {
	app, err := s.Auth.Admin(ctx)
	if err != nil {
		return nil, err
	}
	return listTemplates(ctx, s.Service, app, r.GetPageSize(), r.GetPageToken())
}

func listTemplates(ctx context.Context, service *catalog.Service, app string, size int32, token string) (*bellv1.ListTemplatesResponse, error) {
	after, err := after(token)
	if err != nil {
		return nil, err
	}
	page, err := service.List(ctx, app, int(size), after)
	if err != nil {
		return nil, err
	}
	out := &bellv1.ListTemplatesResponse{NextPageToken: afterToken(page.Next)}
	for _, t := range page.Templates {
		out.Templates = append(out.Templates, templateOf(t))
	}
	return out, nil
}

func (s *Templates) PreviewTemplate(ctx context.Context, r *bellv1.PreviewTemplateRequest) (*bellv1.PreviewTemplateResponse, error) {
	app, err := s.Auth.Admin(ctx)
	if err != nil {
		return nil, err
	}
	return previewTemplate(ctx, s.Service, catalog.PreviewTemplate{App: app, Name: r.GetName(), Version: int(r.GetVersion()), Locale: r.GetLocale(), Data: r.GetData()})
}

func previewTemplate(ctx context.Context, service *catalog.Service, q catalog.PreviewTemplate) (*bellv1.PreviewTemplateResponse, error) {
	p, err := service.Preview(ctx, q)
	if err != nil {
		return nil, err
	}
	out := &bellv1.PreviewTemplateResponse{Locale: p.Locale, Problems: p.Problems}
	for _, c := range p.Channels {
		out.Channels = append(out.Channels, &bellv1.ChannelPreview{
			Channel: channels[c.Channel], Subject: c.Content.Subject, Text: c.Content.Text, Html: c.Content.HTML,
			Title: c.Content.Title, Body: c.Content.Body, ProviderTemplate: c.Template, ProviderParams: c.Params, Error: c.Error,
		})
	}
	return out, nil
}

func (s *Templates) PublishTemplate(ctx context.Context, r *bellv1.PublishTemplateRequest) (*bellv1.Template, error) {
	app, err := s.Auth.Admin(ctx)
	if err != nil {
		return nil, err
	}
	return s.template(s.Service.Publish(ctx, app, r.GetName(), r.GetRevision()))
}

func (s *Templates) RollbackTemplate(ctx context.Context, r *bellv1.RollbackTemplateRequest) (*bellv1.Template, error) {
	app, err := s.Auth.Admin(ctx)
	if err != nil {
		return nil, err
	}
	return s.template(s.Service.Rollback(ctx, app, r.GetName(), int(r.GetVersion())))
}

func (s *Templates) ListTemplateVersions(ctx context.Context, r *bellv1.ListTemplateVersionsRequest) (*bellv1.ListTemplateVersionsResponse, error) {
	app, err := s.Auth.Admin(ctx)
	if err != nil {
		return nil, err
	}
	return listVersions(ctx, s.Service, app, r.GetName(), r.GetPageSize(), r.GetPageToken())
}

func listVersions(ctx context.Context, service *catalog.Service, app, name string, size int32, pageToken string) (*bellv1.ListTemplateVersionsResponse, error) {
	token, err := after(pageToken)
	if err != nil {
		return nil, err
	}
	before := 0
	if token != "" {
		if before, err = strconv.Atoi(token); err != nil || before < 1 {
			return nil, errPageToken
		}
	}
	page, err := service.Versions(ctx, app, name, int(size), before)
	if err != nil {
		return nil, err
	}
	out := &bellv1.ListTemplateVersionsResponse{}
	if page.Next > 0 {
		out.NextPageToken = afterToken(strconv.Itoa(page.Next))
	}
	for _, v := range page.Versions {
		out.Versions = append(out.Versions, versionOf(v, page.Live))
	}
	return out, nil
}

func (s *Templates) GetTemplateVersion(ctx context.Context, r *bellv1.GetTemplateVersionRequest) (*bellv1.TemplateVersion, error) {
	app, err := s.Auth.Admin(ctx)
	if err != nil {
		return nil, err
	}
	return getVersion(ctx, s.Service, app, r.GetName(), int(r.GetVersion()))
}

func getVersion(ctx context.Context, service *catalog.Service, app, name string, version int) (*bellv1.TemplateVersion, error) {
	t, err := service.Get(ctx, app, name)
	if err != nil {
		return nil, err
	}
	v, err := service.Version(ctx, app, name, version)
	if err != nil {
		return nil, err
	}
	out := versionOf(v, t.Live)
	out.Problems = service.Problems(app, v.Name, v.Content)
	return out, nil
}

// The page token is what the next page comes after.
func afterToken(after string) string { return base64.RawURLEncoding.EncodeToString([]byte(after)) }

var errPageToken = notify.Invalid("page_token", "The page token is invalid.")

func after(token string) (string, error) {
	b, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || strings.ContainsRune(string(b), 0) {
		return "", errPageToken
	}
	return strings.ToValidUTF8(string(b), ""), nil
}

func number(n int) int32 { return int32(min(n, 1<<30)) } //nolint:gosec // Bounded.

func templateOf(t catalog.Template) *bellv1.Template {
	return &bellv1.Template{
		Name: t.Name, Content: contentOf(t.Content), Revision: t.Revision, LiveVersion: number(t.Live), LatestVersion: number(t.Latest),
		CreateTime: timestamp(t.CreateTime), UpdateTime: timestamp(t.UpdateTime),
	}
}

func versionOf(v catalog.Version, live int) *bellv1.TemplateVersion {
	return &bellv1.TemplateVersion{
		Name: v.Name, Version: number(v.Number), Content: contentOf(v.Content), Revision: v.Revision, Live: v.Number == live,
		CreateTime: timestamp(v.CreateTime),
	}
}

func contentOf(d templates.Definition) *bellv1.TemplateContent {
	out := &bellv1.TemplateContent{Category: d.Category}
	for _, c := range d.Channels {
		out.Channels = append(out.Channels, channels[c])
	}
	for _, c := range slices.Sorted(maps.Keys(d.Fallback)) {
		out.Fallbacks = append(out.Fallbacks, &bellv1.TemplateFallback{Channel: channels[c], Fallback: channels[d.Fallback[c]]})
	}
	if d.SMS.Template != "" || len(d.SMS.Params) > 0 {
		out.Sms = &bellv1.SmsTemplate{Template: d.SMS.Template, Params: d.SMS.Params}
	}
	if w := d.WeChat; w.Template != "" || len(w.Params) > 0 || w.URL != "" {
		out.Wechat = &bellv1.WechatTemplate{Template: w.Template, Params: w.Params, Url: w.URL}
	}
	for _, locale := range slices.Sorted(maps.Keys(d.Texts)) {
		for _, c := range slices.Sorted(maps.Keys(d.Texts[locale])) {
			t := d.Texts[locale][c]
			out.Texts = append(out.Texts, &bellv1.TemplateText{
				Locale: locale, Channel: channels[c], Subject: t.Subject, Text: t.Text, Html: t.HTML, Title: t.Title, Body: t.Body,
			})
		}
	}
	return out
}

// definition returns the content of a request. It refuses what the database
// could not give back as it was written: unknown channels and locales, and
// entries that repeat.
func definition(c *bellv1.TemplateContent) (templates.Definition, error) {
	d := templates.Definition{
		Category: c.GetCategory(),
		SMS:      templates.SMSTemplate{Template: c.GetSms().GetTemplate(), Params: c.GetSms().GetParams()},
		WeChat:   templates.WeChatTemplate{Template: c.GetWechat().GetTemplate(), Params: c.GetWechat().GetParams(), URL: c.GetWechat().GetUrl()},
	}
	for _, x := range c.GetChannels() {
		ch := channelOf(x)
		if ch == "" || slices.Contains(d.Channels, ch) {
			return d, notify.Invalid("content.channels", "Each channel must be a known one, listed once.")
		}
		d.Channels = append(d.Channels, ch)
	}
	for _, f := range c.GetFallbacks() {
		from, to := channelOf(f.GetChannel()), channelOf(f.GetFallback())
		if _, again := d.Fallback[from]; from == "" || to == "" || again {
			return d, notify.Invalid("content.fallbacks", "Each fallback must name two known channels, and each channel has one at most.")
		}
		if d.Fallback == nil {
			d.Fallback = map[notify.Channel]notify.Channel{}
		}
		d.Fallback[from] = to
	}
	for _, t := range c.GetTexts() {
		locale, ok := glot.Canonical(t.GetLocale())
		ch := channelOf(t.GetChannel())
		if !ok || ch == "" {
			return d, notify.Invalid("content.texts", "Each text needs a language tag such as zh-CN and a known channel.")
		}
		if _, again := d.Texts[locale][ch]; again {
			return d, notify.Invalid("content.texts", "The texts of "+string(ch)+" in "+locale+" are given twice.")
		}
		if d.Texts == nil {
			d.Texts = map[string]map[notify.Channel]templates.Text{}
		}
		if d.Texts[locale] == nil {
			d.Texts[locale] = map[notify.Channel]templates.Text{}
		}
		d.Texts[locale][ch] = templates.Text{Subject: t.GetSubject(), Text: t.GetText(), HTML: t.GetHtml(), Title: t.GetTitle(), Body: t.GetBody()}
	}
	return d, nil
}
