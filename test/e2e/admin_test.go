//go:build integration

package e2e

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	adminv1 "github.com/luminyra/bell/api/gen/go/bell/admin/v1"
	bellv1 "github.com/luminyra/bell/api/gen/go/bell/v1"
	"github.com/luminyra/bell/internal/adapter/sms"
	"github.com/luminyra/bell/internal/adapter/ward/wardtest"
	bellsdk "github.com/luminyra/bell/sdk/go"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// dial opens a bare connection to bell's gRPC API.
func (e *env) dial() *grpc.ClientConn {
	e.t.Helper()
	conn, err := grpc.NewClient(e.addrs["grpc"].String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// TestAdminAccess calls every method of AdminService as everyone who might
// try, and the other services with an operator's token.
func TestAdminAccess(t *testing.T) {
	t.Parallel()
	e := start(t)
	conn := e.dial()
	code := func(token, method string) codes.Code {
		ctx := t.Context()
		if token != "" {
			ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
		}
		// An empty request suits every method: what it lacks comes after the
		// caller is let in.
		return status.Code(conn.Invoke(ctx, method, &emptypb.Empty{}, &emptypb.Empty{}))
	}
	admin, viewer := e.operator("root", "bell.admin"), e.operator("eve", "bell.viewer")
	changes := []string{"ResendDelivery", "CreateTemplate", "UpdateTemplate", "PublishTemplate", "RollbackTemplate", "SendTest",
		"CreateApp", "UpdateApp", "SetWardKey", "DeleteApp", "CreateAppKey", "RevokeAppKey",
		"SaveChannel", "EnableChannel", "DisableChannel", "RollbackChannel", "DeleteChannel", "TestChannel"}
	seen := 0
	for _, m := range adminv1.AdminService_ServiceDesc.Methods {
		method := "/" + adminv1.AdminService_ServiceDesc.ServiceName + "/" + m.MethodName
		for who, token := range map[string]string{"no one": "", "an app": key, "an app's admin": adminKey, "a user": e.token("root"), "nonsense": "x.y.z"} {
			if got := code(token, method); got != codes.Unauthenticated {
				t.Errorf("%s as %s: %s", m.MethodName, who, got)
			}
		}
		for who, token := range map[string]string{
			"no role": e.operator("mallory"), "another role": e.operator("mallory", "admin", "weir.admin"), "a machine": e.operator("machine_1", "bell.admin"),
		} {
			want := codes.PermissionDenied
			if own := slices.Contains([]string{"ListMyInbox", "MarkMyInboxRead", "GetMyNotices", "SetMyNotices"}, m.MethodName); own && who != "a machine" {
				want = codes.OK // of one's own to-dos, such as a report to settle in lark.
			}
			if got := code(token, method); got != want {
				t.Errorf("%s with %s: %s", m.MethodName, who, got)
			}
		}
		denied := code(viewer, method) == codes.PermissionDenied
		if denied != slices.Contains(changes, m.MethodName) {
			t.Errorf("%s as a viewer: denied %v", m.MethodName, denied)
		}
		if denied {
			seen++
		}
		if got := code(admin, method); got == codes.PermissionDenied || got == codes.Unauthenticated || got == codes.Unimplemented || got == codes.Internal || got == codes.Unknown {
			t.Errorf("%s as an admin: %s", m.MethodName, got)
		}
	}
	if seen != len(changes) {
		t.Errorf("%d methods change something, not %d", seen, len(changes))
	}
	// The console's token opens nothing else.
	for _, method := range []string{"/bell.v1.InboxService/ListInbox", "/bell.v1.NotificationService/Send", "/bell.v1.TemplateService/ListTemplates"} {
		if got := code(admin, method); got != codes.Unauthenticated {
			t.Errorf("%s as an operator: %s", method, got)
		}
	}
	var me struct {
		UserID string `json:"userId"`
		Name   string
		Admin  bool
	}
	if c := e.call(http.MethodGet, "/v1/admin/operator", viewer, nil, &me); c != 200 || me.UserID != "eve" || me.Name != "name-of-eve" || me.Admin {
		t.Errorf("operator: %d %+v", c, me)
	}

	// Only pages of the configured origin may call it, and only it.
	preflight := func(origin, path string) (int, http.Header) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodOptions, "http://"+e.addrs["http"].String()+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", origin)
		req.Header.Set("Access-Control-Request-Method", "PUT")
		req.Header.Set("Access-Control-Request-Headers", "authorization,content-type")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode, resp.Header
	}
	const allow = "Access-Control-Allow-Origin"
	if code, h := preflight("https://console.test", "/v1/admin/apps/shop/templates/x"); code != 204 || h.Get(allow) != "https://console.test" {
		t.Errorf("preflight: %d %v", code, h)
	}
	for _, x := range [][2]string{{"https://evil.test", "/v1/admin/operator"}, {"https://console.test", "/v1/inbox"}} {
		if code, h := preflight(x[0], x[1]); code < 400 || h.Get(allow) != "" {
			t.Errorf("preflight of %v: %d %v", x, code, h)
		}
	}
	post := func(origin string) (int, http.Header) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+e.addrs["http"].String()+"/v1/admin/notifications:search", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range map[string]string{"Origin": origin, "Sec-Fetch-Site": "cross-site", "Content-Type": "application/json", "Authorization": "Bearer " + viewer} {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode, resp.Header
	}
	if code, h := post("https://console.test"); code != 200 || h.Get(allow) != "https://console.test" {
		t.Errorf("post: %d %v", code, h)
	}
	if code, h := post("https://evil.test"); code != http.StatusForbidden || h.Get(allow) != "" {
		t.Errorf("post of another origin: %d %v", code, h)
	}
}

// TestAdminOff checks that without console.app there is no AdminService.
func TestAdminOff(t *testing.T) {
	t.Parallel()
	e := startWith(t, "")
	ctx := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+e.operator("root", "bell.admin"))
	if _, err := adminv1.NewAdminServiceClient(e.dial()).GetOperator(ctx, &adminv1.GetOperatorRequest{}); err == nil {
		t.Error("served without a console")
	}
	if c := e.call(http.MethodGet, "/v1/admin/operator", e.operator("root", "bell.admin"), nil, nil); c != http.StatusNotFound {
		t.Errorf("HTTP: %d", c)
	}
	if c := e.mcp(e.operator("root", "bell.admin"), "tools/list", map[string]any{}, nil); c != http.StatusNotFound {
		t.Errorf("MCP: %d", c)
	}
}

