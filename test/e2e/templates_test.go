//go:build integration

package e2e

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	bellv1 "github.com/luminyra/bell/api/gen/go/bell/v1"
	"github.com/luminyra/bell/internal/adapter/ward/wardtest"
	bellsdk "github.com/luminyra/bell/sdk/go"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestTemplates edits, previews, publishes and rolls back a template over
// both APIs, and checks what notifications say meanwhile.
func TestTemplates(t *testing.T) {
	t.Parallel()
	e := start(t)
	ctx := t.Context()
	e.user("alice", wardtest.User{})
	admin, err := bellsdk.Dial(bellsdk.ClientConfig{Address: e.addrs["grpc"].String(), Key: adminKey, Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	content := func(title string) *bellv1.TemplateContent {
		return &bellv1.TemplateContent{
			Category: "orders", Channels: []bellv1.Channel{bellv1.Channel_CHANNEL_INBOX},
			Fallbacks: []*bellv1.TemplateFallback{{Channel: bellv1.Channel_CHANNEL_INBOX, Fallback: bellv1.Channel_CHANNEL_WECHAT}},
			Wechat:    &bellv1.WechatTemplate{Template: "TPL", Params: map[string]string{"thing1": "order"}, Url: "link"},
			Sms:       &bellv1.SmsTemplate{Params: []string{"order"}},
			Texts: []*bellv1.TemplateText{
				{Locale: "en", Channel: bellv1.Channel_CHANNEL_INBOX, Title: title}, {Locale: "zh_cn", Channel: bellv1.Channel_CHANNEL_INBOX, Title: "订单 {order}"},
			},
		}
	}
	titles := func() []string {
		t.Helper()
		n, _, err := e.client.Send(ctx, bellsdk.Message{UserID: "alice", Template: "till.subscription.canceled", Channels: []bellsdk.Channel{bellsdk.ChannelInbox}, Data: map[string]string{"plan": "1", "order": "1"}})
		if err != nil {
			t.Fatal(err)
		}
		e.settled(n.GetId()) //nolint:contextcheck // settled takes its context from t.
		page, err := e.client.ListInbox(ctx, "alice", &bellv1.ListInboxRequest{PageSize: 1})
		if err != nil {
			t.Fatal(err)
		}
		return []string{page.GetItems()[0].GetTitle(), strconv.Itoa(int(n.GetTemplateVersion()))}
	}
	if got := titles(); !slices.Equal(got, []string{"Your 1 subscription has ended", "0"}) {
		t.Errorf("the built-in: %q", got)
	}

	d, err := admin.Templates.CreateTemplate(ctx, &bellv1.CreateTemplateRequest{Name: "till.subscription.canceled", Content: content("Parcel {order}")})
	if err != nil || d.GetRevision() != 1 || len(d.GetProblems()) != 0 || d.GetContent().GetTexts()[1].GetLocale() != "zh-CN" ||
		d.GetContent().GetWechat().GetUrl() != "link" || len(d.GetContent().GetFallbacks()) != 1 || len(d.GetContent().GetSms().GetParams()) != 1 {
		t.Fatal(d, err)
	}
	// Over HTTP, with the name's dot and a verb.
	var preview struct {
		Locale   string
		Channels []struct{ Channel, Title, ProviderTemplate string }
	}
	if code := e.call(http.MethodPost, "/v1/templates/till.subscription.canceled:preview", adminKey, map[string]any{"locale": "zh-CN", "data": map[string]string{"order": "9"}}, &preview); code != 200 ||
		preview.Locale != "zh-CN" || len(preview.Channels) != 2 || preview.Channels[0].Title != "订单 9" || preview.Channels[1].ProviderTemplate != "TPL" {
		t.Errorf("preview: %d %+v", code, preview)
	}
	if got := titles(); got[1] != "0" {
		t.Errorf("a draft in use: %q", got)
	}
	var tpl struct {
		LiveVersion, LatestVersion int
		Revision                   string
	}
	if code := e.call(http.MethodPost, "/v1/templates/till.subscription.canceled:publish", adminKey, map[string]any{"revision": "1"}, &tpl); code != 200 || tpl.LiveVersion != 1 {
		t.Fatalf("publish: %d %+v", code, tpl)
	}
	if got := titles(); !slices.Equal(got, []string{"Parcel 1", "1"}) {
		t.Errorf("the database's: %q", got)
	}
	if code := e.call(http.MethodPut, "/v1/templates/till.subscription.canceled", adminKey, map[string]any{"revision": "1", "content": map[string]any{
		"category": "orders", "channels": []string{"CHANNEL_INBOX"}, "texts": []map[string]string{{"locale": "en", "channel": "CHANNEL_INBOX", "title": "Box {order}"}},
	}}, &tpl); code != 200 || tpl.Revision != "2" {
		t.Fatalf("update: %d %+v", code, tpl)
	}
	if _, err := admin.Templates.PublishTemplate(ctx, &bellv1.PublishTemplateRequest{Name: "till.subscription.canceled", Revision: 2}); err != nil {
		t.Fatal(err)
	}
	if got := titles(); !slices.Equal(got, []string{"Box 1", "2"}) {
		t.Errorf("version 2: %q", got)
	}
	var versions struct {
		Versions []struct {
			Version int
			Live    bool
		}
		NextPageToken string
	}
	if code := e.call(http.MethodGet, "/v1/templates/till.subscription.canceled/versions?pageSize=1", adminKey, nil, &versions); code != 200 || len(versions.Versions) != 1 || !versions.Versions[0].Live {
		t.Errorf("versions: %d %+v", code, versions)
	}
	if code := e.call(http.MethodGet, "/v1/templates/till.subscription.canceled/versions?pageToken="+versions.NextPageToken, adminKey, nil, &versions); code != 200 || versions.Versions[0].Version != 1 || versions.Versions[0].Live {
		t.Errorf("versions: %d %+v", code, versions)
	}
	if code := e.call(http.MethodPost, "/v1/templates/till.subscription.canceled:rollback", adminKey, map[string]any{"version": 1}, &tpl); code != 200 || tpl.LiveVersion != 1 {
		t.Errorf("rollback: %d %+v", code, tpl)
	}
	if got := titles(); !slices.Equal(got, []string{"Parcel 1", "1"}) {
		t.Errorf("rolled back: %q", got)
	}
	if v, err := admin.Templates.GetTemplateVersion(ctx, &bellv1.GetTemplateVersionRequest{Name: "till.subscription.canceled", Version: 1}); err != nil || !v.GetLive() || v.GetRevision() != 1 || len(v.GetProblems()) != 0 {
		t.Errorf("version 1: %v %v", v, err)
	}
	if _, err := admin.Templates.RollbackTemplate(ctx, &bellv1.RollbackTemplateRequest{Name: "till.subscription.canceled"}); err != nil {
		t.Error(err)
	}
	if got := titles(); !slices.Equal(got, []string{"Your 1 subscription has ended", "0"}) {
		t.Errorf("withdrawn: %q", got)
	}
	list, err := admin.Templates.ListTemplates(ctx, &bellv1.ListTemplatesRequest{PageSize: 100})
	if err != nil || len(list.GetTemplates()) != 4 || list.GetNextPageToken() != "" || list.GetTemplates()[3].GetLatestVersion() != 2 {
		t.Errorf("list: %v %v", list, err)
	}

	// What is refused, and with which code.
	inbox, unknown := bellv1.Channel_CHANNEL_INBOX, bellv1.Channel(99)
	bad := map[string]*bellv1.TemplateContent{
		"channel":        {Channels: []bellv1.Channel{unknown}},
		"channel twice":  {Channels: []bellv1.Channel{inbox, inbox}},
		"fallback":       {Fallbacks: []*bellv1.TemplateFallback{{Channel: inbox}}},
		"locale":         {Texts: []*bellv1.TemplateText{{Locale: "x y", Channel: inbox}}},
		"the same twice": {Texts: []*bellv1.TemplateText{{Locale: "zh-CN", Channel: inbox}, {Locale: "zh_cn", Channel: inbox}}},
	}
	for name, c := range bad {
		if _, err := admin.Templates.CreateTemplate(ctx, &bellv1.CreateTemplateRequest{Name: "bad", Content: c}); status.Code(err) != codes.InvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	draft, err := admin.Templates.CreateTemplate(ctx, &bellv1.CreateTemplateRequest{Name: "draft", Content: &bellv1.TemplateContent{Category: "none"}})
	if err != nil || len(draft.GetProblems()) == 0 {
		t.Errorf("a draft with problems: %v %v", draft, err)
	}
	for name, c := range map[string]struct {
		call func() error
		want codes.Code
	}{
		"exists": {func() error {
			_, err := admin.Templates.CreateTemplate(ctx, &bellv1.CreateTemplateRequest{Name: "draft"})
			return err
		}, codes.AlreadyExists},
		"changed": {func() error {
			_, err := admin.Templates.UpdateTemplate(ctx, &bellv1.UpdateTemplateRequest{Name: "till.subscription.canceled", Revision: 1, Content: content("x")})
			return err
		}, codes.Aborted},
		"unfit": {func() error {
			_, err := admin.Templates.PublishTemplate(ctx, &bellv1.PublishTemplateRequest{Name: "draft", Revision: 1})
			return err
		}, codes.InvalidArgument},
		"unknown": {func() error {
			_, err := admin.Templates.GetTemplate(ctx, &bellv1.GetTemplateRequest{Name: "none"})
			return err
		}, codes.NotFound},
		"no version": {func() error {
			_, err := admin.Templates.GetTemplateVersion(ctx, &bellv1.GetTemplateVersionRequest{Name: "draft", Version: 1})
			return err
		}, codes.NotFound},
		"a page token": {func() error {
			_, err := admin.Templates.ListTemplateVersions(ctx, &bellv1.ListTemplateVersionsRequest{Name: "draft", PageToken: "eA"})
			return err
		}, codes.InvalidArgument},
		"a backend's key": {func() error {
			_, err := e.client.Templates.ListTemplates(ctx, &bellv1.ListTemplatesRequest{})
			return err
		}, codes.PermissionDenied},
	} {
		if err := c.call(); status.Code(err) != c.want {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Only an admin key may, on every method and path.
	for _, c := range [][2]string{
		{http.MethodPost, "/v1/templates"}, {http.MethodGet, "/v1/templates"}, {http.MethodGet, "/v1/templates/draft"}, {http.MethodPut, "/v1/templates/draft"},
		{http.MethodPost, "/v1/templates/draft:preview"}, {http.MethodPost, "/v1/templates/draft:publish"}, {http.MethodPost, "/v1/templates/draft:rollback"},
		{http.MethodGet, "/v1/templates/draft/versions"}, {http.MethodGet, "/v1/templates/draft/versions/1"},
	} {
		for who, auth := range map[string]string{"a user": e.token("alice"), "a backend": key} {
			var body any
			if c[0] != http.MethodGet {
				body = map[string]any{}
			}
			if code := e.call(c[0], c[1], auth, body, nil); code != http.StatusForbidden {
				t.Errorf("%s %s %s: %d", who, c[0], c[1], code)
			}
		}
	}
	// Another app has nothing of these but what was imported, and its admin key works as a
	// backend's too.
	blog, err := bellsdk.Dial(bellsdk.ClientConfig{Address: e.addrs["grpc"].String(), Key: "bk_adminadminadminadminadminadminblog", Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = blog.Close() }()
	if list, err := blog.Templates.ListTemplates(ctx, &bellv1.ListTemplatesRequest{}); err != nil || len(list.GetTemplates()) != 3 {
		t.Errorf("another app: %v %v", list, err)
	}
	if _, err := blog.UnreadCount(ctx, "bob"); err != nil {
		t.Errorf("an admin key as a backend's: %v", err)
	}
	if strings.Contains(e.log.String(), adminKey) {
		t.Error("the log holds the admin key")
	}
}
