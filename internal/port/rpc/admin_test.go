package rpc

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	adminv1 "github.com/luminyra/bell/api/gen/go/bell/admin/v1"
	bellv1 "github.com/luminyra/bell/api/gen/go/bell/v1"
	"github.com/luminyra/bell/internal/application/catalog"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
)

// TestViewerMethods checks that the methods a viewer may call exist, and
// that those of them that are not a GET are the two known to change nothing.
func TestViewerMethods(t *testing.T) {
	var names []string
	for _, m := range adminv1.AdminService_ServiceDesc.Methods {
		names = append(names, m.MethodName)
	}
	for name := range viewerMethods {
		if !slices.Contains(names, name) {
			t.Errorf("no method %s", name)
		}
		if !strings.HasPrefix(name, "Get") && !strings.HasPrefix(name, "List") && name != "SearchNotifications" && name != "PreviewTemplate" {
			t.Errorf("%s may change something", name)
		}
	}
	if adminPrefix != "/"+adminv1.AdminService_ServiceDesc.ServiceName+"/" {
		t.Error("the prefix of another service")
	}
}

// TestBuiltinContent checks that a built-in template that comes back from the
// console is known as one: a preview compares them as JSON.
func TestBuiltinContent(t *testing.T) {
	set, err := templates.Load(templates.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for name, d := range set.Definitions() {
		back, err := definition(contentOf(d))
		if err != nil {
			t.Fatal(name, err)
		}
		want, _ := json.Marshal(d)
		got, _ := json.Marshal(back)
		if string(got) != string(want) {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}

func TestMask(t *testing.T) {
	n := notify.Notification{
		Recipient:  notify.Recipient{UserID: "u-1", Email: "al.ice@example.com", Phone: "+8613800138000", Chats: map[notify.Channel]notify.Chat{notify.WeCom: {ID: "zhangsan"}, notify.Feishu: {Group: "ops"}}},
		Deliveries: []notify.Delivery{{Address: "openid-of-someone"}, {Address: "group:ops"}},
	}
	addresses := addressesOf(n)
	for text, want := range map[string]string{
		"":                            "",
		"550 5.1.1 no such mailbox":   "550 5.1.1 no such mailbox",
		"<AL.ice@example.com>: full":  "<a***@example.com>: full",
		"ask bob@example.org, please": "ask b***@example.org, please",
		"13800138000 is off":          "13*****8000 is off",
		"8613800138000 is off":        "86*******8000 is off",
		"+4915112345678 is off":       "+49*******5678 is off",
		"zhangsan not in openid-of-someone, group:ops, code 40013": "******an not in op***********eone, group:ops, code 40013",
	} {
		if got := maskText(text, addresses); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
	r := &bellv1.Recipient{UserId: "u-1", Email: "al.ice@example.com", Phone: "+8613800138000", WecomUserId: "zhangsan", FeishuGroup: "ops"}
	maskRecipient(r)
	if r.UserId != "u-1" || r.Email != "a***@example.com" || r.Phone != "+86*******8000" || r.WecomUserId != "******an" || r.FeishuGroup != "ops" || r.DingtalkUserId != "" {
		t.Errorf("recipient: %+v", r)
	}
}

// TestDataHidden checks whose data an admin sees: that of an optional
// category, not that of a required one or of one that the configuration has
// no more, which may have been required.
func TestDataHidden(t *testing.T) {
	set, err := templates.Load(templates.Options{Categories: []templates.Category{{Name: "orders"}, {Name: "security", Required: true}}}, fstest.MapFS{})
	if err != nil {
		t.Fatal(err)
	}
	s := &Admin{Catalog: &catalog.Service{Builtin: set}}
	ctx := context.WithValue(t.Context(), operatorKey{}, Operator{ID: "u", Admin: true})
	for category, hidden := range map[string]bool{"orders": false, "security": true, "gone": true} {
		n := s.notification(ctx, notify.Notification{Category: category, Data: map[string]string{"code": "123456"}})
		if n.GetDataHidden() != hidden || (n.GetNotification().GetData()["code"] == "") != hidden {
			t.Errorf("%s: %v", category, n)
		}
	}
}
