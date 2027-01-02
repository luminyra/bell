//go:build integration

package e2e

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	bellv1 "github.com/luminyra/bell/api/gen/go/bell/v1"
	"github.com/luminyra/bell/internal/adapter/ward/wardtest"
	bellsdk "github.com/luminyra/bell/sdk/go"
	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/hail"
	"github.com/luminyra/resil"
	wardevent "github.com/luminyra/ward/event"
	"github.com/nats-io/nats.go/jetstream"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/status"
)

// publishWard publishes an event as ward does.
func (e *env) publishWard(js jetstream.JetStream, id string, typ wardevent.Type, data any) {
	e.t.Helper()
	body, err := json.Marshal(wardevent.Message[any]{Type: typ, Timestamp: time.Now(), Data: data})
	if err != nil {
		e.t.Fatal(err)
	}
	var app struct{ AppID string }
	if err := json.Unmarshal(body, &struct{ Data any }{&app}); err != nil {
		e.t.Fatal(err)
	}
	if err := dovenats.NewPublisher(js).Publish(e.t.Context(), dove.Message{ID: id, Topic: wardevent.Subject("", app.AppID, typ), Payload: body}); err != nil {
		e.t.Fatal(err)
	}
}

// deleted waits until bell refuses notifications for the user of the app.
func (e *env) deleted(user string) {
	e.t.Helper()
	eventually(e.t, user+" deleted", func() bool {
		_, _, err := e.client.Send(e.t.Context(), bellsdk.Message{UserID: user, Template: "order.shipped", Data: map[string]string{"order": "X"}})
		return reason(err) == "BELL_USER_DELETED"
	})
}

// reason returns the reason of an error of bell's API, or "".
func reason(err error) string {
	for _, d := range status.Convert(err).Details() {
		if info, ok := d.(*errdetails.ErrorInfo); ok {
			return info.GetReason()
		}
	}
	return ""
}

