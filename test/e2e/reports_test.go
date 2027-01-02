//go:build integration

package e2e

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/bell/internal/adapter/ward/wardtest"
	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	larkevent "github.com/luminyra/lark/event"
	murmurevent "github.com/luminyra/murmur/event"
	"github.com/nats-io/nats.go/jetstream"
)

const reported = `[console]
app = "` + console + `"

[coffer]
check_every = "100ms"

[lark]
enabled = true
url = "https://console.test/#/apps/{app}/reports/{report}"

[murmur]
enabled = true
roles = ["murmur.admin", "feed.moderator"]
`

// operatorOf adds a user of the console's app to ward.
func (e *env) setOperator(id string, roles ...string) {
	e.ward.SetUser(console, id, wardtest.User{Email: id + "@ops.example", EmailVerified: true, Roles: roles})
}

// todos waits until what waits for an operator, or did, is titles.
func (e *env) todos(user string, titles ...string) []inboxItem {
	e.t.Helper()
	var items []inboxItem
	eventually(e.t, user+" has "+strings.Join(titles, ", "), func() bool {
		var page struct{ Items []inboxItem }
		if code := e.call(http.MethodGet, "/v1/admin/inbox", e.operator(user), nil, &page); code != http.StatusOK {
			e.t.Fatalf("inbox of %s: %d", user, code)
		}
		items = page.Items
		var got []string
		for _, it := range items {
			got = append(got, it.Title)
		}
		return slices.Equal(got, titles)
	})
	return items
}

