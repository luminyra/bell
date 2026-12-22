//go:build integration

package notifications_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"github.com/luminyra/bell/internal/adapter/chat"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
)

// chats records the chat messages sent and fails those to the addresses in
// errs.
type chats struct {
	senders
	sent *[]string
	errs map[string]error
}

func (c chats) Chat(_ context.Context, _ string, ch notify.Channel, m chat.Message) (string, error) {
	to := notify.Chat{ID: m.To, Group: m.Group}.Address()
	if err := c.errs[to]; err != nil {
		return "", err
	}
	*c.sent = append(*c.sent, fmt.Sprintf("%s %s %s%s %v", ch, to, m.Text, m.Template, m.Params))
	return "id-" + to, nil
}

// wechatWard is a ward that knows users' openids, and counts the questions.
type wechatWard struct {
	directory
	asked *int
}

func (w wechatWard) WeChatOpenID(ctx context.Context, _, user, account string) (string, error) {
	if ctx.Value(inTx{}) != nil {
		w.t.Error("ward called inside a transaction")
	}
	*w.asked++
	if user == "stranger" {
		return "", nil
	}
	return account + "-" + user, nil
}

func setupChats(t *testing.T) (*notifications.Service, *staged, chats, *int) {
	t.Helper()
	s, st := setup(t)
	set, err := templates.Load(templates.Options{
		Categories: []templates.Category{{Name: "c"}, {Name: "urgent", Required: true}},
		Templates: []templates.Template{
			{Name: "alert", Category: "c", Channels: []notify.Channel{notify.WeCom},
				Fallback: map[notify.Channel]notify.Channel{notify.WeCom: notify.Feishu, notify.Feishu: notify.WeChat, notify.WeChat: notify.Email},
				WeChat:   templates.WeChatTemplate{Template: "TPL", Params: map[string]string{"thing1": "what"}}},
			{Name: "urgent", Category: "urgent", Channels: []notify.Channel{notify.DingTalk}},
		},
	}, fstest.MapFS{"en.toml": {Data: []byte(`
alert = { wecom = { text = "{what} is down" }, feishu = { text = "{what} fell" }, email = { subject = "S", text = "T" } }
urgent = { dingtalk = { text = "now" } }`)}})
	if err != nil {
		t.Fatal(err)
	}
	c, asked := chats{sent: new([]string), errs: map[string]error{}}, new(int)
	s.Templates, s.Senders, s.Directory = set, c, wechatWard{directory{t: t}, asked}
	app := s.Apps["a"]
	app.Chats = map[notify.Channel]notifications.ChatApp{
		notify.WeCom: {People: true, Groups: []string{"ops"}}, notify.Feishu: {People: true}, notify.DingTalk: {Groups: []string{"ops"}},
		notify.WeChat: {People: true, Account: "wx"},
	}
	s.Apps["a"] = app
	return s, st, c, asked
}

func to(c notify.Channel, x notify.Chat) map[notify.Channel]notify.Chat {
	return map[notify.Channel]notify.Chat{c: x}
}

