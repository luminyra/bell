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
	"github.com/luminyra/coffer/event"
	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/nats-io/nats.go/jetstream"
)

type inboxItem struct {
	ID, Title, Body, Outcome        string
	ExpireTime, CloseTime, ReadTime *time.Time
}

// inbox returns the items of a user of the app, the newest first.
func (e *env) inbox(user string) []inboxItem {
	e.t.Helper()
	var page struct{ Items []inboxItem }
	if code := e.call(http.MethodGet, "/v1/inbox", e.token(user), nil, &page); code != http.StatusOK {
		e.t.Fatalf("inbox of %s: %d", user, code)
	}
	return page.Items
}

// titled waits until the items of a user have titles.
func (e *env) titled(user string, titles ...string) []inboxItem {
	e.t.Helper()
	var items []inboxItem
	eventually(e.t, user+" has "+strings.Join(titles, ", "), func() bool {
		items = e.inbox(user)
		got := make([]string, len(items))
		for i, it := range items {
			got[i] = it.Title
		}
		return slices.Equal(got, titles)
	})
	return items
}

// TestCoffer publishes coffer's events as coffer does, and follows what
// those who may approve and the owner of the agent are told.
func TestCoffer(t *testing.T) {
	e := startWith(t, `[coffer]
enabled = true
`)
	ctx := t.Context()
	js, err := jetstream.New(e.nc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := js.CreateStream(ctx, jetstream.StreamConfig{Name: "COFFER_EVENTS", Subjects: []string{"coffer.events.>"}}); err != nil {
		t.Fatal(err)
	}
	pub := dovenats.NewPublisher(js)
	publish := func(id string, typ event.Type, d event.ApprovalData) {
		t.Helper()
		body, err := json.Marshal(event.Message[event.ApprovalData]{Type: typ, Timestamp: time.Now(), Data: d})
		if err != nil {
			t.Fatal(err)
		}
		if err := pub.Publish(ctx, dove.Message{ID: id, Key: d.InvocationID, Topic: event.Subject("", d.AppID, typ), Payload: body}); err != nil {
			t.Fatal(err)
		}
	}

	e.user("ann", wardtest.User{Email: "ann@example.com", EmailVerified: true}, "tok-ann")
	e.user("liu", wardtest.User{})
	e.user("bot", wardtest.User{Email: "bot@example.com", EmailVerified: true, Roles: []string{"agent"}})
	e.user("owner", wardtest.User{Email: "owner@example.com", EmailVerified: true})
	e.user("member", wardtest.User{Email: "member@example.com", EmailVerified: true})
	e.ward.SetOrganization(appID, "org_1", wardtest.Member{UserID: "member", Roles: []string{"builder"}},
		wardtest.Member{UserID: "ann", Roles: []string{"credential_admin"}}, wardtest.Member{UserID: "bot", Roles: []string{"credential_admin"}},
		wardtest.Member{UserID: "owner"}, wardtest.Member{UserID: "liu", Roles: []string{"credential_admin"}})
	if code := e.call(http.MethodPut, "/v1/preferences", e.token("liu"), map[string]any{"locale": "zh-CN"}, nil); code != http.StatusOK {
		t.Fatalf("preferences: %d", code)
	}

	now := time.Now().UTC()
	d := event.ApprovalData{
		AppID: appID, UserID: "machine_7", OwnerID: "owner", OrganizationID: "org_1", InvocationID: "inv-1", Action: "github.issues.comment",
		Effect: event.Write, CredentialID: "cred-1", CredentialName: "Release bot", GrantorID: "ann",
		RequestTime: now, ExpireTime: now.Add(time.Hour), URL: "https://coffer.example/invocations/inv-1",
	}
	until := d.ExpireTime.Format("2006-01-02 15:04 UTC")
	publish("req-1", event.ApprovalRequested, d)
	mail := e.mail.next(t)
	if mail.To != "ann@example.com" || mail.Subject != "Approval needed: github.issues.comment" || !strings.Contains(mail.Text, "Release bot") ||
		!strings.Contains(mail.Text, until) || !strings.Contains(mail.Text, d.URL) {
		t.Errorf("mail: %+v", mail)
	}
	for _, id := range []string{"machine_7", "owner", "cred-1", "org_1"} {
		if strings.Contains(mail.Text, id) {
			t.Errorf("the mail names %s: %s", id, mail.Text)
		}
	}
	if p := e.push.next(t); p.Token != "tok-ann" || p.Notification.Title != "Approval needed" {
		t.Errorf("push: %+v", p)
	}
	open := e.titled("ann", "Approval needed: github.issues.comment")[0]
	if open.CloseTime != nil || open.Outcome != "" || open.ExpireTime == nil || !open.ExpireTime.Equal(d.ExpireTime.Truncate(time.Microsecond)) {
		t.Errorf("open item: %+v", open)
	}
	e.titled("liu", "待批准：github.issues.comment")
	e.mail.none(t) // nor to the agent, to other members, or twice.

	// Approved: whoever was asked sees so, and the owner hears of it.
	d.DeciderID, d.DecideTime = "ann", now.Add(time.Minute)
	publish("ok-1", event.ApprovalApproved, d)
	if mail := e.mail.next(t); mail.To != "owner@example.com" || mail.Subject != "Approved: github.issues.comment" {
		t.Errorf("mail to the owner: %+v", mail)
	}
	if it := e.titled("ann", "Approved: github.issues.comment")[0]; it.ID != open.ID || it.Outcome != "approved" || it.CloseTime == nil {
		t.Errorf("closed item: %+v", it)
	}
	if it := e.titled("liu", "已批准：github.issues.comment")[0]; !strings.Contains(it.Body, "无需再处理") {
		t.Errorf("closed item: %+v", it)
	}
	e.titled("owner", "Approved: github.issues.comment")

	// The approval is not used in time: the owner hears, and the item keeps
	// the decision.
	publish("late-1", event.ApprovalExpired, d)
	if mail := e.mail.next(t); mail.To != "owner@example.com" || mail.Subject != "Approval ran out: github.issues.comment" {
		t.Errorf("mail to the owner: %+v", mail)
	}
	e.titled("ann", "Approved: github.issues.comment")

	// Asked for again, twice, and nobody decides.
	again := func(id string, after time.Duration) event.ApprovalData {
		x := d
		x.DeciderID, x.DecideTime = "", time.Time{}
		x.RequestTime, x.ExpireTime = now.Add(after), now.Add(after+time.Hour)
		publish(id, event.ApprovalRequested, x)
		return x
	}
	again("req-2", 2*time.Minute)
	e.titled("ann", "Approval needed: github.issues.comment", "Approved: github.issues.comment")
	e.mail.next(t)
	last := again("req-3", 3*time.Minute)
	items := e.titled("ann", "Approval needed: github.issues.comment", "Asked again: github.issues.comment", "Approved: github.issues.comment")
	if items[1].Outcome != "superseded" {
		t.Errorf("superseded item: %+v", items[1])
	}
	e.mail.next(t)
	publish("late-3", event.ApprovalExpired, last)
	e.titled("ann", "Expired: github.issues.comment", "Asked again: github.issues.comment", "Approved: github.issues.comment")
	if mail := e.mail.next(t); mail.To != "owner@example.com" || mail.Subject != "Not approved in time: github.issues.comment" {
		t.Errorf("mail to the owner: %+v", mail)
	}

	// The outcome comes before the request, which is then not sent at all.
	early := d
	early.InvocationID, early.UserID, early.OwnerID = "inv-2", "machine_8", ""
	publish("no-2", event.ApprovalDenied, early)
	eventually(t, "the denial", func() bool { return e.count("closed_threads WHERE thread = 'coffer:inv-2'") == 1 })
	early.DeciderID = ""
	publish("req-4", event.ApprovalRequested, early)
	early.InvocationID, early.AppID = "inv-3", "games"
	publish("req-5", event.ApprovalRequested, early)

	// A person's own credential: they are asked, and nobody else.
	own := d
	own.InvocationID, own.OrganizationID, own.GrantorID, own.DeciderID = "inv-4", "", "owner", ""
	publish("req-6", event.ApprovalRequested, own)
	if mail := e.mail.next(t); mail.To != "owner@example.com" || mail.Subject != "Approval needed: github.issues.comment" {
		t.Errorf("mail to the grantor: %+v", mail)
	}
	// A request settled before its inbox item is made has none.
	e.titled("owner", "Approval needed: github.issues.comment", "Not approved in time: github.issues.comment", "Approval ran out: github.issues.comment", "Approved: github.issues.comment")
	own.DeciderID = "owner"
	publish("no-6", event.ApprovalDenied, own)
	e.titled("owner", "Denied: github.issues.comment", "Not approved in time: github.issues.comment", "Approval ran out: github.issues.comment", "Approved: github.issues.comment")
	e.mail.none(t)
	if n := e.count("notifications WHERE thread = 'coffer:inv-2' OR thread = 'coffer:inv-3'"); n != 0 {
		t.Errorf("%d late notifications", n)
	}
}
