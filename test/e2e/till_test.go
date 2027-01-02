//go:build integration

package e2e

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/bell/internal/adapter/ward/wardtest"
	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/till/event"
	"github.com/nats-io/nats.go/jetstream"
)

// TestTill publishes till's events as till does, on its stream, and waits
// for bell's notices to the customer.
func TestTill(t *testing.T) {
	t.Parallel()
	e := start(t)
	ctx := t.Context()
	e.user("dave", wardtest.User{Email: "dave@example.com", EmailVerified: true}, "tok-dave")
	js, err := jetstream.New(e.nc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := js.CreateStream(ctx, jetstream.StreamConfig{Name: "TILL_EVENTS", Subjects: []string{"till.events.>"}}); err != nil {
		t.Fatal(err)
	}
	pub := dovenats.NewPublisher(js)
	publish := func(id string, typ event.Type, app string, data any) {
		t.Helper()
		body, err := json.Marshal(event.Message[any]{Type: typ, Timestamp: time.Now(), Data: data})
		if err != nil {
			t.Fatal(err)
		}
		if err := pub.Publish(ctx, dove.Message{ID: id, Topic: event.Subject("", app, typ), Payload: body,
			Headers: map[string]string{event.HeaderType: string(typ), event.HeaderApp: app}}); err != nil {
			t.Fatal(err)
		}
	}

	// A receipt, by mail, push and the inbox.
	pay := event.Payment{ID: "pay_1", CustomerID: "dave", Purpose: "top_up", Amount: 2500, Currency: "usd", Description: "Credit"}
	publish("evt_1", event.PaymentSucceeded, appID, event.PaymentData{AppID: appID, UserID: "dave", Payment: pay})
	mail := e.mail.next(t)
	if mail.To != "dave@example.com" || mail.Subject != "Payment received: 25.00 USD" || !strings.Contains(mail.Text, "for Credit") {
		t.Errorf("receipt: %+v", mail)
	}
	if p := e.push.next(t); p.Token != "tok-dave" || p.Notification.Title != "Payment received" {
		t.Errorf("push: %+v", p)
	}

	// Of an app bell does not serve, it sends nothing.
	publish("evt_1b", event.PaymentSucceeded, "games", event.PaymentData{AppID: "games", UserID: "dave", Payment: pay})
	e.mail.none(t)

	// A trial about to end.
	sub := event.Subscription{ID: "sub_1", CustomerID: "dave", PlanID: "pro", Status: "trialing", TrialEnd: time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)}
	publish("evt_2", event.SubscriptionTrialEnding, appID, event.SubscriptionData{AppID: appID, UserID: "dave", Subscription: sub})
	if mail := e.mail.next(t); mail.Subject != "Your pro trial ends on 2026-12-20" {
		t.Errorf("trial: %+v", mail)
	}
	e.push.next(t)

	// An invoice that could not be collected.
	inv := event.Invoice{ID: "inv_1", AmountDue: 1500, Currency: "jpy", HostedInvoiceURL: "https://pay.example/inv_1"}
	publish("evt_3", event.InvoicePaymentFailed, appID, event.InvoiceData{AppID: appID, UserID: "dave", Invoice: inv, Subscription: sub})
	if mail := e.mail.next(t); mail.Subject != "Payment failed for your pro subscription" || !strings.Contains(mail.Text, "1500 JPY") || !strings.Contains(mail.Text, "https://pay.example/inv_1") {
		t.Errorf("dunning: %+v", mail)
	}
}
