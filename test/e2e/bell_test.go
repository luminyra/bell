//go:build integration

package e2e

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/beam"
	bellv1 "github.com/luminyra/bell/api/gen/go/bell/v1"
	"github.com/luminyra/bell/event"
	"github.com/luminyra/bell/internal/adapter/sms"
	"github.com/luminyra/bell/internal/adapter/ward/wardtest"
	bellsdk "github.com/luminyra/bell/sdk/go"
	"github.com/luminyra/dove"
	"github.com/luminyra/hail"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestBell(t *testing.T) {
	t.Parallel()
	e := start(t)
	ctx := t.Context()

	t.Run("inbox and push", func(t *testing.T) {
		e.user("alice", wardtest.User{Email: "alice@example.com", EmailVerified: true}, "tok-alice")
		events, err := e.nc.SubscribeSync("bell.events.shop.>")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = events.Unsubscribe() }()
		msg := bellsdk.Message{UserID: "alice", Template: "order.shipped", Data: map[string]string{"order": "A-1"}, IdempotencyKey: "shipped:A-1"}
		n, dup, err := e.client.Send(ctx, msg)
		if err != nil || dup || n.GetState() != bellv1.NotificationState_NOTIFICATION_STATE_ACCEPTED {
			t.Fatal(n, dup, err)
		}
		p := e.push.next(t)
		if p.Token != "tok-alice" || p.Notification.Title != "Order A-1 shipped" || p.Notification.Data["order"] != "A-1" || p.Notification.Data["notification_id"] != n.GetId() {
			t.Errorf("push: %+v", p)
		}
		got := e.settled(n.GetId())
		if s := states(got); !slices.Equal(s, []string{"inbox delivered", "push sent"}) {
			t.Errorf("deliveries: %v", s)
		}
		// Sent again, it is the same notification.
		again, dup, err := e.client.Send(ctx, msg)
		if err != nil || !dup || again.GetId() != n.GetId() {
			t.Errorf("again: %v %v %v", again, dup, err)
		}
		e.hook.wait(t, "inbox.created alice Order A-1 shipped 1")
		e.hook.wait(t, "delivery.finished "+n.GetId()+" push sent")
		// The events on NATS.
		var types []string
		for len(types) < 3 {
			m, err := events.NextMsg(10 * time.Second)
			if err != nil {
				t.Fatalf("NATS events %v: %v", types, err)
			}
			types = append(types, m.Header.Get(event.HeaderType))
			// bell's headers and dove's envelope, and nothing of how bell
			// stages them.
			if m.Header.Get(event.HeaderApp) != "shop" || m.Header.Get(event.HeaderUser) != "alice" || m.Header.Get("Dove-Key") != "shop\x00alice" ||
				m.Header.Get("Dove-Id") == "" || m.Header.Get(dove.HeaderContentType) != "application/json" || m.Subject != "bell.events.shop."+m.Header.Get(event.HeaderType) {
				t.Errorf("NATS event %s: %v", m.Subject, m.Header)
			}
			for k := range m.Header {
				if strings.HasPrefix(strings.ToLower(k), "writ-") {
					t.Errorf("NATS event %s has %s", m.Subject, k)
				}
			}
		}
		if !slices.Contains(types, "inbox.created") || !slices.Contains(types, "delivery.finished") {
			t.Errorf("NATS events: %v", types)
		}

		// alice reads her inbox over HTTP with her token.
		token := e.token("alice")
		var page struct {
			Items []struct {
				ID, Title, Body, NotificationID string
			}
			UnreadCount string
		}
		if code := e.call(http.MethodGet, "/v1/inbox", token, nil, &page); code != 200 || len(page.Items) != 1 || page.UnreadCount != "1" || page.Items[0].Title != "Order A-1 shipped" {
			t.Fatalf("inbox: %d %+v", code, page)
		}
		var unread struct{ UnreadCount string }
		if code := e.call(http.MethodGet, "/v1/inbox:unreadCount", token, nil, &unread); code != 200 || unread.UnreadCount != "1" {
			t.Errorf("unread: %d %+v", code, unread)
		}
		if code := e.call(http.MethodPost, "/v1/inbox:markRead", token, map[string]any{"ids": []string{page.Items[0].ID}}, &unread); code != 200 || unread.UnreadCount != "0" {
			t.Errorf("mark read: %d %+v", code, unread)
		}
		// Another user's token sees nothing of hers.
		if code := e.call(http.MethodGet, "/v1/inbox", e.token("bob"), nil, &page); code != 200 || len(page.Items) != 0 {
			t.Errorf("bob's inbox: %d %+v", code, page)
		}
		// A backend acts for her with the SDK.
		if n, err := e.client.UnreadCount(ctx, "alice"); err != nil || n != 0 {
			t.Errorf("unread: %d %v", n, err)
		}
		if _, err := e.client.MarkAllRead(ctx, "alice", time.Time{}); err != nil {
			t.Error(err)
		}
		list, err := e.client.ListInbox(ctx, "alice", &bellv1.ListInboxRequest{PageSize: 1})
		if err != nil || len(list.GetItems()) != 1 || list.GetItems()[0].GetReadTime() == nil {
			t.Errorf("list: %v %v", list, err)
		}
	})

	t.Run("fallbacks", func(t *testing.T) {
		// No devices: push is skipped and email takes over; the mail
		// server refuses, and a text takes over.
		e.user("bob", wardtest.User{Email: "bob@example.com", EmailVerified: true, Phone: "+15550001111", PhoneVerified: true})
		e.mail.fail("bob@example.com", refused)
		n, _, err := e.client.Send(ctx, bellsdk.Message{UserID: "bob", Template: "order.shipped", Data: map[string]string{"order": "B-2"}})
		if err != nil {
			t.Fatal(err)
		}
		text := e.text.next(t)
		if text.To != "+15550001111" || text.Text != "Order B-2 shipped." {
			t.Errorf("text: %+v", text)
		}
		got := e.settled(n.GetId())
		if s := states(got); !slices.Equal(s, []string{"inbox delivered", "push skipped no_devices", "email failed refused", "sms sent"}) {
			t.Errorf("deliveries: %v", s)
		}
		for _, d := range got.GetDeliveries() {
			if d.GetChannel() == bellv1.Channel_CHANNEL_SMS && (d.GetAddress() != "+15*****1111" || d.GetProviderId() != "sms-+15550001111" || d.GetFallbackOf() == "") {
				t.Errorf("sms delivery: %v", d)
			}
		}
	})

	t.Run("retries", func(t *testing.T) {
		e.text.fail("+15550002222", errTransient, errTransient)
		n, _, err := e.client.Send(ctx, bellsdk.Message{Phone: "+15550002222", Template: "order.shipped", Channels: []bellsdk.Channel{bellsdk.ChannelSMS}, Data: map[string]string{"order": "C-3"}})
		if err != nil {
			t.Fatal(err)
		}
		e.text.next(t)
		got := e.settled(n.GetId())
		if d := got.GetDeliveries()[0]; d.GetState() != bellv1.DeliveryState_DELIVERY_STATE_SENT || d.GetAttempts() != 3 {
			t.Errorf("delivery: %v", d)
		}
		// One that fails every attempt is given up.
		e.text.fail("+15550003333", errTransient, errTransient, errTransient)
		n, _, err = e.client.Send(ctx, bellsdk.Message{Phone: "+15550003333", Template: "order.shipped", Channels: []bellsdk.Channel{bellsdk.ChannelSMS}, Data: map[string]string{"order": "C-4"}})
		if err != nil {
			t.Fatal(err)
		}
		if s := states(e.settled(n.GetId())); !slices.Equal(s, []string{"sms failed error"}) {
			t.Errorf("deliveries: %v", s)
		}
		// A refused number fails at once.
		e.text.fail("+15550004444", sms.ErrRefused)
		n, _, err = e.client.Send(ctx, bellsdk.Message{Phone: "+15550004444", Template: "order.shipped", Channels: []bellsdk.Channel{bellsdk.ChannelSMS}, Data: map[string]string{"order": "C-5"}})
		if err != nil {
			t.Fatal(err)
		}
		if s := states(e.settled(n.GetId())); !slices.Equal(s, []string{"sms failed refused"}) {
			t.Errorf("deliveries: %v", s)
		}
	})

	t.Run("limits and countries", func(t *testing.T) {
		var ids []string
		for i := range 4 {
			n, _, err := e.client.Send(ctx, bellsdk.Message{Phone: "+8613800138000", Template: "order.shipped", Channels: []bellsdk.Channel{bellsdk.ChannelSMS}, Data: map[string]string{"order": "D-" + string(rune('0'+i))}})
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, n.GetId())
		}
		throttled := 0
		for _, id := range ids {
			if s := states(e.settled(id)); slices.Equal(s, []string{"sms throttled rate_limited"}) {
				throttled++
			}
		}
		if throttled != 1 {
			t.Errorf("%d throttled", throttled)
		}
		n, _, err := e.client.Send(ctx, bellsdk.Message{Phone: "+447700900123", Template: "order.shipped", Channels: []bellsdk.Channel{bellsdk.ChannelSMS}, Data: map[string]string{"order": "D-9"}})
		if err != nil {
			t.Fatal(err)
		}
		if s := states(e.settled(n.GetId())); !slices.Equal(s, []string{"sms skipped country_not_allowed"}) {
			t.Errorf("deliveries: %v", s)
		}
	})

	t.Run("preferences", func(t *testing.T) {
		e.user("carol", wardtest.User{Email: "carol@example.com", EmailVerified: true}, "tok-carol")
		token := e.token("carol")
		prefs := map[string]any{"locale": "zh-CN", "optOuts": []map[string]any{{"category": "orders", "channel": "CHANNEL_EMAIL"}}}
		var saved map[string]any
		if code := e.call(http.MethodPut, "/v1/preferences", token, prefs, &saved); code != 200 || saved["locale"] != "zh-CN" {
			t.Fatalf("preferences: %d %v", code, saved)
		}
		e.push.statuses["tok-carol"] = beam.Unregistered
		n, _, err := e.client.Send(ctx, bellsdk.Message{UserID: "carol", Template: "order.shipped", Data: map[string]string{"order": "E-5"}})
		if err != nil {
			t.Fatal(err)
		}
		got := e.settled(n.GetId())
		if s := states(got); !slices.Equal(s, []string{"inbox delivered", "push skipped no_devices", "email skipped opted_out", "sms skipped no_address"}) {
			t.Errorf("deliveries: %v", s)
		}
		if got.GetLocale() != "zh-CN" {
			t.Errorf("locale: %s", got.GetLocale())
		}
		eventually(t, "the token unregistered", func() bool { return slices.Contains(e.ward.Unregistered(), "shop/fcm:tok-carol") })

		// Quiet hours hold back the push until they end.
		delete(e.push.statuses, "tok-carol")
		now := time.Now().UTC()
		quiet := map[string]any{"timeZone": "UTC", "quietHours": map[string]any{
			"start": now.Add(-time.Hour).Format("15:04"), "end": now.Add(2 * time.Hour).Format("15:04"),
		}}
		if _, err := e.client.SetPreferences(ctx, "carol", &bellv1.Preferences{TimeZone: "UTC", QuietHours: &bellv1.QuietHours{
			Start: now.Add(-time.Hour).Format("15:04"), End: now.Add(2 * time.Hour).Format("15:04"),
		}}); err != nil {
			t.Fatal(err, quiet)
		}
		p, err := e.client.Preferences(ctx, "carol")
		if err != nil || p.GetQuietHours().GetStart() == "" || len(p.GetOptOuts()) != 0 {
			t.Errorf("preferences: %v %v", p, err)
		}
		n, _, err = e.client.Send(ctx, bellsdk.Message{UserID: "carol", Template: "order.shipped", Data: map[string]string{"order": "E-6"}})
		if err != nil {
			t.Fatal(err)
		}
		eventually(t, "the inbox delivered", func() bool {
			got, err := e.client.Notification(ctx, n.GetId())
			return err == nil && slices.Equal(states(got), []string{"inbox delivered", "push pending"})
		})
		e.push.none(t)
	})

	t.Run("webhook channel", func(t *testing.T) {
		e.user("dave", wardtest.User{})
		n, _, err := e.client.Send(ctx, bellsdk.Message{UserID: "dave", Template: "promo.sale", Data: map[string]string{"item": "socks"}})
		if err != nil {
			t.Fatal(err)
		}
		e.hook.wait(t, "notification promo.sale Sale Half off socks.")
		eventually(t, "the webhook delivered", func() bool {
			got, err := e.client.Notification(ctx, n.GetId())
			return err == nil && slices.Equal(states(got), []string{"webhook delivered"})
		})
	})

	t.Run("ward texts", func(t *testing.T) {
		e.text.drain()
		body := func(kind, to string) map[string]any {
			return map[string]any{"type": kind, "timestamp": time.Now(), "data": map[string]any{
				"appId": appID, "appName": "Shop", "to": to, "code": "123456", "purpose": "sign_in", "language": "zh-CN",
				"expireTime": time.Now().Add(5 * time.Minute),
			}}
		}
		if code := e.postText("msg_1", body("sms.code", "+8613900139000"), e.textKey); code != http.StatusNoContent {
			t.Fatalf("code: %d", code)
		}
		text := e.text.next(t)
		if text.To != "+8613900139000" || !strings.Contains(text.Text, "123456") || !strings.Contains(text.Text, "【Shop】") || !strings.Contains(text.Text, "5 分钟") {
			t.Errorf("text: %+v", text)
		}
		// ward's retry of the same message sends nothing more.
		if code := e.postText("msg_1", body("sms.code", "+8613900139000"), e.textKey); code != http.StatusNoContent {
			t.Errorf("again: %d", code)
		}
		e.text.none(t)
		if code := e.postText("msg_2", body("sms.notice", "+8613900139001"), e.textKey); code != http.StatusNoContent {
			t.Errorf("notice: %d", code)
		}
		if text := e.text.next(t); text.To != "+8613900139001" {
			t.Errorf("notice: %+v", text)
		}
		if code := e.postText("msg_3", body("sms.code", "+8613900139000"), hail.NewSecret()); code != http.StatusUnauthorized {
			t.Errorf("forged: %d", code)
		}
		other := body("sms.code", "+8613900139000")
		other["data"].(map[string]any)["appId"] = "other"
		for id, b := range map[string]any{"msg_4": other, "msg_5": body("sms.other", "+8613900139000"), "msg_6": body("sms.code", "12345"), "msg_7": "nope"} {
			if code := e.postText(id, b, e.textKey); code != http.StatusNoContent {
				t.Errorf("%s: %d", id, code)
			}
		}
		e.text.none(t)
	})

	t.Run("refusals", func(t *testing.T) {
		code := status.Code
		if _, _, err := e.client.Send(ctx, bellsdk.Message{UserID: "x", Template: "nope"}); code(err) != codes.NotFound {
			t.Errorf("unknown template: %v", err)
		}
		if _, _, err := e.client.Send(ctx, bellsdk.Message{Template: "order.shipped"}); code(err) != codes.InvalidArgument {
			t.Errorf("no recipient: %v", err)
		}
		if _, _, err := e.client.Send(ctx, bellsdk.Message{UserID: "x", Template: "order.shipped", Channels: []bellsdk.Channel{bellsdk.ChannelWebhook}}); code(err) != codes.InvalidArgument {
			t.Errorf("a channel of another template: %v", err)
		}
		if _, err := e.client.Notification(ctx, "nope"); code(err) != codes.NotFound {
			t.Errorf("unknown notification: %v", err)
		}
		if _, err := e.client.Inbox.GetUnreadCount(ctx, &bellv1.GetUnreadCountRequest{}); code(err) != codes.InvalidArgument {
			t.Errorf("a backend for no user: %v", err)
		}
		wrong, err := bellsdk.Dial(bellsdk.ClientConfig{Address: e.addrs["grpc"].String(), Key: "bk_wrongwrongwrongwrongwrongwrongwrong", Insecure: true})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = wrong.Close() }()
		if _, _, err := wrong.Send(ctx, bellsdk.Message{UserID: "x", Template: "order.shipped"}); code(err) != codes.Unauthenticated {
			t.Errorf("a wrong key: %v", err)
		}
		// A user may not send, nor read another app's.
		if c := e.call(http.MethodPost, "/v1/notifications", e.token("alice"), map[string]any{"template": "order.shipped", "recipient": map[string]any{"userId": "bob"}}, nil); c != http.StatusForbidden {
			t.Errorf("a user sends: %d", c)
		}
		if c := e.call(http.MethodGet, "/v1/inbox", "", nil, nil); c != http.StatusUnauthorized {
			t.Errorf("no token: %d", c)
		}
		if c := e.call(http.MethodGet, "/v1/inbox?pageToken=bad", e.token("alice"), nil, nil); c != http.StatusBadRequest {
			t.Errorf("a bad page token: %d", c)
		}
		// A backend's call over HTTP, for a user.
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+e.addrs["http"].String()+"/v1/inbox:unreadCount", nil)
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Bell-User-Id", "alice")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("a backend over HTTP: %d", resp.StatusCode)
		}
	})

	t.Run("paging", func(t *testing.T) {
		e.user("erin", wardtest.User{})
		for i := range 3 {
			if _, _, err := e.client.Send(ctx, bellsdk.Message{UserID: "erin", Template: "order.shipped", Channels: []bellsdk.Channel{bellsdk.ChannelInbox}, Data: map[string]string{"order": "F-" + string(rune('0'+i))}}); err != nil {
				t.Fatal(err)
			}
		}
		eventually(t, "three items", func() bool {
			n, err := e.client.UnreadCount(ctx, "erin")
			return err == nil && n == 3
		})
		var titles []string
		token := ""
		for {
			page, err := e.client.ListInbox(ctx, "erin", &bellv1.ListInboxRequest{PageSize: 2, PageToken: token, UnreadOnly: true})
			if err != nil {
				t.Fatal(err)
			}
			for _, it := range page.GetItems() {
				titles = append(titles, it.GetTitle())
			}
			if token = page.GetNextPageToken(); token == "" {
				break
			}
		}
		slices.Sort(titles)
		if !slices.Equal(titles, []string{"Order F-0 shipped", "Order F-1 shipped", "Order F-2 shipped"}) {
			t.Errorf("titles: %v", titles)
		}
		if _, err := e.client.ListInbox(ctx, "erin", &bellv1.ListInboxRequest{PageSize: 1000}); status.Code(err) != codes.InvalidArgument {
			t.Errorf("a large page: %v", err)
		}
	})

	t.Run("health", func(t *testing.T) {
		for _, path := range []string{"/livez", "/readyz", "/metrics"} {
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+e.addrs["internal"].String()+path, nil)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Errorf("%s: %d", path, resp.StatusCode)
			}
		}
	})
}

// A backend whose context carries alice's token still calls as itself, for
// the user it names.
func TestBackendWithAUsersToken(t *testing.T) {
	t.Parallel()
	e := start(t)
	e.user("alice", wardtest.User{})
	e.user("bob", wardtest.User{})
	asAlice := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+e.token("alice"))
	for _, user := range []string{"alice", "bob"} {
		n, _, err := e.client.Send(asAlice, bellsdk.Message{UserID: user, Template: "order.shipped", Data: map[string]string{"order": "T-1"}})
		if err != nil {
			t.Fatal(err)
		}
		e.settled(n.GetId())
	}
	if n, err := e.client.MarkAllRead(asAlice, "bob", time.Time{}); err != nil || n != 0 {
		t.Errorf("mark bob's read: %d %v", n, err)
	}
	for user, want := range map[string]int64{"alice": 1, "bob": 0} {
		if n, err := e.client.UnreadCount(t.Context(), user); err != nil || n != want {
			t.Errorf("%s has %d unread, want %d: %v", user, n, want, err)
		}
	}
}
