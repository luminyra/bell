//go:build integration

package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	bellv1 "github.com/luminyra/bell/api/gen/go/bell/v1"
	"github.com/luminyra/bell/internal/adapter/ward/wardtest"
	bellsdk "github.com/luminyra/bell/sdk/go"
)

// chatPlatform is a fake of the APIs of WeCom, DingTalk, Feishu and WeChat.
type chatPlatform struct {
	*httptest.Server
	mu     sync.Mutex
	tokens int
	got    map[string][]string // the bodies by path
}

func startChat(t testing.TB) *chatPlatform {
	t.Helper()
	c := &chatPlatform{got: map[string][]string{}}
	c.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		c.mu.Lock()
		defer c.mu.Unlock()
		switch r.URL.Path {
		case "/cgi-bin/gettoken", "/cgi-bin/stable_token", "/oauth/v3/token":
			c.tokens++
			_, _ = io.WriteString(w, `{"code":0,"access_token":"T","expires_in":7200}`)
			return
		}
		c.got[r.URL.Path] = append(c.got[r.URL.Path], string(body))
		_, _ = io.WriteString(w, `{"errcode":0,"code":0,"msgid":"7","data":{"message_id":"om_1"}}`)
	}))
	t.Cleanup(c.Close)
	return c
}

func (c *chatPlatform) bodies(path string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.got[path])
}

func TestChat(t *testing.T) {
	t.Parallel()
	e := start(t)
	ctx := t.Context()
	e.user("alice", wardtest.User{OpenIDs: map[string]string{"wx1": "o-alice"}})
	n, _, err := e.client.Send(ctx, bellsdk.Message{
		UserID: "alice", WeComUserID: "zhangsan", DingTalkGroup: "ops", FeishuOpenID: "ou_7d8a6e6df7621556",
		Template: "team.alert", Data: map[string]string{"what": "db"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if r := n.GetRecipient(); r.GetWecomUserId() != "zhangsan" || r.GetDingtalkGroup() != "ops" || r.GetFeishuOpenId() == "" {
		t.Errorf("recipient: %v", r)
	}
	got := e.settled(n.GetId())
	if s := states(got); !slices.Equal(s, []string{"wecom sent", "dingtalk sent", "feishu sent", "wechat sent"}) {
		t.Fatalf("deliveries: %v %v", s, got)
	}
	var addresses, ids []string
	for _, d := range got.GetDeliveries() {
		addresses, ids = append(addresses, d.GetAddress()), append(ids, d.GetProviderId())
	}
	if !slices.Equal(addresses, []string{"******an", "group:ops", "ou*************1556", "*****ce"}) || !slices.Equal(ids, []string{"7", "", "om_1", "7"}) {
		t.Errorf("addresses %q, IDs %q", addresses, ids)
	}
	for path, part := range map[string]string{
		"/cgi-bin/message/send": `"touser":"zhangsan"`, "/dingtalk-robot": `"content":"db is down"`,
		"/open-apis/im/v1/messages": `"receive_id":"ou_7d8a6e6df7621556"`, "/cgi-bin/message/template/send": `"touser":"o-alice"`,
	} {
		if b := e.chat.bodies(path); len(b) != 1 || !strings.Contains(b[0], part) || !json.Valid([]byte(b[0])) {
			t.Errorf("%s: %q", path, b)
		}
	}

	// A burst to one robot keeps to its 20 messages a minute; what is over
	// waits and here, after three attempts, fails.
	var sent []string
	for range 22 {
		n, _, err := e.client.Send(ctx, bellsdk.Message{WeComGroup: "ops", Template: "team.alert", Channels: []bellsdk.Channel{bellsdk.ChannelWeCom}, Data: map[string]string{"what": "web"}})
		if err != nil {
			t.Fatal(err)
		}
		sent = append(sent, n.GetId())
	}
	var ok int
	for _, id := range sent {
		if e.settled(id).GetDeliveries()[0].GetState() == bellv1.DeliveryState_DELIVERY_STATE_SENT {
			ok++
		}
	}
	if got := len(e.chat.bodies("/wecom-robot")); ok > 20 || ok < 18 || got != ok {
		t.Errorf("%d sent, %d at the robot", ok, got)
	}

	// The API names a robot, never its URL, and refuses one it does not have.
	if code := e.call(http.MethodPost, "/v1/notifications", key, map[string]any{"template": "team.alert", "recipient": map[string]any{"feishuGroup": "ops"}}, nil); code != http.StatusBadRequest {
		t.Errorf("an unknown group: %d", code)
	}
	for _, secret := range []string{"topsecret", "wecom-secret", "feishu-secret", "wechat-secret"} {
		if strings.Contains(e.log.String(), secret) {
			t.Errorf("the log holds %s", secret)
		}
	}
}