func TestChats(t *testing.T) {
	s, st, c, asked := setupChats(t)
	ctx := t.Context()
	send := func(d notifications.Draft) string {
		t.Helper()
		*c.sent = nil
		if d.Data == nil {
			d.Data = map[string]string{"what": "<@all> db"}
		}
		n, _, err := s.Send(ctx, "a", d)
		if err != nil {
			t.Fatal(err)
		}
		run(t, s, st) //nolint:contextcheck // run takes its context from t.
		return n.ID
	}
	expect := func(what, id string, wantStates, wantSent []string) {
		t.Helper()
		if got := states(t, s, id); !slices.Equal(got, wantStates) {
			t.Errorf("%s: states %q, want %q", what, got, wantStates)
		}
		if !slices.Equal(*c.sent, wantSent) {
			t.Errorf("%s: sent %q, want %q", what, *c.sent, wantSent)
		}
	}

	// To a person and to a group. A value cannot add a mention.
	id := send(notifications.Draft{Recipient: notify.Recipient{Chats: to(notify.WeCom, notify.Chat{ID: "zhang.san"})}, Template: "alert"})
	expect("person", id, []string{"wecom sent "}, []string{"wecom zhang.san ＜@all＞ db is down []"})
	n, _ := s.Get(ctx, "a", id)
	if d := n.Deliveries[0]; d.ProviderID != "id-zhang.san" || n.Recipient.Chats[notify.WeCom].ID != "zhang.san" {
		t.Errorf("person: %+v", n)
	}
	id = send(notifications.Draft{Recipient: notify.Recipient{Chats: to(notify.WeCom, notify.Chat{Group: "ops"})}, Template: "alert"})
	expect("group", id, []string{"wecom sent "}, []string{"wecom group:ops ＜@all＞ db is down []"})

	// Refused in WeCom, no address in Feishu, then the openid that ward has.
	*asked = 0
	c.errs["zhang"] = fmt.Errorf("%w: no", notifications.ErrRefused)
	id = send(notifications.Draft{Recipient: notify.Recipient{UserID: "u", Chats: to(notify.WeCom, notify.Chat{ID: "zhang"})}, Template: "alert"})
	expect("fallbacks", id, []string{"wecom failed refused", "feishu skipped no_address", "wechat sent "}, []string{"wechat wx-u TPL [{thing1 <@all> db}]"})
	// One that ward does not have falls back once more.
	id = send(notifications.Draft{Recipient: notify.Recipient{UserID: "stranger"}, Template: "alert"})
	expect("no openid", id, []string{"wecom skipped no_address", "feishu skipped no_address", "wechat skipped no_address", "email sent "}, nil)
	// A named openid is used as it is, without asking ward.
	*asked = 0
	id = send(notifications.Draft{Recipient: notify.Recipient{UserID: "u", Chats: to(notify.WeChat, notify.Chat{ID: "o-1"})}, Template: "alert", Channels: []notify.Channel{notify.WeChat}})
	expect("named openid", id, []string{"wechat sent "}, []string{"wechat o-1 TPL [{thing1 <@all> db}]"})
	if *asked != 0 {
		t.Error("ward asked for an openid that was named")
	}
	// A value the template needs is missing.
	id = send(notifications.Draft{Recipient: notify.Recipient{UserID: "u"}, Template: "alert", Channels: []notify.Channel{notify.WeChat}, Data: map[string]string{"other": "x"}})
	expect("no value", id, []string{"wechat failed refused", "email sent "}, nil)

	// DingTalk has only a group robot.
	id = send(notifications.Draft{Recipient: notify.Recipient{Chats: to(notify.DingTalk, notify.Chat{ID: "m1"})}, Template: "urgent"})
	expect("no app", id, []string{"dingtalk skipped not_configured"}, nil)

	// A failure that may pass is returned for the relay.
	c.errs["busy"] = errors.New("busy")
	n, _, err := s.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{Chats: to(notify.WeCom, notify.Chat{ID: "busy"})}, Template: "alert", Data: map[string]string{"what": "db"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range st.take() {
		if err := s.Plan(ctx, string(m.Payload)); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range st.take() {
		if err := s.Deliver(ctx, string(m.Payload)); err == nil {
			t.Error("a busy platform not tried again")
		}
	}
	if got, _ := s.Get(ctx, "a", n.ID); got.Deliveries[0].State != notify.Pending || got.Deliveries[0].Attempts != 1 || got.Deliveries[0].Error != "busy" {
		t.Errorf("busy: %+v", got.Deliveries[0])
	}
}

// TestChatPreferences checks that opt-outs and quiet hours hold for the chat
// channels as for push, and that a required category ignores them.
func TestChatPreferences(t *testing.T) {
	s, st, c, _ := setupChats(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 23, 23, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	u := notifications.User{App: "a", ID: "u"}
	if _, err := s.SetPreferences(ctx, u, notify.Preferences{
		Quiet: notify.QuietHours{Start: "22:00", End: "07:00"}, OptOuts: []notify.OptOut{{Category: "c", Channel: notify.WeCom}},
	}); err != nil {
		t.Fatal(err)
	}
	plan := func(d notifications.Draft) []notify.Delivery {
		t.Helper()
		n, _, err := s.Send(ctx, "a", d)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range st.take() {
			if err := s.Plan(ctx, string(m.Payload)); err != nil {
				t.Fatal(err)
			}
		}
		n, err = s.Get(ctx, "a", n.ID)
		if err != nil {
			t.Fatal(err)
		}
		return n.Deliveries
	}
	who := notify.Recipient{UserID: "u", Chats: map[notify.Channel]notify.Chat{
		notify.WeCom: {ID: "z"}, notify.Feishu: {ID: "ou_1"}, notify.DingTalk: {Group: "ops"},
	}}
	ds := plan(notifications.Draft{Recipient: who, Template: "alert", Data: map[string]string{"what": "x"}})
	morning := time.Date(2026, 12, 24, 7, 0, 0, 0, time.UTC)
	if len(ds) != 2 || ds[0].Reason != notify.ReasonOptedOut || ds[1].Channel != notify.Feishu || !ds[1].DeliverTime.Equal(morning) {
		t.Errorf("optional: %+v", ds)
	}
	if ds := plan(notifications.Draft{Recipient: who, Template: "urgent"}); len(ds) != 1 || !ds[0].DeliverTime.IsZero() || ds[0].Address != "group:ops" {
		t.Errorf("required: %+v", ds)
	}
	// Without a user there is no one whose preferences hold.
	who.UserID = ""
	if ds := plan(notifications.Draft{Recipient: who, Template: "alert"}); len(ds) != 1 || ds[0].State != notify.Pending || !ds[0].DeliverTime.IsZero() {
		t.Errorf("no user: %+v", ds)
	}
	if len(*c.sent) != 0 {
		t.Errorf("sent: %v", *c.sent)
	}
	// A disabled user is reached only where the notification says.
	s.Directory = directory{t: t, contact: &notifications.Contact{Found: true, Disabled: true}}
	who = notify.Recipient{UserID: "u2", Chats: to(notify.Feishu, notify.Chat{ID: "ou_1"})}
	if ds := plan(notifications.Draft{Recipient: who, Template: "alert"}); len(ds) != 2 || ds[0].Reason != notify.ReasonUnknownUser || ds[1].State != notify.Pending {
		t.Errorf("disabled: %+v", ds)
	}
}

func TestChatRecipients(t *testing.T) {
	s, _, _, _ := setupChats(t)
	for name, x := range map[string]map[notify.Channel]notify.Chat{
		"everyone":       to(notify.WeCom, notify.Chat{ID: "@all"}),
		"two people":     to(notify.WeCom, notify.Chat{ID: "a|b"}),
		"a group as one": to(notify.WeCom, notify.Chat{ID: "group:ops"}),
		"empty":          to(notify.WeCom, notify.Chat{}),
		"both":           to(notify.WeCom, notify.Chat{ID: "a", Group: "ops"}),
		"unknown group":  to(notify.WeCom, notify.Chat{Group: "dev"}),
		"another's":      to(notify.Feishu, notify.Chat{Group: "ops"}),
	} {
		if _, _, err := s.Send(t.Context(), "a", notifications.Draft{Recipient: notify.Recipient{Chats: x}, Template: "alert"}); !errors.Is(err, notify.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
