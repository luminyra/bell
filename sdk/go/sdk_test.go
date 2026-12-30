package bell_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	bellv1 "github.com/luminyra/bell/api/gen/go/bell/v1"
	"github.com/luminyra/bell/event"
	bell "github.com/luminyra/bell/sdk/go"
	"github.com/luminyra/disc"
	"github.com/luminyra/dove"
	"github.com/luminyra/hail"
	"github.com/luminyra/resil"
	"github.com/luminyra/trans/rpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

// call is a call the fake bell received.
type call struct {
	method string
	md     metadata.MD
	req    any
}

type fake struct {
	bellv1.UnimplementedNotificationServiceServer
	bellv1.UnimplementedInboxServiceServer
	bellv1.UnimplementedTemplateServiceServer
	calls chan call
}

func (f fake) record(ctx context.Context, method string, req any) {
	md, _ := metadata.FromIncomingContext(ctx)
	f.calls <- call{method, md, req}
}

func (f fake) Send(ctx context.Context, r *bellv1.SendRequest) (*bellv1.SendResponse, error) {
	f.record(ctx, "Send", r)
	return &bellv1.SendResponse{Notification: &bellv1.Notification{Id: "n-1"}, Duplicate: true}, nil
}

func (f fake) GetNotification(ctx context.Context, r *bellv1.GetNotificationRequest) (*bellv1.Notification, error) {
	f.record(ctx, "GetNotification", r)
	return &bellv1.Notification{Id: r.GetId()}, nil
}

func (f fake) PublishTemplate(ctx context.Context, r *bellv1.PublishTemplateRequest) (*bellv1.Template, error) {
	f.record(ctx, "PublishTemplate", r)
	return &bellv1.Template{}, nil
}

func (f fake) ListInbox(ctx context.Context, r *bellv1.ListInboxRequest) (*bellv1.ListInboxResponse, error) {
	f.record(ctx, "ListInbox", r)
	return &bellv1.ListInboxResponse{UnreadCount: 3}, nil
}

func (f fake) GetUnreadCount(ctx context.Context, r *bellv1.GetUnreadCountRequest) (*bellv1.GetUnreadCountResponse, error) {
	f.record(ctx, "GetUnreadCount", r)
	return &bellv1.GetUnreadCountResponse{UnreadCount: 3}, nil
}

func (f fake) MarkRead(ctx context.Context, r *bellv1.MarkReadRequest) (*bellv1.GetUnreadCountResponse, error) {
	f.record(ctx, "MarkRead", r)
	return &bellv1.GetUnreadCountResponse{UnreadCount: 1}, nil
}

func (f fake) MarkAllRead(ctx context.Context, r *bellv1.MarkAllReadRequest) (*bellv1.GetUnreadCountResponse, error) {
	f.record(ctx, "MarkAllRead", r)
	return &bellv1.GetUnreadCountResponse{}, nil
}

func (f fake) GetPreferences(ctx context.Context, r *bellv1.GetPreferencesRequest) (*bellv1.Preferences, error) {
	f.record(ctx, "GetPreferences", r)
	return &bellv1.Preferences{Locale: "en"}, nil
}

func (f fake) UpdatePreferences(ctx context.Context, r *bellv1.UpdatePreferencesRequest) (*bellv1.Preferences, error) {
	f.record(ctx, "UpdatePreferences", r)
	return r.GetPreferences(), nil
}

