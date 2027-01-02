//go:build integration

package e2e

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/bell/internal/adapter/persistence"
	"github.com/luminyra/bell/internal/adapter/providers"
	"github.com/luminyra/bell/internal/adapter/ward/wardtest"
	"github.com/luminyra/bell/internal/application/settings"
	"github.com/luminyra/bell/internal/bell"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/cask"
	cofferevent "github.com/luminyra/coffer/event"
	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/hail"
	larkevent "github.com/luminyra/lark/event"
	"github.com/luminyra/seal/safe"
	tillevent "github.com/luminyra/till/event"
	"github.com/nats-io/nats.go/jetstream"
)

// larkReports returns a function that publishes a report as lark does.
func (e *env) larkReports() func(event string, report int64) {
	e.t.Helper()
	js, err := jetstream.New(e.nc)
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := js.CreateStream(e.t.Context(), jetstream.StreamConfig{Name: "LARK_EVENTS", Subjects: []string{"lark.events.>"}}); err != nil {
		e.t.Fatal(err)
	}
	pub := dovenats.NewPublisher(js)
	return func(id string, report int64) {
		e.t.Helper()
		body, err := json.Marshal(larkevent.Message[larkevent.ReportData]{Type: larkevent.ReportCreated, Timestamp: time.Now(), Data: larkevent.ReportData{
			Conversation: larkevent.Conversation{AppID: appID, ConversationID: 7, ConversationType: larkevent.Group, UserID: "snitch"},
			ReportID:     report, Kind: "spam", ReporterID: "snitch", UserIDs: []string{"spammer"}, MessageCount: 3, Time: time.Now(),
		}})
		if err != nil {
			e.t.Fatal(err)
		}
		if err := pub.Publish(e.t.Context(), dove.Message{ID: id, Key: id, Topic: larkevent.Subject("", appID, larkevent.ReportCreated), Payload: body}); err != nil {
			e.t.Fatal(err)
		}
	}
}

// asBefore sets up a channel of the console's app in the database, as a bell
// did that did not yet refuse it.
func (e *env) asBefore(c notify.Channel, plain, secrets map[string]string) {
	e.t.Helper()
	db, err := cask.New(e.db, cask.Config{Dialect: cask.Postgres})
	if err != nil {
		e.t.Fatal(err)
	}
	ring, err := safe.Config{Key: masterKey}.Keyring()
	if err != nil {
		e.t.Fatal(err)
	}
	all, err := providers.New(providers.Options{})
	if err != nil {
		e.t.Fatal(err)
	}
	s := &settings.Service{Store: persistence.New(db), Secrets: ring.WithScheme(bell.Scheme), Providers: all}
	if _, err := s.SaveChannel(e.t.Context(), settings.SaveChannel{App: console, Channel: c, Enabled: true, Settings: plain, Secrets: secrets}); err != nil {
		e.t.Fatal(err)
	}
}

