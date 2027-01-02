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

// cofferEvents returns a function that publishes as coffer does.
func (e *env) cofferEvents() func(id string, typ event.Type, d event.ApprovalData) {
	e.t.Helper()
	js, err := jetstream.New(e.nc)
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := js.CreateStream(e.t.Context(), jetstream.StreamConfig{Name: "COFFER_EVENTS", Subjects: []string{"coffer.events.>"}}); err != nil {
		e.t.Fatal(err)
	}
	pub := dovenats.NewPublisher(js)
	return func(id string, typ event.Type, d event.ApprovalData) {
		e.t.Helper()
		body, err := json.Marshal(event.Message[event.ApprovalData]{Type: typ, Timestamp: time.Now(), Data: d})
		if err != nil {
			e.t.Fatal(err)
		}
		if err := pub.Publish(e.t.Context(), dove.Message{ID: id, Key: d.InvocationID, Topic: event.Subject("", d.AppID, typ), Payload: body}); err != nil {
			e.t.Fatal(err)
		}
	}
}

// TestCofferTodosClose follows what closes a request in an inbox besides a
// decision: it is canceled, its time is over and no event says so, or who was
// asked may no longer decide.
func TestCofferTodosClose(t *testing.T) {
	t.Parallel()
	e := startWith(t, `[coffer]
enabled = true
check_every = "100ms"
`)
	publish := e.cofferEvents()
	admin := []string{"credential_admin"}
	e.user("ann", wardtest.User{Email: "ann@example.com", EmailVerified: true})
	e.user("liu", wardtest.User{Email: "liu@example.com", EmailVerified: true}, "tok-liu")
	e.user("grantor", wardtest.User{Email: "grantor@example.com", EmailVerified: true})
	e.ward.SetOrganization(appID, "org_1", wardtest.Member{UserID: "ann", Roles: admin}, wardtest.Member{UserID: "liu", Roles: admin}, wardtest.Member{UserID: "grantor"})
	now := time.Now().UTC()
	d := event.ApprovalData{
		AppID: appID, UserID: "machine_7", OwnerID: "owner", OrganizationID: "org_1", InvocationID: "inv-1", Action: "x.y",
		Effect: event.Write, CredentialID: "cred-1", CredentialName: "Release bot", GrantorID: "grantor", RequestTime: now, ExpireTime: now.Add(time.Hour),
	}

	publish("req-1", event.ApprovalRequested, d)
	e.titled("ann", "Approval needed: x.y")
	e.titled("liu", "Approval needed: x.y")
	e.mail.next(t)
	e.mail.next(t)
	publish("gone-1", event.ApprovalCanceled, d)
	if it := e.titled("ann", "Canceled: x.y")[0]; it.Outcome != "canceled" || it.CloseTime == nil {
		t.Errorf("canceled: %+v", it)
	}
	e.titled("liu", "Canceled: x.y")
	e.mail.none(t)

	// liu has quiet hours and leaves the organization: the push that waited
	// for the end of those does not go, and the request closes for them.
	if code := e.call(http.MethodPut, "/v1/preferences", e.token("liu"), map[string]any{
		"timeZone": "UTC", "quietHours": map[string]string{"start": now.Add(-time.Hour).Format("15:04"), "end": now.Add(2 * time.Hour).Format("15:04")},
	}, nil); code != http.StatusOK {
		t.Fatalf("preferences: %d", code)
	}
	d.InvocationID, d.ExpireTime = "inv-2", now.Add(4*time.Hour)
	e.push.drain()
	publish("req-2", event.ApprovalRequested, d)
	e.titled("liu", "Approval needed: x.y", "Canceled: x.y")
	e.titled("ann", "Approval needed: x.y", "Canceled: x.y")
	e.ward.SetOrganization(appID, "org_1", wardtest.Member{UserID: "ann", Roles: admin}, wardtest.Member{UserID: "liu"}, wardtest.Member{UserID: "grantor"})
	if it := e.titled("liu", "No longer yours to decide: x.y", "Canceled: x.y")[0]; it.Outcome != "withdrawn" {
		t.Errorf("withdrawn: %+v", it)
	}
	e.titled("ann", "Approval needed: x.y", "Canceled: x.y")
	// Its time is what bell's clock said, which the database's may be behind.
	if n := e.count("deliveries d JOIN notifications n ON n.id = d.notification_id WHERE n.user_id = 'liu' AND n.thread = 'coffer:inv-2' AND d.channel = 'push' AND d.state = 'pending' AND n.expires_at <= $1", time.Now()); n != 1 {
		t.Errorf("%d pushes wait for the end of the quiet hours without being void", n)
	}
	e.push.none(t)

	// Nobody is left who may decide: the grantor is not told instead.
	e.mail.drain()
	e.ward.SetOrganization(appID, "org_1", wardtest.Member{UserID: "grantor"})
	d.InvocationID = "inv-3"
	publish("req-3", event.ApprovalRequested, d)
	eventually(t, "nobody to ask", func() bool { return strings.Contains(e.log.String(), "nobody to ask") })
	e.titled("ann", "No longer yours to decide: x.y", "Canceled: x.y")
	e.mail.none(t)
	e.titled("grantor")

	// The time is over, and coffer never says so.
	e.ward.SetOrganization(appID, "org_1", wardtest.Member{UserID: "ann", Roles: admin})
	d.InvocationID, d.ExpireTime = "inv-4", time.Now().Add(3*time.Second)
	publish("req-4", event.ApprovalRequested, d)
	e.titled("ann", "Approval needed: x.y", "No longer yours to decide: x.y", "Canceled: x.y")
	if it := e.titled("ann", "Expired: x.y", "No longer yours to decide: x.y", "Canceled: x.y")[0]; it.Outcome != "expired" {
		t.Errorf("overdue: %+v", it)
	}
}

