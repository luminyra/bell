package operators_test

import (
	"maps"
	"slices"
	"testing"

	"github.com/luminyra/bell/internal/application/operators"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
)

// TestTakes goes through every template that comes with bell: all but those
// named here are refused, so that a new one is until somebody lists it.
func TestTakes(t *testing.T) {
	set, err := templates.Load(templates.Options{})
	if err != nil {
		t.Fatal(err)
	}
	sources := map[string]string{"lark.report.created": "lark:1", "murmur.report.post": "murmur:1", "murmur.report.comment": "murmur:1", "bell.test": ""}
	taken := 0
	for _, name := range append(slices.Collect(maps.Keys(set.Definitions())), "order.shipped", "") {
		for _, thread := range []string{"", "lark:1", "murmur:1", "coffer:1", "till:1", "larks:1"} {
			n := notify.Notification{Template: name, Thread: notify.Thread{Key: thread}, Recipient: notify.Recipient{UserID: "u"}}
			source, known := sources[name]
			if want := known && source == thread; operators.Takes(n) != want {
				t.Errorf("%s of %q: %v", name, thread, !want)
			} else if want {
				taken++
			}
		}
	}
	if taken != len(sources) {
		t.Errorf("takes %d templates", taken)
	}
}

func TestTakesNothingElse(t *testing.T) {
	report := func(change func(*notify.Notification)) notify.Notification {
		n := notify.Notification{Template: "lark.report.created", Thread: notify.Thread{Key: "lark:1"}, Recipient: notify.Recipient{UserID: "u"},
			Data: map[string]string{"app": "Shop", "kind": "spam", "report": "1", "url": "https://c.example"}}
		if change != nil {
			change(&n)
		}
		return n
	}
	if !operators.Takes(report(nil)) {
		t.Error("a report is refused")
	}
	for name, change := range map[string]func(*notify.Notification){
		"another value": func(n *notify.Notification) { n.Data["reporter"] = "ann" },
		"an email":      func(n *notify.Notification) { n.Recipient.Email = "a@example.com" },
		"a phone":       func(n *notify.Notification) { n.Recipient = notify.Recipient{Phone: "+8613800138000"} },
		"a group": func(n *notify.Notification) {
			n.Recipient.Chats = map[notify.Channel]notify.Chat{notify.Feishu: {Group: "ops"}}
		},
		"nobody": func(n *notify.Notification) { n.Recipient.UserID = "" },
	} {
		if operators.Takes(report(change)) {
			t.Errorf("%s is taken", name)
		}
	}
	for _, c := range notify.Channels {
		if want := slices.Contains([]notify.Channel{notify.Inbox, notify.Email, notify.Push}, c); operators.Uses(c) != want {
			t.Errorf("%s: %v", c, !want)
		}
	}
}