// TestNothingButNoticesForOperators has everything that sends through bell send
// for the app that operators sign in to, while an admin of bell has set its
// channels to servers of their own. A sign-in code that got there would make
// that admin an operator of every service.
func TestNothingButNoticesForOperators(t *testing.T) {
	t.Parallel()
	e := startWith(t, strings.Replace(reported, "check_every", "enabled = true\ncheck_every", 1))
	do := e.as(t)
	path := appsPath + "/" + console
	do("POST", appsPath, map[string]any{"appId": console}, nil, 200)
	do("POST", path+":setWardKey", map[string]any{"key": "rk_" + console}, nil, 200)
	e.setOperator("ann", "lark.admin")
	e.ward.SetTargets(console, "ann", wardtest.Target{SessionID: "s", Provider: "fcm", Token: "tok-ann"})

	// Email may be set up, and no channel that is not of the notices.
	do("PUT", path+"/channels/CHANNEL_EMAIL", map[string]any{"enabled": true, "settings": map[string]string{"addr": "127.0.0.1:2525", "from": "bell@example.com", "security": "none"}}, nil, 200)
	twilio, login := map[string]string{"twilio.account_sid": "AC1", "twilio.from": "+15005550006"}, map[string]string{"twilio.password": "secret"}
	hook := map[string]string{"url": "https://mine.example.com/hook", "secret": hail.NewSecret().Encode()}
	do("PUT", path+"/channels/CHANNEL_SMS", map[string]any{"enabled": true, "settings": twilio, "secrets": login}, nil, 400)
	do("PUT", path+"/channels/CHANNEL_WEBHOOK", map[string]any{"enabled": true, "secrets": hook}, nil, 400)
	// One that the database has is not used, tested or turned on again.
	e.asBefore(notify.SMS, twilio, login)
	e.asBefore(notify.Webhook, nil, hook)
	eventually(t, "bell has read the channels", func() bool { return strings.Count(e.log.String(), "a channel is not used") >= 2 })
	do("POST", path+"/channels/CHANNEL_SMS:test", map[string]any{"requestId": "t-1", "address": "+8613900139000"}, nil, 400)
	do("POST", path+"/channels/CHANNEL_SMS:disable", nil, nil, 200)
	do("POST", path+"/channels/CHANNEL_SMS:enable", nil, nil, 400)
	var list struct {
		Channels []struct{ Channel, Problem string }
	}
	do("GET", path+"/channels", nil, &list, 200)
	shown := map[string]bool{}
	for _, c := range list.Channels {
		shown[c.Channel] = c.Problem != ""
	}
	if len(shown) != 5 || !shown["CHANNEL_SMS"] || !shown["CHANNEL_WEBHOOK"] || shown["CHANNEL_EMAIL"] {
		t.Errorf("the channels: %+v", list)
	}

	// ward's codes, till's and coffer's notices.
	code := func(app, to string) map[string]any {
		return map[string]any{"type": "sms.code", "timestamp": time.Now(), "data": map[string]any{
			"appId": app, "appName": "Console", "to": to, "code": "654321", "purpose": "sign_in", "expireTime": time.Now().Add(5 * time.Minute),
		}}
	}
	if got := e.postText("msg_1", code(console, "+8613900139000"), e.textKey); got != http.StatusNoContent {
		t.Errorf("ward's text: %d", got)
	}
	js, err := jetstream.New(e.nc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := js.CreateStream(t.Context(), jetstream.StreamConfig{Name: "TILL_EVENTS", Subjects: []string{"till.events.>"}}); err != nil {
		t.Fatal(err)
	}
	paid, err := json.Marshal(tillevent.Message[any]{Type: tillevent.PaymentSucceeded, Timestamp: time.Now(), Data: tillevent.PaymentData{AppID: console, UserID: "ann",
		Payment: tillevent.Payment{ID: "pay_1", CustomerID: "ann", Purpose: "top_up", Amount: 2500, Currency: "usd"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := dovenats.NewPublisher(js).Publish(t.Context(), dove.Message{ID: "till-1", Topic: tillevent.Subject("", console, tillevent.PaymentSucceeded), Payload: paid,
		Headers: map[string]string{tillevent.HeaderType: string(tillevent.PaymentSucceeded), tillevent.HeaderApp: console}}); err != nil {
		t.Fatal(err)
	}
	e.cofferEvents()("coffer-1", cofferevent.ApprovalRequested, cofferevent.ApprovalData{AppID: console, InvocationID: "inv-1", GrantorID: "ann", UserID: "bot",
		Action: "github.issues.comment", RequestTime: time.Now(), ExpireTime: time.Now().Add(time.Hour)})
	eventually(t, "each was refused", func() bool {
		log := e.log.String()
		return strings.Contains(log, "ward text dropped") && strings.Contains(log, "till event dropped") && strings.Contains(log, "coffer event dropped")
	})
	// Another app's code still goes out, by the same way.
	if got := e.postText("msg_2", code(appID, "+8613900139000"), e.textKey); got != http.StatusNoContent {
		t.Errorf("another app's text: %d", got)
	}
	if text := e.text.next(t); !strings.Contains(text.Text, "654321") {
		t.Errorf("text: %+v", text)
	}
	e.text.none(t)
	e.mail.none(t)
	e.push.none(t)
	if n := e.count("notifications WHERE app_id = $1", console); n != 0 {
		t.Errorf("%d notifications were taken for the console's app", n)
	}

	// Its words are bell's own: whoever could change them could lead operators
	// to a page of theirs.
	do("POST", path+"/templates", map[string]any{"name": "lark.report.created", "content": map[string]any{"category": "reports", "channels": []string{"CHANNEL_EMAIL"}}}, nil, 400)

	// A report comes through, with nothing in it but what may be read by whoever
	// runs the mail server.
	report := e.larkReports()
	report("l-1", 41)
	mail := e.mail.next(t)
	if mail.To != "ann@ops.example" || mail.Subject != "Reported in Shop: messages (spam)" || !strings.Contains(mail.Text, "https://console.test/#/apps/shop/reports/41") {
		t.Errorf("mail: %+v", mail)
	}
	e.todos("ann", "Messages reported in Shop")
	var data map[string]string
	var raw []byte
	if err := e.db.QueryRowContext(t.Context(), "SELECT data FROM notifications WHERE app_id = $1", console).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &data); err != nil || len(data) != 4 || data["app"] != "Shop" || data["kind"] != "spam" || data["report"] != "41" || data["url"] == "" {
		t.Errorf("data: %s %v", raw, err)
	}
	e.text.none(t)
}

// TestNoticesOfAnOperator follows one who turns off the mail about reports, one
// that ward disables, and what comes while ward refuses bell's key.
func TestNoticesOfAnOperator(t *testing.T) {
	t.Parallel()
	e := startWith(t, reported)
	do := e.as(t)
	path := appsPath + "/" + console
	do("POST", appsPath, map[string]any{"appId": console}, nil, 200)
	do("POST", path+":setWardKey", map[string]any{"key": "rk_" + console}, nil, 200)
	do("PUT", path+"/channels/CHANNEL_EMAIL", map[string]any{"enabled": true, "settings": map[string]string{"addr": "127.0.0.1:2525", "from": "bell@example.com", "security": "none"}}, nil, 200)
	e.setOperator("ann", "lark.admin")
	e.setOperator("cat", "lark.admin")
	report := e.larkReports()

	// Neither has a role in bell. What one turns off is theirs alone.
	type notices struct {
		Email, Push bool
		Channels    []string
	}
	mine := func(user, method string, body any) notices {
		t.Helper()
		var n notices
		if code := e.call(method, "/v1/admin/inbox/notices", e.operator(user), body, &n); code != 200 {
			t.Fatalf("notices of %s: %d", user, code)
		}
		return n
	}
	if n := mine("ann", "GET", nil); !n.Email || !n.Push || !slices.Equal(n.Channels, []string{"CHANNEL_EMAIL"}) {
		t.Errorf("at first: %+v", n)
	}
	if n := mine("ann", "PUT", map[string]any{"push": true}); n.Email || !n.Push {
		t.Errorf("changed: %+v", n)
	}
	if n := mine("cat", "GET", nil); !n.Email {
		t.Errorf("another's: %+v", n)
	}
	report("l-1", 1)
	if mail := e.mail.next(t); mail.To != "cat@ops.example" {
		t.Errorf("mail: %+v", mail)
	}
	e.todos("ann", "Messages reported in Shop")
	// Not even a choice of all channels, from before, hides what waits.
	if _, err := e.db.ExecContext(t.Context(), `UPDATE preferences SET opt_outs = '[{"category":"reports","channel":""}]' WHERE app_id = $1 AND user_id = 'ann'`, console); err != nil {
		t.Fatal(err)
	}
	report("l-2", 2)
	e.todos("ann", "Messages reported in Shop", "Messages reported in Shop")
	if mail := e.mail.next(t); mail.To != "cat@ops.example" {
		t.Errorf("mail: %+v", mail)
	}
	if n := mine("ann", "PUT", map[string]any{"email": true, "push": true}); !n.Email || !n.Push {
		t.Errorf("turned on: %+v", n)
	}

	// ward disables cat and keeps the roles: what waits for them closes.
	e.ward.SetUser(console, "cat", wardtest.User{Email: "cat@ops.example", EmailVerified: true, Roles: []string{"lark.admin"}, Disabled: true})
	for _, it := range e.todos("cat", "No longer yours to settle: a report in Shop", "No longer yours to settle: a report in Shop") {
		if it.Outcome != "withdrawn" {
			t.Errorf("%+v", it)
		}
	}

	// The key is revoked: the console says so, and a report waits for another.
	var app struct {
		App            struct{ WardKeyRefused bool }
		WardKeyProblem string
	}
	do("GET", path, nil, &app, 200)
	if app.App.WardKeyRefused || app.WardKeyProblem != "" {
		t.Errorf("a key in order: %+v", app)
	}
	e.ward.Revoke("rk_"+console, true)
	// The console asks ward about a key once a minute; another replica has not
	// asked yet.
	first := e.addrs
	e.run(e.config)
	do("GET", path, nil, &app, 200)
	if !app.App.WardKeyRefused || !strings.Contains(app.WardKeyProblem, "ward refuses this key") {
		t.Errorf("a revoked key: %+v", app)
	}
	e.addrs = first
	report("l-3", 3)
	eventually(t, "the report waits for a key", func() bool { return strings.Contains(e.log.String(), "ward refuses the key of the console's app") })
	e.todos("ann", "Messages reported in Shop", "Messages reported in Shop")
	e.ward.Revoke("rk_"+console, false)
	e.todos("ann", "Messages reported in Shop", "Messages reported in Shop", "Messages reported in Shop")
}