func (e *env) count(query string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.db.QueryRowContext(e.t.Context(), "SELECT count(*) FROM "+query, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// mentions counts the rows of every table of bell that hold one of words,
// by table.
func (e *env) mentions(words ...string) map[string]int {
	e.t.Helper()
	rows, err := e.db.QueryContext(e.t.Context(), "SELECT table_name FROM information_schema.tables WHERE table_schema = current_schema() AND table_type = 'BASE TABLE'")
	if err != nil {
		e.t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			e.t.Fatal(err)
		}
		tables = append(tables, name)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		e.t.Fatal(err)
	}
	if len(tables) < 15 {
		e.t.Fatalf("tables: %v", tables)
	}
	out := map[string]int{}
	for _, table := range tables {
		column := "x::text"
		switch table {
		case "bell_outbox", "bell_events":
			column = "encode(x.envelope, 'escape') || coalesce(x.last_error, '')"
		case "bell_webhooks":
			column = "encode(x.payload, 'escape') || x::text"
		}
		for _, w := range words {
			if n := e.count(table+" x WHERE strpos(lower("+column+"), lower($1)) > 0", w); n > 0 {
				out[table] += n
			}
		}
	}
	return out
}

// gate holds back whoever has done op, such as "AFTER UPDATE", to a row of
// table, before they commit, until it is opened.
func (e *env) gate(op, table string) (open func()) {
	e.t.Helper()
	conn, err := e.db.Conn(e.t.Context())
	if err != nil {
		e.t.Fatal(err)
	}
	for _, q := range []string{
		"CREATE FUNCTION gate() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN PERFORM pg_advisory_xact_lock(hashtext(current_schema())); RETURN NEW; END'",
		"CREATE TRIGGER gate " + op + " ON " + table + " FOR EACH ROW EXECUTE FUNCTION gate()",
		"SELECT pg_advisory_lock(hashtext(current_schema()))",
	} {
		if _, err := conn.ExecContext(e.t.Context(), q); err != nil {
			e.t.Fatal(err)
		}
	}
	return func() {
		e.t.Helper()
		if _, err := conn.ExecContext(e.t.Context(), "SELECT pg_advisory_unlock(hashtext(current_schema()))"); err != nil {
			e.t.Fatal(err)
		}
		if err := conn.Close(); err != nil {
			e.t.Fatal(err)
		}
	}
}

// waiting waits until a statement with words waits for a lock.
func (e *env) waiting(words string) {
	e.t.Helper()
	eventually(e.t, words+" waits", func() bool {
		return e.count("pg_stat_activity WHERE wait_event_type = 'Lock' AND pid <> pg_backend_pid() AND strpos(query, $1) > 0", words) > 0
	})
}

// TestDeletedWhileReading deletes a user while they mark an item read: the
// webhook about that goes, too.
func TestDeletedWhileReading(t *testing.T) {
	t.Parallel()
	secret := hail.NewSecret()
	e := startWith(t, `[ward.webhook]
secrets = ["`+secret.Encode()+`"]
`)
	e.user("usr-gone", wardtest.User{})
	n, _, err := e.client.Send(t.Context(), bellsdk.Message{UserID: "usr-gone", Template: "order.shipped", Data: map[string]string{"order": "A"}})
	if err != nil {
		t.Fatal(err)
	}
	e.settled(n.GetId())
	e.hook.mu.Lock()
	e.hook.fail = true
	e.hook.mu.Unlock()

	open := e.gate("AFTER UPDATE", "inbox_items")
	var wg sync.WaitGroup
	wg.Go(func() {
		if _, err := e.client.MarkAllRead(t.Context(), "usr-gone", time.Time{}); err != nil {
			t.Errorf("marking read: %v", err)
		}
	})
	e.waiting("UPDATE inbox_items SET read_at")
	wg.Go(func() {
		data := wardevent.UserData{AppID: appID, UserID: "usr-gone", User: wardevent.User{UserID: "usr-gone"}}
		if code := e.postHook("/hooks/ward", "evt_1", map[string]any{"type": "user.deleted", "timestamp": time.Now(), "data": data}, secret); code != http.StatusNoContent {
			t.Errorf("deletion: %d", code)
		}
	})
	e.waiting("DELETE FROM inbox_items")
	open()
	wg.Wait()
	if left := e.mentions("usr-gone"); len(left) != 0 {
		t.Errorf("left of the user: %v", left)
	}
}

// TestDeletedUser deletes a user in ward, and checks that bell keeps nothing
// that names them, sends nothing more to them and takes nothing new.
func TestDeletedUser(t *testing.T) {
	t.Parallel()
	secret, blog := hail.NewSecret(), hail.NewSecret()
	e := startWith(t, `[ward.events]
enabled = true

[ward.webhook]
secrets = ["`+secret.Encode()+`"]
app_secrets = { blog = ["`+blog.Encode()+`"] }
`)
	ctx := t.Context()
	js, err := jetstream.New(e.nc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := js.CreateStream(ctx, jetstream.StreamConfig{Name: "WARD_EVENTS", Subjects: []string{"ward.events.>"}}); err != nil {
		t.Fatal(err)
	}
	send := func(m bellsdk.Message) string {
		t.Helper()
		if m.Data == nil {
			m.Data = map[string]string{"order": "of-" + m.UserID + m.Email}
		}
		n, _, err := e.client.Send(ctx, m)
		if err != nil {
			t.Fatal(err)
		}
		return n.GetId()
	}
	email, prefs := []bellv1.Channel{bellv1.Channel_CHANNEL_EMAIL}, &bellv1.Preferences{Locale: "en"}
	gone := wardevent.UserData{AppID: appID, UserID: "usr-gone", User: wardevent.User{UserID: "usr-gone"}}
	for _, u := range []struct{ id, email, phone string }{{"usr-gone", "gone@example.com", "+15550007777"}, {"usr-stays", "stays@example.com", "+15550008888"}} {
		e.user(u.id, wardtest.User{Email: u.email, EmailVerified: true, Phone: u.phone, PhoneVerified: true}, "tok-"+u.id)
		if _, err := e.client.SetPreferences(ctx, u.id, prefs); err != nil {
			t.Fatal(err)
		}
		e.settled(send(bellsdk.Message{UserID: u.id, Template: "order.shipped"}))
		e.settled(send(bellsdk.Message{Email: u.email, Template: "order.shipped", Channels: email}))
		// One that fails keeps the address in the provider's error, and its
		// webhook waits at an endpoint that is down.
		e.mail.fail(u.email, resil.Stop(errors.New("no mailbox "+u.email)))
		e.settled(send(bellsdk.Message{UserID: u.id, Template: "order.shipped", Channels: email}))
		// One that is sent at the second attempt, whose first the outbox
		// still tells of.
		e.mail.fail(u.email, errors.New("later "+u.email))
		e.settled(send(bellsdk.Message{UserID: u.id, Template: "order.shipped", Channels: email}))
		for _, address := range []string{strings.ToUpper(u.email), u.phone} {
			if _, err := e.db.ExecContext(ctx, "INSERT INTO test_sends (app_id, request_id, digest, state, error, created_at) VALUES ($1, $2, 'd', 'failed', $3, now())",
				appID, rand.Text(), "no mailbox "+address); err != nil {
				t.Fatal(err)
			}
		}
	}
	if n := e.count("bell_outbox WHERE last_error <> ''"); n < 2 {
		t.Errorf("%d errors in the outbox", n)
	}
	if n := e.count("bell_outbox WHERE strpos(last_error, 'example.com') > 0"); n != 0 {
		t.Errorf("%d addresses in the outbox", n)
	}
	e.hook.mu.Lock()
	e.hook.fail = true
	e.hook.mu.Unlock()
	for _, u := range []string{"usr-gone", "usr-stays"} {
		e.settled(send(bellsdk.Message{UserID: u, Template: "promo.sale", Data: map[string]string{"item": u}}))
	}
	words := []string{"usr-gone", "gone@example.com", "+15550007777"}
	before := e.mentions(words...)
	for _, table := range []string{"notifications", "deliveries", "inbox_items", "preferences", "bell_webhooks", "bell_events", "test_sends"} {
		if before[table] == 0 {
			t.Errorf("nothing of the user in %s to begin with: %v", table, before)
		}
	}
	stays := e.mentions("usr-stays", "stays@example.com")

	// Of others: another app's user of the same ID, one of an app that bell
	// does not serve, one that was only updated, and a secret of another app.
	for id, x := range map[string]struct {
		app, typ string
		secret   hail.Secret
		code     int
	}{
		"evt_blog": {"blog", "user.deleted", blog, http.StatusNoContent}, "evt_games": {"games", "user.deleted", secret, http.StatusNoContent},
		"evt_updated": {appID, "user.updated", secret, http.StatusNoContent}, "evt_forged": {appID, "user.deleted", blog, http.StatusUnauthorized},
	} {
		data := gone
		data.AppID = x.app
		if code := e.postHook("/hooks/ward", id, map[string]any{"type": x.typ, "timestamp": time.Now(), "data": data}, x.secret); code != x.code {
			t.Errorf("%s: %d", id, code)
		}
	}
	if after := e.mentions(words...); after["notifications"] != before["notifications"] || after["inbox_items"] != before["inbox_items"] {
		t.Fatalf("deleted by the event of another: %v, was %v", after, before)
	}

	// By NATS, and once more by webhook.
	e.publishWard(js, "evt_1", wardevent.UserDeleted, gone)
	e.deleted("usr-gone")
	if left := e.mentions("usr-gone"); len(left) != 0 {
		t.Errorf("left of the user: %v", left)
	}
	// Of their address, what was sent to it alone and names nobody: bell
	// cannot tell whose it is, and keeps it for its time.
	if left := e.mentions("gone@example.com", "+15550007777"); !maps.Equal(left, map[string]int{"notifications": 1, "deliveries": 1, "test_sends": 2}) {
		t.Errorf("left of the address: %v", left)
	}
	if after := e.mentions("usr-stays", "stays@example.com"); after["notifications"] != stays["notifications"] || after["inbox_items"] != stays["inbox_items"] ||
		after["preferences"] != stays["preferences"] || after["deliveries"] != stays["deliveries"] || after["bell_webhooks"] != stays["bell_webhooks"] ||
		after["test_sends"] != stays["test_sends"] || stays["test_sends"] != 1 {
		t.Errorf("left of another user: %v, was %v", after, stays)
	}
	if code := e.postHook("/hooks/ward", "evt_1", map[string]any{"type": "user.deleted", "timestamp": time.Now(), "data": gone}, secret); code != http.StatusNoContent {
		t.Errorf("again: %d", code)
	}

	// Nothing comes back, by a backend or by a token that outlived them.
	if _, err := e.client.SetPreferences(ctx, "usr-gone", prefs); reason(err) != "BELL_USER_DELETED" {
		t.Errorf("preferences of a deleted user: %v", err)
	}
	if left := e.mentions("usr-gone"); len(left) != 0 {
		t.Errorf("came back: %v", left)
	}
	if log := e.log.String(); !strings.Contains(log, "deleted what was kept of a deleted user") {
		t.Error("the log does not say so")
	}

	// A machine that ward deleted, before anything was sent to it.
	e.publishWard(js, "evt_2", wardevent.MachineDeleted, wardevent.MachineData{AppID: appID, UserID: "machine_1"})
	e.deleted("machine_1")
}

// TestDeletedApp has ward delete an app: nothing of it is left but the log of
// who changed it, and what is kept for a time, and another app stays as it is.
func TestDeletedApp(t *testing.T) {
	t.Parallel()
	secret := hail.NewSecret()
	e := startWith(t, `[ward.webhook]
secrets = ["`+secret.Encode()+`"]
`)
	ctx := t.Context()
	of := func(app string) map[string]int {
		t.Helper()
		out := map[string]int{}
		for _, table := range []string{
			"apps", "app_keys", "channels", "channel_versions", "notifications", "closed_threads", "inbox_items", "preferences", "templates", "template_versions", "test_sends",
		} {
			if n := e.count(table+" WHERE app_id = $1", app); n > 0 {
				out[table] = n
			}
		}
		return out
	}
	if n := e.count("information_schema.columns WHERE table_schema = current_schema() AND column_name = 'app_id'"); n != 11 {
		t.Errorf("%d tables are of an app; this test knows 11", n)
	}
	e.user("ada", wardtest.User{Email: "ada@example.com", EmailVerified: true})
	if _, err := e.client.SetPreferences(ctx, "ada", &bellv1.Preferences{Locale: "en"}); err != nil {
		t.Fatal(err)
	}
	for _, order := range []string{"A", "B", "C"} {
		n, _, err := e.client.Send(ctx, bellsdk.Message{UserID: "ada", Template: "order.shipped", Data: map[string]string{"order": order}})
		if err != nil {
			t.Fatal(err)
		}
		e.settled(n.GetId())
	}
	before, other := of(appID), of("blog")
	if before["notifications"] != 3 || before["inbox_items"] == 0 || before["preferences"] != 1 || before["channels"] == 0 {
		t.Fatalf("before: %v", before)
	}
	tell := func() int {
		return e.postHook("/hooks/ward", "evt_app", map[string]any{"type": "app.deleted", "timestamp": time.Now(), "data": wardevent.AppData{AppID: appID}}, secret)
	}
	if code := tell(); code != http.StatusInternalServerError || !maps.Equal(of(appID), before) {
		t.Fatalf("an app that ward still has: %d, %v", code, of(appID))
	}
	e.ward.DeleteApp(appID)
	for range 2 { // told again, there is nothing to do.
		if code := tell(); code != http.StatusNoContent {
			t.Fatalf("deleted: %d", code)
		}
	}
	if left := of(appID); len(left) != 0 || e.count("deliveries") != 0 || e.count("bell_webhooks WHERE tenant = $1", appID) != 0 {
		t.Errorf("left of the app: %v, and %d deliveries", left, e.count("deliveries"))
	}
	if after := of("blog"); !maps.Equal(after, other) {
		t.Errorf("another app has %v, had %v", after, other)
	}
	if _, _, err := e.client.Send(ctx, bellsdk.Message{UserID: "ada", Template: "order.shipped", Data: map[string]string{"order": "D"}}); err == nil {
		t.Error("the key of a deleted app works")
	}
	if n := e.count("bell_audit WHERE stream = $1 AND action = 'app.delete' AND actor_id = 'ward'", appID); n != 1 {
		t.Errorf("%d records of it", n)
	}
}