func TestClient(t *testing.T) {
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server, calls := grpc.NewServer(), make(chan call, 1)
	bellv1.RegisterNotificationServiceServer(server, fake{calls: calls})
	bellv1.RegisterInboxServiceServer(server, fake{calls: calls})
	bellv1.RegisterTemplateServiceServer(server, fake{calls: calls})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	for _, cfg := range []bell.ClientConfig{{Key: "bk_x"}, {Address: "a:1", Key: "sk_x"}} {
		if _, err := bell.Dial(cfg); err == nil {
			t.Errorf("Dial(%+v) passed", cfg)
		}
	}
	if c, err := bell.Dial(bell.ClientConfig{Address: "bell:9090", Key: "bk_x"}); err != nil {
		t.Error(err)
	} else {
		_ = c.Close()
	}
	client, err := bell.Dial(bell.ClientConfig{Address: listener.Addr().String(), Key: "bk_shop", Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	expect := func(method, user string) any {
		t.Helper()
		c := <-calls
		if c.method != method || strings.Join(c.md.Get("authorization"), "|") != "Bearer bk_shop" || strings.Join(c.md.Get("bell-user-id"), "|") != user {
			t.Errorf("%s: %s %v", method, c.method, c.md)
		}
		return c.req
	}
	ctx := t.Context()
	expire := time.Now().Add(time.Hour)
	n, dup, err := client.Send(ctx, bell.Message{UserID: "u", Template: "t", Channels: []bell.Channel{bell.ChannelEmail, bell.ChannelSMS}, IdempotencyKey: "k", ExpireTime: expire})
	if err != nil || n.GetId() != "n-1" || !dup {
		t.Fatal(n, dup, err)
	}
	if r := expect("Send", "").(*bellv1.SendRequest); r.GetIdempotencyKey() != "k" || !r.GetExpireTime().AsTime().Equal(expire.Truncate(time.Nanosecond)) || len(r.GetChannels()) != 2 {
		t.Errorf("Send: %v", r)
	}
	if _, _, err := client.Send(ctx, bell.Message{Template: "t", WeComUserID: "z", DingTalkUserID: "m", FeishuOpenID: "ou", WeChatOpenID: "o"}); err != nil {
		t.Fatal(err)
	}
	if r := expect("Send", "").(*bellv1.SendRequest).GetRecipient(); r.GetWecomUserId() != "z" || r.GetDingtalkUserId() != "m" || r.GetFeishuOpenId() != "ou" || r.GetWechatOpenid() != "o" {
		t.Errorf("people: %v", r)
	}
	if _, _, err := client.Send(ctx, bell.Message{Template: "t", WeComGroup: "a", DingTalkGroup: "b", FeishuGroup: "c", Channels: []bell.Channel{bell.ChannelWeCom, bell.ChannelDingTalk, bell.ChannelFeishu}}); err != nil {
		t.Fatal(err)
	}
	if r := expect("Send", "").(*bellv1.SendRequest).GetRecipient(); r.GetWecomGroup() != "a" || r.GetDingtalkGroup() != "b" || r.GetFeishuGroup() != "c" {
		t.Errorf("groups: %v", r)
	}
	if n, err := client.Notification(ctx, "n-2"); err != nil || n.GetId() != "n-2" {
		t.Error(n, err)
	}
	expect("GetNotification", "")
	// ForUser twice names the last user alone.
	if page, err := client.ListInbox(bell.ForUser(ctx, "someone"), "u", nil); err != nil || page.GetUnreadCount() != 3 {
		t.Error(page, err)
	}
	expect("ListInbox", "u")
	if n, err := client.UnreadCount(ctx, "u"); err != nil || n != 3 {
		t.Error(n, err)
	}
	expect("GetUnreadCount", "u")
	if n, err := client.MarkRead(ctx, "u", "i-1", "i-2"); err != nil || n != 1 {
		t.Error(n, err)
	}
	if r := expect("MarkRead", "u").(*bellv1.MarkReadRequest); len(r.GetIds()) != 2 {
		t.Error(r)
	}
	if _, err := client.MarkAllRead(ctx, "u", time.Time{}); err != nil {
		t.Error(err)
	}
	if r := expect("MarkAllRead", "u").(*bellv1.MarkAllReadRequest); r.GetBefore() != nil {
		t.Error(r)
	}
	if _, err := client.MarkAllRead(ctx, "u", expire); err != nil {
		t.Error(err)
	}
	if r := expect("MarkAllRead", "u").(*bellv1.MarkAllReadRequest); r.GetBefore() == nil {
		t.Error(r)
	}
	if p, err := client.Preferences(ctx, "u"); err != nil || p.GetLocale() != "en" {
		t.Error(p, err)
	}
	expect("GetPreferences", "u")
	if p, err := client.SetPreferences(ctx, "u", &bellv1.Preferences{TimeZone: "Asia/Shanghai"}); err != nil || p.GetTimeZone() != "Asia/Shanghai" {
		t.Error(p, err)
	}
	expect("UpdatePreferences", "u")
	// The raw clients carry the key too.
	if _, err := client.Templates.PublishTemplate(ctx, &bellv1.PublishTemplateRequest{Name: "t", Revision: 1}); err != nil {
		t.Error(err)
	}
	expect("PublishTemplate", "")
	if _, err := client.Inbox.GetUnreadCount(ctx, &bellv1.GetUnreadCountRequest{}); err != nil {
		t.Error(err)
	}
	expect("GetUnreadCount", "")
	// A user's token in the context gives way to the key, and stays in the
	// caller's context.
	asUser := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer user-token")
	if _, _, err := client.Send(asUser, bell.Message{UserID: "bob", Template: "t"}); err != nil {
		t.Error(err)
	}
	expect("Send", "")
	if _, err := client.MarkAllRead(asUser, "bob", time.Time{}); err != nil {
		t.Error(err)
	}
	expect("MarkAllRead", "bob")
	if md, _ := metadata.FromOutgoingContext(asUser); strings.Join(md.Get("authorization"), "|") != "Bearer user-token" {
		t.Errorf("the caller's context: %v", md.Get("authorization"))
	}
}

// post sends body to h as bell would, signed with secrets.
func post(t *testing.T, h http.Handler, body string, secrets ...hail.Secret) int {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/hooks", strings.NewReader(body))
	at := time.Now()
	req.Header.Set("Webhook-Id", "msg_1")
	req.Header.Set("Webhook-Timestamp", strconv.FormatInt(at.Unix(), 10))
	req.Header.Set("Webhook-Signature", hail.Sign("msg_1", at, []byte(body), secrets...))
	answer := httptest.NewRecorder()
	h.ServeHTTP(answer, req)
	return answer.Code
}

func TestWebhook(t *testing.T) {
	const raw = "whsec_c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0"
	secret, err := hail.ParseSecret(raw)
	if err != nil {
		t.Fatal(err)
	}
	other, err := hail.ParseSecret("whsec_YW5vdGhlcmFub3RoZXJhbm90aGVyYW5vdGhlcg==")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (bell.Webhook{}).Handler(); err == nil {
		t.Error("a webhook without a secret")
	}
	if _, err := (bell.Webhook{Secrets: []string{"nope"}}).Handler(); err == nil {
		t.Error("a bad secret")
	}
	var got []string
	fail := false
	handler, err := bell.Webhook{
		Secrets: []string{raw},
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		InboxCreated: func(_ context.Context, m event.Message[event.InboxItemData]) error {
			got = append(got, m.ID+" "+m.Data.Title)
			if fail {
				return errors.New("down")
			}
			return nil
		},
		InboxUpdated: func(_ context.Context, m event.Message[event.InboxItemData]) error {
			got = append(got, "updated "+m.Data.Outcome)
			return nil
		},
		InboxRead: func(_ context.Context, m event.Message[event.InboxReadData]) error {
			got = append(got, "read "+strconv.FormatInt(m.Data.UnreadCount, 10))
			return nil
		},
		DeliveryFinished: func(_ context.Context, m event.Message[event.DeliveryData]) error {
			got = append(got, m.Data.Channel+" "+m.Data.State)
			return nil
		},
		Notification: func(_ context.Context, m event.Message[event.NotificationData]) error {
			got = append(got, "notification "+m.Data.Body)
			return nil
		},
	}.Handler()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		body   string
		secret hail.Secret
		code   int
	}{
		{`{"type":"inbox.created","data":{"appId":"shop","title":"Shipped"}}`, secret, 204},
		{`{"type":"inbox.updated","data":{"outcome":"approved"}}`, secret, 204},
		{`{"type":"inbox.read","data":{"appId":"shop","unreadCount":2}}`, secret, 204},
		{`{"type":"delivery.finished","data":{"channel":"sms","state":"sent"}}`, secret, 204},
		{`{"type":"notification","data":{"body":"hi"}}`, secret, 204},
		{`{"type":"later.type","data":{}}`, secret, 204},
		{`{"type":"inbox.created","data":{"title":"Forged"}}`, other, 401},
		{`not json`, secret, 204},
		{`{"type":"inbox.created","data":7}`, secret, 204},
	} {
		if code := post(t, handler, c.body, c.secret); code != c.code {
			t.Errorf("%s: %d", c.body, code)
		}
	}
	fail = true
	if code := post(t, handler, `{"type":"inbox.created","data":{"title":"Again"}}`, secret); code != 500 {
		t.Errorf("a failing function: %d", code)
	}
	want := "msg_1 Shipped|updated approved|read 2|sms sent|notification hi|msg_1 Again"
	if strings.Join(got, "|") != want {
		t.Errorf("got %q", strings.Join(got, "|"))
	}

	answer := httptest.NewRecorder()
	handler.ServeHTTP(answer, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/hooks", nil))
	if answer.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", answer.Code)
	}
	answer = httptest.NewRecorder()
	big := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/hooks", strings.NewReader(strings.Repeat("x", 2<<20)))
	handler.ServeHTTP(answer, big)
	if answer.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("a large body: %d", answer.Code)
	}
}