// TestAdminNotifications finds, reads and resends notifications.
func TestAdminNotifications(t *testing.T) {
	t.Parallel()
	e := start(t)
	e.user("alice", wardtest.User{Email: "alice@example.com", EmailVerified: true, Phone: "+8613800138000", PhoneVerified: true})
	client := adminv1.NewAdminServiceClient(e.dial())
	as := func(role string) context.Context {
		return metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+e.operator("op-"+role, "bell."+role))
	}
	admin, viewer := as("admin"), as("viewer")

	// alice has no device, and the mail server names her as it refuses.
	e.mail.fail("alice@example.com", errors.Join(refused, errors.New("550 <alice@example.com>: mailbox full, see bob@example.org")))
	e.text.fail("+8613800138000", sms.ErrRefused)
	n, _, err := e.client.Send(t.Context(), bellsdk.Message{
		UserID: "alice", Template: "order.shipped", Channels: []bellsdk.Channel{bellsdk.ChannelEmail},
		Data: map[string]string{"order": "A-1"}, IdempotencyKey: "secret-key",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := states(e.settled(n.GetId())); !slices.Equal(got, []string{"email failed refused", "sms failed refused"}) {
		t.Fatalf("states: %q", got)
	}
	code, _, err := e.client.Send(t.Context(), bellsdk.Message{Phone: "+15005550001", Template: "ward.sms.code", Data: map[string]string{"app": "Shop", "code": "123456", "minutes": "5"}})
	if err != nil {
		t.Fatal(err)
	}
	// The answer and the backend's own reads leave the code out.
	if got := e.settled(code.GetId()); len(code.GetData()) > 0 || len(got.GetData()) > 0 || strings.Contains(got.String(), "123456") {
		t.Errorf("a backend reads a code: %v, %v", code, got)
	}

	search := func(ctx context.Context, r *adminv1.SearchNotificationsRequest) []string {
		t.Helper()
		page, err := client.SearchNotifications(ctx, r)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, x := range page.GetNotifications() {
			ids = append(ids, x.GetNotification().GetId())
			if len(x.GetNotification().GetData()) > 0 {
				t.Error("data in a list")
			}
		}
		return ids
	}
	hour := time.Now().Add(-time.Hour)
	for name, c := range map[string]struct {
		r    *adminv1.SearchNotificationsRequest
		want []string
	}{
		"all":            {&adminv1.SearchNotificationsRequest{}, []string{code.GetId(), n.GetId()}},
		"an app":         {&adminv1.SearchNotificationsRequest{AppId: "blog"}, nil},
		"a user":         {&adminv1.SearchNotificationsRequest{Recipient: " alice "}, []string{n.GetId()}},
		"ward's address": {&adminv1.SearchNotificationsRequest{Recipient: "Alice@Example.com"}, []string{n.GetId()}},
		"a number":       {&adminv1.SearchNotificationsRequest{Recipient: "+15005550001"}, []string{code.GetId()}},
		"no part":        {&adminv1.SearchNotificationsRequest{Recipient: "example.com"}, nil},
		"a template":     {&adminv1.SearchNotificationsRequest{Template: "ward.sms.code"}, []string{code.GetId()}},
		"a state":        {&adminv1.SearchNotificationsRequest{State: bellv1.NotificationState_NOTIFICATION_STATE_FAILED}, nil},
		"failed": {&adminv1.SearchNotificationsRequest{Channel: bellv1.Channel_CHANNEL_SMS, DeliveryState: bellv1.DeliveryState_DELIVERY_STATE_FAILED},
			[]string{n.GetId()}},
		"one delivery": {&adminv1.SearchNotificationsRequest{Channel: bellv1.Channel_CHANNEL_EMAIL, DeliveryState: bellv1.DeliveryState_DELIVERY_STATE_SENT}, nil},
		"since":        {&adminv1.SearchNotificationsRequest{Since: timestamppb.New(hour)}, []string{code.GetId(), n.GetId()}},
		"until":        {&adminv1.SearchNotificationsRequest{Until: timestamppb.New(hour)}, nil},
	} {
		if got := search(viewer, c.r); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	first, err := client.SearchNotifications(viewer, &adminv1.SearchNotificationsRequest{PageSize: 1})
	if err != nil || len(first.GetNotifications()) != 1 || first.GetNextPageToken() == "" {
		t.Fatal(first, err)
	}
	second, err := client.SearchNotifications(viewer, &adminv1.SearchNotificationsRequest{PageSize: 1, PageToken: first.GetNextPageToken()})
	if err != nil || second.GetNotifications()[0].GetNotification().GetId() != n.GetId() || second.GetNextPageToken() != "" {
		t.Fatal(second, err)
	}
	for name, r := range map[string]*adminv1.SearchNotificationsRequest{
		"app": {AppId: "none"}, "size": {PageSize: 101}, "token": {PageToken: "x"}, "NUL": {Recipient: "a\x00"}, "state": {State: 99}, "channel": {Channel: 99},
		"delivery": {DeliveryState: 99}, "times": {Since: timestamppb.New(time.Now()), Until: timestamppb.New(hour)}, "long": {Recipient: strings.Repeat("x", 400)},
	} {
		if _, err := client.SearchNotifications(viewer, r); status.Code(err) != codes.InvalidArgument && status.Code(err) != codes.NotFound {
			t.Errorf("%s: %v", name, err)
		}
	}

	// A viewer sees no address; an admin sees them, but no one a code.
	seen, err := client.GetNotification(viewer, &adminv1.GetNotificationRequest{Id: n.GetId()})
	if err != nil {
		t.Fatal(err)
	}
	if s := seen.String(); strings.Contains(s, "alice@") || strings.Contains(s, "bob@") || strings.Contains(s, "13800138000") || strings.Contains(s, "A-1") || strings.Contains(s, "secret-key") {
		t.Errorf("a viewer sees %s", s)
	}
	if d := seen.GetNotification().GetDeliveries()[0]; d.GetAddress() != "a***@example.com" || !strings.Contains(d.GetError(), "mailbox full") || !seen.GetDataHidden() {
		t.Errorf("a viewer sees %+v", seen)
	}
	full, err := client.GetNotification(admin, &adminv1.GetNotificationRequest{Id: n.GetId()})
	if err != nil || full.GetNotification().GetDeliveries()[0].GetAddress() != "alice@example.com" || full.GetNotification().GetData()["order"] != "A-1" ||
		full.GetDataHidden() || full.GetAppId() != appID || len(full.GetResendable()) != 2 {
		t.Errorf("an admin sees %+v %v", full, err)
	}
	if x, err := client.GetNotification(admin, &adminv1.GetNotificationRequest{Id: code.GetId()}); err != nil || !x.GetDataHidden() || strings.Contains(x.String(), "123456") {
		t.Errorf("a code: %+v %v", x, err)
	}
	if _, err := client.GetNotification(admin, &adminv1.GetNotificationRequest{Id: "none"}); status.Code(err) != codes.NotFound {
		t.Errorf("none: %v", err)
	}

	// Two operators resend at once: one mail goes out.
	failed := full.GetNotification().GetDeliveries()[0].GetId()
	var wg sync.WaitGroup
	answers := make([]*adminv1.ResendDeliveryResponse, 8)
	for i := range answers {
		wg.Go(func() {
			var err error
			if answers[i], err = client.ResendDelivery(admin, &adminv1.ResendDeliveryRequest{Id: failed}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	fresh := 0
	for _, a := range answers {
		if a.GetDeliveryId() == "" || a.GetDeliveryId() != answers[0].GetDeliveryId() {
			t.Errorf("another delivery: %+v", a)
		}
		if !a.GetDuplicate() {
			fresh++
		}
	}
	if fresh != 1 {
		t.Errorf("%d sent it", fresh)
	}
	if m := e.mail.next(t); m.To != "alice@example.com" {
		t.Errorf("mail: %+v", m)
	}
	e.mail.none(t)
	again := e.settled(n.GetId())
	if got := states(again); !slices.Equal(got, []string{"email failed refused", "sms failed refused", "email sent"}) || again.GetDeliveries()[2].GetResendOf() != failed {
		t.Errorf("resent: %q %+v", got, again)
	}
	e.hook.wait(t, "delivery.finished "+n.GetId()+" email sent")
	// Neither one that was sent, nor one whose recipient cannot be reached
	// now, is sent again.
	if _, err := client.ResendDelivery(admin, &adminv1.ResendDeliveryRequest{Id: answers[0].GetDeliveryId()}); status.Code(err) != codes.FailedPrecondition {
		t.Errorf("a sent one: %v", err)
	}
	e.user("alice", wardtest.User{Email: "alice@example.com", EmailVerified: true})
	if _, err := client.ResendDelivery(admin, &adminv1.ResendDeliveryRequest{Id: again.GetDeliveries()[1].GetId()}); status.Code(err) != codes.FailedPrecondition || !strings.Contains(err.Error(), "no_address") {
		t.Errorf("without a number: %v", err)
	}
	if _, err := client.ResendDelivery(admin, &adminv1.ResendDeliveryRequest{Id: "none"}); status.Code(err) != codes.NotFound {
		t.Errorf("none: %v", err)
	}

	log, err := client.ListAuditEvents(viewer, &adminv1.ListAuditEventsRequest{AppId: appID, ResourceId: n.GetId()})
	if err != nil || len(log.GetEvents()) != 1 {
		t.Fatal(log, err)
	}
	if x := log.GetEvents()[0]; x.GetActorId() != "op-admin" || x.GetActorKind() != "user" || x.GetAction() != "delivery.resend" || x.GetOutcome() != "success" ||
		x.GetAttributes()["delivery"] != failed || x.GetAttributes()["new_delivery"] != answers[0].GetDeliveryId() || x.GetClientIp() != "127.0.0.1" {
		t.Errorf("audit: %+v", x)
	}

	o, err := client.GetOverview(viewer, &adminv1.GetOverviewRequest{})
	if err != nil {
		t.Fatal(err)
	}
	counts := map[bellv1.Channel][]int64{}
	for _, c := range o.GetChannels() {
		counts[c.GetChannel()] = []int64{c.GetSent(), c.GetFailed(), c.GetPending(), c.GetNotSent()}
	}
	if !slices.Equal(counts[bellv1.Channel_CHANNEL_EMAIL], []int64{1, 1, 0, 0}) || !slices.Equal(counts[bellv1.Channel_CHANNEL_SMS], []int64{1, 1, 0, 0}) ||
		len(o.GetFailures()) != 2 || o.GetFailures()[0].GetReason() != "refused" {
		t.Errorf("overview: %+v", o)
	}
	if o, err := client.GetOverview(viewer, &adminv1.GetOverviewRequest{AppId: "blog", Hours: 720}); err != nil || len(o.GetChannels()) != 0 {
		t.Errorf("another app: %+v %v", o, err)
	}
	if _, err := client.GetOverview(viewer, &adminv1.GetOverviewRequest{Hours: 721}); status.Code(err) != codes.InvalidArgument {
		t.Errorf("hours: %v", err)
	}
	if _, err := client.GetOverview(viewer, &adminv1.GetOverviewRequest{AppId: "none"}); status.Code(err) != codes.NotFound {
		t.Errorf("no app: %v", err)
	}
	list, err := client.ListChannels(viewer, &adminv1.ListChannelsRequest{AppId: appID})
	if err != nil || len(list.GetChannels()) != 9 {
		t.Fatal(list, err)
	}
	if c := list.GetChannels()[0]; c.GetSetup() != adminv1.ChannelSetup_CHANNEL_SETUP_ON || c.GetSent() != 1 || c.GetFailed() != 1 || c.GetLastFailure() != "refused" ||
		c.GetLastSentTime() == nil || c.GetLastFailedTime() == nil {
		t.Errorf("email: %+v", c)
	}
	if c := list.GetChannels()[1]; len(c.GetLimits()) != 1 || c.GetLimits()[0].GetWindowSeconds() != 3600 || len(c.GetCountries()) != 2 {
		t.Errorf("sms: %+v", c)
	}
	if s := list.String(); strings.Contains(s, "topsecret") || strings.Contains(s, "-secret") {
		t.Errorf("a secret: %s", s)
	}
}

// TestAdminTemplates edits a template as an operator, sends tests of it and
// reads who did what.
func TestAdminTemplates(t *testing.T) {
	t.Parallel()
	e := start(t)
	admin, viewer := e.operator("root", "bell.admin"), e.operator("eve", "bell.viewer")
	const path = "/v1/admin/apps/shop/templates"
	content := func(text string) map[string]any {
		return map[string]any{"category": "orders", "channels": []string{"CHANNEL_SMS", "CHANNEL_FEISHU"}, "texts": []map[string]string{
			{"locale": "en", "channel": "CHANNEL_SMS", "text": text}, {"locale": "en", "channel": "CHANNEL_FEISHU", "text": text},
			{"locale": "zh-CN", "channel": "CHANNEL_SMS", "text": "包裹 {order}"},
		}}
	}
	type template struct {
		Name, Revision             string
		LiveVersion, LatestVersion int
		Problems                   []string
	}
	expect := func(method, path, who string, body, out any, want int) {
		t.Helper()
		if got := e.call(method, path, who, body, out); got != want {
			t.Errorf("%s %s: %d, want %d", method, path, got, want)
		}
	}
	var apps struct {
		Apps []struct {
			AppID, Name, DefaultLocale string
			Categories                 []struct {
				Name     string
				Required bool
			}
		}
	}
	expect("GET", "/v1/admin/apps", viewer, nil, &apps, 200)
	if len(apps.Apps) != 2 || apps.Apps[1].Name != "Shop" || apps.Apps[0].Name != "Blog" || len(apps.Apps[0].Categories) != 6 {
		t.Errorf("apps: %+v", apps)
	}
	var configured struct {
		Templates []struct {
			Name    string
			Content struct {
				Texts []struct{ Locale, Channel, Title, Text string }
			}
		}
	}
	expect("GET", "/v1/admin/builtinTemplates", viewer, nil, &configured, 200)
	i := slices.IndexFunc(configured.Templates, func(x struct {
		Name    string
		Content struct {
			Texts []struct{ Locale, Channel, Title, Text string }
		}
	}) bool {
		return x.Name == "till.payment.receipt"
	})
	if i < 0 || !slices.ContainsFunc(configured.Templates[i].Content.Texts, func(x struct{ Locale, Channel, Title, Text string }) bool {
		return x.Locale == "zh-CN" && x.Channel == "CHANNEL_PUSH" && x.Title != ""
	}) {
		t.Errorf("built in: %+v", configured)
	}

	var tpl template
	expect("POST", path, viewer, map[string]any{"name": "parcel", "content": content("one")}, nil, 403)
	expect("POST", path, admin, map[string]any{"name": "parcel", "content": content("Parcel {order}")}, &tpl, 200)
	expect("POST", path, admin, map[string]any{"name": "parcel", "content": content("x")}, nil, 409)
	expect("POST", "/v1/admin/apps/none/templates", admin, map[string]any{"name": "parcel", "content": content("x")}, nil, 404)
	// What is not saved can be previewed.
	var preview struct {
		Locale   string
		Problems []string
		Channels []struct{ Channel, Text, Error string }
	}
	expect("POST", path+"/parcel:preview", viewer, map[string]any{"content": content("Unsaved {order}"), "data": map[string]string{"order": "7"}}, &preview, 200)
	if len(preview.Channels) != 2 || preview.Channels[0].Text != "Unsaved 7" || len(preview.Problems) != 0 {
		t.Errorf("preview: %+v", preview)
	}
	expect("PUT", path+"/parcel", admin, map[string]any{"revision": "1", "content": content("Parcel {order} left")}, &tpl, 200)
	expect("PUT", path+"/parcel", admin, map[string]any{"revision": "1", "content": content("other")}, nil, 409)

	// A test goes out once, however often it is asked for.
	type outcome struct{ State, Error, ProviderID string }
	test := map[string]any{"requestId": "t-1", "revision": "2", "channel": "CHANNEL_SMS", "address": "+8613900139000", "locale": "zh-CN", "data": map[string]string{"order": "8"}}
	expect("POST", path+"/parcel:sendTest", viewer, test, nil, 403)
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			var o outcome
			if got := e.call("POST", path+"/parcel:sendTest", admin, test, &o); got != 200 || o.State != "TEST_STATE_SENT" && o.State != "TEST_STATE_UNKNOWN" {
				t.Errorf("test: %d %+v", got, o)
			}
		})
	}
	wg.Wait()
	if m := e.text.next(t); m.To != "+8613900139000" || m.Text != "包裹 8" {
		t.Errorf("text: %+v", m)
	}
	e.text.none(t)
	var o outcome
	expect("POST", path+"/parcel:sendTest", admin, test, &o, 200)
	if o.State != "TEST_STATE_SENT" {
		t.Errorf("asked again: %+v", o)
	}
	with := func(changes map[string]any) map[string]any {
		out := map[string]any{}
		for _, m := range []map[string]any{test, {"requestId": "t-2"}, changes} {
			maps.Copy(out, m)
		}
		return out
	}
	for name, c := range map[string]struct {
		body map[string]any
		want int
	}{
		"another test, same ID": {with(map[string]any{"requestId": "t-1", "locale": "en"}), 400},
		"no ID":                 {with(map[string]any{"requestId": ""}), 400},
		"an old draft":          {with(map[string]any{"revision": "1"}), 409},
		"no such version":       {with(map[string]any{"version": 9}), 404},
		"a country":             {with(map[string]any{"address": "+4915112345678"}), 400},
		"no number":             {with(map[string]any{"address": "13900139000"}), 400},
		"push":                  {with(map[string]any{"channel": "CHANNEL_PUSH"}), 400},
		"not the template's":    {with(map[string]any{"channel": "CHANNEL_EMAIL", "address": "a@example.com"}), 400},
		"no such group":         {with(map[string]any{"channel": "CHANNEL_FEISHU", "address": "group:none"}), 400},
		"no chat ID":            {with(map[string]any{"channel": "CHANNEL_FEISHU", "address": "@all"}), 400},
		"too much data":         {with(map[string]any{"data": map[string]string{"order": strings.Repeat("x", 17<<10)}}), 400},
	} {
		if got := e.call("POST", path+"/parcel:sendTest", admin, c.body, nil); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
	e.text.fail("+8613900139001", sms.ErrRefused)
	expect("POST", path+"/parcel:sendTest", admin, with(map[string]any{"address": "+8613900139001"}), &o, 200)
	if o.State != "TEST_STATE_FAILED" || !strings.Contains(o.Error, "refused") {
		t.Errorf("a refused test: %+v", o)
	}
	expect("POST", path+"/parcel:sendTest", admin, with(map[string]any{"requestId": "t-3", "data": map[string]string{}}), &o, 200)
	if o.State != "TEST_STATE_FAILED" || o.Error == "" {
		t.Errorf("a test without data: %+v", o)
	}
	e.text.none(t)

	expect("POST", path+"/parcel:publish", admin, map[string]any{"revision": "2"}, &tpl, 200)
	expect("POST", path+"/parcel:publish", admin, map[string]any{"revision": "2"}, &tpl, 200) // changes nothing
	expect("POST", path+"/parcel:rollback", admin, map[string]any{"version": 0}, &tpl, 200)
	expect("POST", path+"/parcel:rollback", admin, map[string]any{"version": 1}, &tpl, 200)
	if tpl.LiveVersion != 1 || tpl.LatestVersion != 1 {
		t.Errorf("rolled back: %+v", tpl)
	}
	var versions struct {
		Versions []struct {
			Version int
			Live    bool
		}
		NextPageToken string
	}
	expect("GET", path+"/parcel/versions", viewer, nil, &versions, 200)
	if len(versions.Versions) != 1 || !versions.Versions[0].Live {
		t.Errorf("versions: %+v", versions)
	}
	expect("GET", path+"/parcel/versions/1", viewer, nil, nil, 200)
	expect("GET", path+"/parcel/versions/2", viewer, nil, nil, 404)
	expect("GET", path+"/parcel", viewer, nil, &tpl, 200)
	var list struct{ Templates []template }
	expect("GET", path, viewer, nil, &list, 200)
	if len(list.Templates) != 4 {
		t.Errorf("templates: %+v", list)
	}
	list.Templates = nil
	expect("GET", "/v1/admin/apps/blog/templates", viewer, nil, &list, 200)
	if len(list.Templates) != 3 {
		t.Errorf("another app's: %+v", list)
	}
	// An app's admin key is recorded as the app.
	expect("POST", "/v1/templates/parcel:rollback", adminKey, map[string]any{"version": 0}, nil, 200)

	type event struct {
		AppID, ActorKind, ActorID, Action, ResourceID, Outcome, Reason string
		Attributes                                                     map[string]string
	}
	var log struct {
		Events        []event
		NextPageToken string
	}
	expect("GET", "/v1/admin/audit?appId=shop&resourceId=parcel", viewer, nil, &log, 200)
	var got []string
	for _, x := range slices.Backward(log.Events) {
		got = append(got, strings.TrimSpace(x.ActorID+" "+x.Action+" "+x.Outcome+" "+x.Reason))
		if a := x.Attributes["address"]; strings.Contains(a, "1390013") {
			t.Errorf("an address in the log: %+v", x)
		}
	}
	want := []string{
		"root template.create success", "root template.update success",
		"root template.test pending", "root template.test success", "root template.test pending", "root template.test failed refused",
		"root template.test pending", "root template.test failed refused",
		"root template.publish success", "root template.rollback success", "root template.rollback success", "shop template.rollback success",
	}
	if !slices.Equal(got, want) {
		t.Errorf("audit: %q\nwant: %q", got, want)
	}
	if x := log.Events[0]; x.ActorKind != "service" || x.Attributes["previous"] != "1" || x.Attributes["version"] != "0" {
		t.Errorf("an admin key: %+v", x)
	}
	expect("GET", "/v1/admin/audit?actorId=root&action=template.publish&pageSize=1", viewer, nil, &log, 200)
	if len(log.Events) != 1 {
		t.Errorf("filtered: %+v", log)
	}
	expect("GET", "/v1/admin/audit?pageSize=5", viewer, nil, &log, 200)
	if len(log.Events) != 5 || log.NextPageToken == "" {
		t.Errorf("a page: %+v", log)
	}
	expect("GET", "/v1/admin/audit?pageSize=5&pageToken="+url.QueryEscape(log.NextPageToken), viewer, nil, &log, 200)
	expect("GET", "/v1/admin/audit?pageToken=x", viewer, nil, nil, 400)
	expect("GET", "/v1/admin/audit?pageSize=101", viewer, nil, nil, 400)
	expect("GET", "/v1/admin/audit?actorId=%00", viewer, nil, nil, 400)

	expect("PUT", "/v1/preferences", e.token("alice"), map[string]any{"locale": "zh-CN", "optOuts": []map[string]string{{"category": "promo"}}}, nil, 200)
	var prefs struct {
		Locale  string
		OptOuts []struct{ Category string }
	}
	expect("GET", "/v1/admin/apps/shop/users/alice/preferences", viewer, nil, &prefs, 200)
	if prefs.Locale != "zh-CN" || len(prefs.OptOuts) != 1 {
		t.Errorf("preferences: %+v", prefs)
	}
	expect("GET", "/v1/admin/apps/none/users/alice/preferences", viewer, nil, nil, 404)
	expect("GET", "/v1/admin/apps/shop/users/"+strings.Repeat("x", 200)+"/preferences", viewer, nil, nil, 400)
}