// TestCofferWithoutWard has a request come while ward is down, and ward go
// again before it is delivered, for more tries than a delivery has.
func TestCofferWithoutWard(t *testing.T) {
	t.Parallel()
	e := startWith(t, `[coffer]
enabled = true
`)
	publish := e.cofferEvents()
	e.user("ann", wardtest.User{Email: "ann@example.com", EmailVerified: true})
	e.ward.SetOrganization(appID, "org_1", wardtest.Member{UserID: "ann", Roles: []string{"credential_admin"}})
	now := time.Now().UTC()
	d := event.ApprovalData{AppID: appID, UserID: "machine_7", OwnerID: "ann", OrganizationID: "org_1", InvocationID: "inv-1", Action: "x.y", Effect: event.Read,
		CredentialID: "cred-1", CredentialName: "Bot", GrantorID: "ann", RequestTime: now, ExpireTime: now.Add(time.Hour)}
	e.ward.Break(true)
	publish("req-1", event.ApprovalRequested, d)
	eventually(t, "the event waits", func() bool { return strings.Contains(e.log.String(), "ward does not say who may approve") })
	e.ward.Break(false)
	e.titled("ann", "Approval needed: x.y")
	e.mail.next(t)

	e.ward.Break(true)
	d.DeciderID, d.DecideTime = "bob", now
	publish("ok-1", event.ApprovalApproved, d)
	eventually(t, "the outcome waits", func() bool {
		return e.count("bell_outbox o JOIN notifications n ON o.key_hash = encode(sha256(convert_to(n.id, 'UTF8')), 'hex') WHERE n.template = 'coffer.approval.approved' AND n.state = 'accepted'") >= 2
	})
	e.ward.Break(false)
	if m := e.mail.next(t); m.Subject != "Approved: x.y" {
		t.Errorf("mail: %+v", m)
	}
}

// TestCofferDecidedWhileDelivered has a request denied while it is being put
// in an inbox: the item must not stay open.
func TestCofferDecidedWhileDelivered(t *testing.T) {
	t.Parallel()
	e := startWith(t, `[coffer]
enabled = true
`)
	publish := e.cofferEvents()
	e.user("ann", wardtest.User{})
	e.ward.SetOrganization(appID, "org_1", wardtest.Member{UserID: "ann", Roles: []string{"credential_admin"}})
	now := time.Now().UTC()
	d := event.ApprovalData{AppID: appID, UserID: "machine_7", OrganizationID: "org_1", InvocationID: "inv-1", Action: "x.y", Effect: event.Read,
		CredentialID: "cred-1", CredentialName: "Bot", GrantorID: "ann", RequestTime: now, ExpireTime: now.Add(time.Hour)}
	open := e.gate("BEFORE INSERT", "inbox_items")
	publish("req-1", event.ApprovalRequested, d)
	e.waiting("INSERT INTO inbox_items")
	d.DeciderID = "ann"
	publish("no-1", event.ApprovalDenied, d)
	e.waiting("UPDATE notifications SET expires_at")
	open()
	e.titled("ann", "Denied: x.y")
}

// TestCoffer publishes coffer's events as coffer does, and follows what
// those who may approve and the owner of the agent are told.
func TestCoffer(t *testing.T) {
	t.Parallel()
	e := startWith(t, `[coffer]
enabled = true
`)
	publish := e.cofferEvents()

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