// TestReports publishes reports as lark and murmur do, and follows what those
// who settle them see.
func TestReports(t *testing.T) {
	t.Parallel()
	e := startWith(t, reported)
	js, err := jetstream.New(e.nc)
	if err != nil {
		t.Fatal(err)
	}
	for name, prefix := range map[string]string{"LARK_EVENTS": "lark.events", "MURMUR_EVENTS": "murmur.events"} {
		if _, err := js.CreateStream(t.Context(), jetstream.StreamConfig{Name: name, Subjects: []string{prefix + ".>"}}); err != nil {
			t.Fatal(err)
		}
	}
	pub := dovenats.NewPublisher(js)
	publish := func(id, topic string, m any) {
		t.Helper()
		body, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if err := pub.Publish(t.Context(), dove.Message{ID: id, Key: id, Topic: topic, Payload: body}); err != nil {
			t.Fatal(err)
		}
	}
	lark := func(id string, typ larkevent.Type, report int64, outcome larkevent.Outcome) {
		publish(id, larkevent.Subject("", appID, typ), larkevent.Message[larkevent.ReportData]{Type: typ, Timestamp: time.Now(), Data: larkevent.ReportData{
			Conversation: larkevent.Conversation{AppID: appID, ConversationID: 7, ConversationType: larkevent.Group, UserID: "snitch"},
			ReportID:     report, Kind: "spam", ReporterID: "snitch", UserIDs: []string{"spammer"}, MessageCount: 3, Outcome: outcome, Time: time.Now(),
		}})
	}
	murmur := func(id, caseID, comment string) {
		publish(id, murmurevent.Subject("", appID, murmurevent.ReportCreated), murmurevent.Message[murmurevent.ReportData]{Type: murmurevent.ReportCreated, Timestamp: time.Now(),
			Data: murmurevent.ReportData{AppID: appID, CaseID: caseID, ReportID: id, UserID: "snitch", PostID: "post-1", CommentID: comment, AuthorID: "author", Kind: "abuse", CreateTime: time.Now()}})
	}
	settle := func(id, caseID string, r murmurevent.Resolution) {
		publish(id, murmurevent.Subject("", appID, murmurevent.ReportSettled), murmurevent.Message[murmurevent.SettledData]{Type: murmurevent.ReportSettled, Timestamp: time.Now(),
			Data: murmurevent.SettledData{AppID: appID, CaseID: caseID, PostID: "post-1", AuthorID: "author", Resolution: r, ReportCount: 2, SettleTime: time.Now()}})
	}
	e.setOperator("ann", "lark.admin", "murmur.admin", "feed.moderator") // told once all the same.
	e.setOperator("ben", "lark.viewer", "murmur.viewer")
	e.setOperator("cat", "feed.moderator")
	e.user("dan", wardtest.User{Email: "dan@example.com", EmailVerified: true, Roles: []string{"lark.admin"}}) // of the app that is reported in.

	// The report waits for bell to know the app, and its key.
	lark("l-1", larkevent.ReportCreated, 41, "")
	eventually(t, "the report waits for the app", func() bool { return strings.Contains(e.log.String(), "add it in bell's console") })
	do := e.as(t)
	do("POST", appsPath, map[string]any{"appId": console}, nil, 200)
	do("POST", appsPath+"/"+console+":setWardKey", map[string]any{"key": "rk_" + console}, nil, 200)

	it := e.todos("ann", "Messages reported in Shop")[0]
	if it.Body != "Reason: spam. Settle the report in lark's console." || it.ExpireTime != nil || it.CloseTime != nil {
		t.Errorf("%+v", it)
	}
	e.todos("ben")
	e.todos("cat")
	var all string
	if err := e.db.QueryRowContext(t.Context(), "SELECT string_agg(data::text || title || body, ' ') FROM inbox_items").Scan(&all); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"snitch", "spammer"} {
		if strings.Contains(all, name) {
			t.Errorf("a notice names %s: %s", name, all)
		}
	}
	if !strings.Contains(all, "https://console.test/#/apps/shop/reports/41") {
		t.Errorf("no link: %s", all)
	}

	// Two reports of a comment are one case, and one to-do.
	murmur("m-1", "case-1", "comment-1")
	murmur("m-2", "case-1", "comment-1")
	// Deliveries run at once, so the next is reported when these are there.
	e.todos("ann", "A comment was reported in Shop", "Messages reported in Shop")
	e.todos("cat", "A comment was reported in Shop")
	murmur("m-3", "case-2", "")
	e.todos("ann", "A post was reported in Shop", "A comment was reported in Shop", "Messages reported in Shop")
	e.todos("cat", "A post was reported in Shop", "A comment was reported in Shop")

	// Read is not settled, and each marks their own.
	var left struct{ UnreadCount string }
	if code := e.call("POST", "/v1/admin/inbox:markRead", e.operator("cat"), map[string]any{"ids": []string{it.ID}}, &left); code != 200 || left.UnreadCount != "2" {
		t.Errorf("another's item: %d %+v", code, left)
	}
	if code := e.call("POST", "/v1/admin/inbox:markRead", e.operator("ann"), map[string]any{"ids": []string{it.ID}}, &left); code != 200 || left.UnreadCount != "2" {
		t.Errorf("read: %d %+v", code, left)
	}

	// Settled, they close; one whose outcome came first never opens.
	lark("l-2", larkevent.ReportSettled, 41, larkevent.Upheld)
	settle("m-4", "case-1", murmurevent.Dismissed)
	items := e.todos("ann", "A post was reported in Shop", "Report dismissed in Shop", "Report acted on in Shop")
	if items[1].Outcome != "dismissed" || items[2].Outcome != "upheld" || items[2].CloseTime == nil {
		t.Errorf("%+v", items)
	}
	lark("l-4", larkevent.ReportSettled, 42, larkevent.Dismissed)
	eventually(t, "the outcome is kept", func() bool { return e.count("closed_threads WHERE thread = 'lark:42'") == 1 })
	lark("l-3", larkevent.ReportCreated, 42, "")

	// cat loses the role, and with it the report that is open.
	e.setOperator("cat")
	if it := e.todos("cat", "No longer yours to settle: a report in Shop", "Report dismissed in Shop")[0]; it.Outcome != "withdrawn" {
		t.Errorf("%+v", it)
	}
	settle("m-5", "case-2", murmurevent.UserDeleted)
	if it := e.todos("ann", "Report closed in Shop", "Report dismissed in Shop", "Report acted on in Shop")[0]; it.Outcome != "canceled" {
		t.Errorf("%+v", it)
	}

	// The app has its inbox and no other channel, so nothing else was sent.
	e.mail.none(t)
}