func TestDove(t *testing.T) {
	broker := dove.NewMemory()
	src, err := broker.Subscribe(event.Subject("", "shop", event.InboxCreated), "app")
	if err != nil {
		t.Fatal(err)
	}
	created := make(chan event.Message[event.InboxItemData], 1)
	consumer := bell.NewConsumer(src, bell.Events{
		InboxCreated: func(_ context.Context, m event.Message[event.InboxItemData]) error {
			created <- m
			return nil
		},
	}, dove.ConsumerConfig{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err := consumer.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = consumer.Close() })
	body := `{"type":"inbox.created","data":{"appId":"shop","userId":"u","itemId":"i"}}`
	if err := broker.Publish(t.Context(), dove.Message{ID: "evt_1", Topic: event.Subject("", "shop", event.InboxCreated), Key: "u", Payload: []byte(body)}); err != nil {
		t.Fatal(err)
	}
	select {
	case m := <-created:
		if m.ID != "evt_1" || m.Data.ItemID != "i" || m.Data.AppID != "shop" {
			t.Errorf("message: %+v", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
	}

	h := bell.Events{InboxCreated: func(context.Context, event.Message[event.InboxItemData]) error { return nil }}.Dove()
	if err := h(t.Context(), dove.Message{Payload: []byte("nope")}); !resil.IsStop(err) {
		t.Errorf("a body that is not JSON: %v", err)
	}
	if err := h(t.Context(), dove.Message{Payload: []byte(`{"type":"inbox.created","data":7}`)}); !resil.IsStop(err) {
		t.Errorf("a malformed event: %v", err)
	}
	if err := h(t.Context(), dove.Message{Payload: []byte(`{"type":"inbox.read"}`)}); err != nil {
		t.Errorf("an event without a function: %v", err)
	}
	if bell.Subjects("", "") != "bell.events.>" || bell.Subjects("acme.bell", "shop") != "acme.bell.shop.>" {
		t.Error("Subjects")
	}
}

// Connect reaches bell through a disc:/// target.
func TestConnect(t *testing.T) {
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server, calls := grpc.NewServer(), make(chan call, 1)
	bellv1.RegisterInboxServiceServer(server, fake{calls: calls})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	client, err := bell.Connect(bell.ClientConfig{Address: "disc:///bell", Key: "bk_shop", Insecure: true}, rpc.ClientOptions{
		Discoverer: disc.NewStatic(disc.Instance{Service: "bell", Addr: listener.Addr().String()}),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	if _, err := client.UnreadCount(t.Context(), "u"); err != nil {
		t.Fatal(err)
	}
	if c := <-calls; strings.Join(c.md.Get("authorization"), "|") != "Bearer bk_shop" {
		t.Errorf("as %v", c.md)
	}
	if _, err := bell.Connect(bell.ClientConfig{Address: "disc:///bell", Key: "bk_shop"}, rpc.ClientOptions{}); err == nil {
		t.Error("a disc:/// target without a discoverer")
	}
}
