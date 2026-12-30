//go:build integration

package e2e

import (
	"context"
	"net/textproto"
	"slices"
	"strings"
	"testing"
	"time"

	adminv1 "github.com/luminyra/bell/api/gen/go/bell/admin/v1"
	bellv1 "github.com/luminyra/bell/api/gen/go/bell/v1"
	"github.com/luminyra/bell/internal/bell"
	bellsdk "github.com/luminyra/bell/sdk/go"
	"github.com/luminyra/hail"
	natsgo "github.com/nats-io/nats.go"
	"google.golang.org/grpc/metadata"
)

// wardMail is a request of ward's for a mail of kind.
func wardMail(kind, to, text string, expire time.Time) map[string]any {
	return map[string]any{"type": "mail." + kind, "timestamp": time.Now(), "data": map[string]any{
		"appId": "some-ward-app", "template": "reset_password", "to": to, "subject": "Reset your password " + text, "text": "Hello,\n\n" + text + "\n", "expireTime": expire,
	}}
}

// inDatabase returns the tables of bell's database with a row that holds
// text in any column.
func (e *env) inDatabase(text string) []string {
	e.t.Helper()
	db := e.db
	rows, err := db.QueryContext(e.t.Context(), "SELECT format('%I.%I', schemaname, tablename) FROM pg_tables WHERE schemaname NOT IN ('pg_catalog', 'information_schema')")
	if err != nil {
		e.t.Fatal(err)
	}
	var tables, found []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			e.t.Fatal(err)
		}
		tables = append(tables, name)
	}
	if err := rows.Err(); err != nil || len(tables) < 5 {
		e.t.Fatal(tables, err)
	}
	for _, name := range tables {
		var n int
		if err := db.QueryRowContext(e.t.Context(), "SELECT count(*) FROM "+name+" x WHERE strpos(x::text, $1) > 0", text).Scan(&n); err != nil {
			e.t.Fatal(err)
		}
		if n > 0 {
			found = append(found, name)
		}
	}
	return found
}

// TestWardMail sends the mail that ward words, and checks that a link or a
// code is nowhere to be read: not in the database, the log, the events or the
// console, before it is sent, after, or when it fails or expires.
func TestWardMail(t *testing.T) {
	secret := hail.NewSecret()
	e := startWith(t, `[console]
app = "`+console+`"

[ward.mail]
app = "shop"
secrets = ["`+secret.Encode()+`"]
`)
	events, err := e.nc.SubscribeSync("bell.events.>")
	if err != nil {
		t.Fatal(err)
	}
	client := adminv1.NewAdminServiceClient(e.dial())
	admin := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+e.operator("op", "bell.admin"))
	post := func(id string, body any) {
		t.Helper()
		if code := e.postHook("/hooks/ward/mail", id, body, secret); code != 204 {
			t.Fatalf("%s: %d", id, code)
		}
	}
	// find returns the notification of a request, once the relay ended it,
	// after checking that no answer of an API holds secret.
	find := func(to, secret string, ended bool) *adminv1.Notification {
		t.Helper()
		var out *adminv1.Notification
		eventually(t, "the mail to "+to, func() bool {
			page, err := client.SearchNotifications(admin, &adminv1.SearchNotificationsRequest{Recipient: to})
			if err != nil || len(page.GetNotifications()) != 1 {
				return false
			}
			id := page.GetNotifications()[0].GetNotification().GetId()
			if out, err = client.GetNotification(admin, &adminv1.GetNotificationRequest{Id: id}); err != nil {
				t.Fatal(err)
			}
			own, err := e.client.Notification(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			for _, answer := range []string{page.String(), out.String(), own.String()} {
				if strings.Contains(answer, secret) || strings.Contains(answer, bell.Scheme+":") {
					t.Fatalf("an API shows %s", answer)
				}
			}
			ds := out.GetNotification().GetDeliveries()
			return !ended && len(ds) > 0 && ds[0].GetAttempts() > 0 || len(ds) > 0 && ds[0].GetState() != bellv1.DeliveryState_DELIVERY_STATE_PENDING
		})
		return out
	}
	stored := func(id string) string {
		t.Helper()
		var data string
		if err := e.db.QueryRowContext(t.Context(), "SELECT data::text FROM notifications WHERE id = $1", id).Scan(&data); err != nil {
			t.Fatal(err)
		}
		return data
	}
	soon := time.Now().Add(time.Hour)

	// A link is sent once, whatever ward asks again, with the server's ID.
	link := "https://ward.test/reset?token=linksecret1"
	for range 3 {
		post("w-1", wardMail("link", "sent@example.com", link, soon))
	}
	mail := e.mail.next(t)
	if mail.To != "sent@example.com" || mail.Subject != "Reset your password "+link || mail.Text != "Hello,\n\n"+link+"\n" {
		t.Errorf("mail: %+v", mail)
	}
	sent := find("sent@example.com", "linksecret1", true)
	d := sent.GetNotification().GetDeliveries()[0]
	if d.GetState() != bellv1.DeliveryState_DELIVERY_STATE_SENT || d.GetProviderId() != "<"+d.GetId()+"@mail.test>" || stored(sent.GetNotification().GetId()) != "{}" {
		t.Errorf("sent: %+v, stored %s", sent, stored(sent.GetNotification().GetId()))
	}
	post("w-1", wardMail("link", "sent@example.com", link, soon))
	e.mail.none(t)

	// While the server puts a code off it is stored sealed. Its answer, which
	// quotes the mail, is not kept.
	busy := &textproto.Error{Code: 451, Msg: "4.7.1 try later: codesecret2"}
	e.mail.fail("failed@example.com", busy, busy, busy, busy, busy)
	post("w-2", wardMail("code", "failed@example.com", "codesecret2", soon))
	failed := find("failed@example.com", "codesecret2", true)
	if d := failed.GetNotification().GetDeliveries()[0]; d.GetState() != bellv1.DeliveryState_DELIVERY_STATE_FAILED || !strings.Contains(d.GetError(), "451") || d.GetAttempts() != 3 {
		t.Errorf("failed: %+v", d)
	}
	if got := stored(failed.GetNotification().GetId()); got != "{}" || len(failed.GetResendable()) > 0 {
		t.Errorf("a failed code: stored %s, resendable %v", got, failed.GetResendable())
	}
	if _, err := client.ResendDelivery(admin, &adminv1.ResendDeliveryRequest{Id: failed.GetNotification().GetDeliveries()[0].GetId()}); err == nil || !strings.Contains(err.Error(), "have ward send a new one") {
		t.Errorf("a code sent again: %v", err)
	}
	e.mail.none(t)

	// One that expires while it waits is not sent.
	forever := slices.Repeat([]error{busy}, 2)
	e.mail.fail("expired@example.com", forever...)
	post("w-3", wardMail("code", "expired@example.com", "codesecret3", time.Now().Add(60*time.Millisecond)))
	expired := find("expired@example.com", "codesecret3", true)
	if d := expired.GetNotification().GetDeliveries()[0]; d.GetState() != bellv1.DeliveryState_DELIVERY_STATE_EXPIRED {
		t.Errorf("expired: %+v", d)
	}
	if got := stored(expired.GetNotification().GetId()); got != "{}" {
		t.Errorf("an expired code is stored as %s", got)
	}
	post("w-4", wardMail("link", "late@example.com", "linksecret4", time.Now().Add(-time.Second)))
	e.mail.none(t)

	// A notice holds no secret: it stays, for an operator to send again.
	e.mail.fail("notice@example.com", refused)
	post("w-5", wardMail("notice", "notice@example.com", "Your password was changed.", time.Time{}))
	if notice := find("notice@example.com", bell.Scheme+":", true); len(notice.GetResendable()) != 1 {
		t.Errorf("a failed notice: %+v", notice)
	}

	// No one but ward sends them.
	for _, name := range []string{"ward.mail.link", "ward.mail.code", "ward.mail.notice"} {
		if _, _, err := e.client.Send(t.Context(), bellsdk.Message{Email: "x@example.com", Template: name, Data: map[string]string{"subject": "s", "text": "t"}}); err == nil ||
			!strings.Contains(err.Error(), "Only ward sends that template.") {
			t.Errorf("a backend sends %s: %v", name, err)
		}
	}
	if code := e.postHook("/hooks/ward/mail", "w-6", wardMail("link", "x@example.com", "x", soon), hail.NewSecret()); code != 401 {
		t.Errorf("a stranger: %d", code)
	}

	for _, s := range []string{"linksecret1", "codesecret2", "codesecret3", "linksecret4"} {
		if in := e.inDatabase(s); len(in) > 0 {
			t.Errorf("%s is in %v", s, in)
		}
		if strings.Contains(e.log.String(), s) {
			t.Errorf("%s is in the log", s)
		}
	}
	if in := e.inDatabase("Your password was changed."); len(in) != 1 {
		t.Errorf("the search of the database finds a notice in %v", in)
	}
	for got := 0; ; got++ {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		m, err := events.NextMsgWithContext(ctx)
		cancel()
		if err != nil {
			if got < 4 {
				t.Errorf("%d events", got)
			}
			break
		}
		for _, s := range []string{"secret", "sealed", "Reset"} {
			if strings.Contains(string(m.Data), s) || strings.Contains(natsHeader(m), s) {
				t.Errorf("an event holds %s: %s", s, m.Data)
			}
		}
	}
}

func natsHeader(m *natsgo.Msg) string {
	var b strings.Builder
	for k, v := range m.Header {
		b.WriteString(k + strings.Join(v, " "))
	}
	return b.String()
}
