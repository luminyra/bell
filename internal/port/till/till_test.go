package till_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/bell/internal/port/till"
	"github.com/luminyra/till/event"
)

type sent struct {
	app   string
	draft notifications.Draft
}

type sender struct {
	got []sent
	err error
}

func (s *sender) Send(_ context.Context, app string, d notifications.Draft) (notify.Notification, bool, error) {
	if s.err != nil {
		return notify.Notification{}, false, s.err
	}
	s.got = append(s.got, sent{app, d})
	return notify.Notification{}, false, nil
}

// message is an event as till sends it: its ID, and its body with app in the
// data.
type message struct {
	id   string
	body []byte
}

func body(t *testing.T, id string, typ event.Type, app string, data any) message {
	t.Helper()
	b, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(b, &fields); err != nil {
		t.Fatal(err)
	}
	fields["appId"] = app
	b, err = json.Marshal(event.Message[any]{Type: typ, Timestamp: time.Now(), Data: fields})
	if err != nil {
		t.Fatal(err)
	}
	return message{id, b}
}

func TestAmount(t *testing.T) {
	for _, c := range []struct {
		minor    int64
		currency string
		want     string
	}{
		{1999, "USD", "19.99"}, {5, "usd", "0.05"}, {0, "EUR", "0.00"}, {500, "JPY", "500"}, {1000, "krw", "1000"},
		{1500, "KWD", "1.500"}, {7, "BHD", "0.007"}, {-250, "USD", "-2.50"}, {100000, "CNY", "1000.00"},
		// 5 of each, where Stripe departs from ISO 4217.
		{500, "UGX", "5.00"}, {500, "ugx", "5.00"}, {500, "ISK", "5.00"}, {5, "MGA", "5"},
	} {
		if got := till.Amount(c.minor, c.currency); got != c.want {
			t.Errorf("Amount(%d, %s) = %s; want %s", c.minor, c.currency, got, c.want)
		}
	}
	if till.Date(time.Time{}) != "" || till.Date(time.Date(2026, 12, 31, 23, 0, 0, 0, time.FixedZone("x", -3600))) != "2027-01-01" {
		t.Error("Date")
	}
}

func TestKnown(t *testing.T) {
	for _, p := range []string{"payment.succeeded", "subscription.*", "*", "invoice.paid"} {
		if !till.Known(p) {
			t.Errorf("Known(%s) = false", p)
		}
	}
	for _, p := range []string{"payment.failed", "nope", "subscription.created"} {
		if till.Known(p) {
			t.Errorf("Known(%s) = true", p)
		}
	}
}

func TestNotices(t *testing.T) {
	ctx := t.Context()
	s := &sender{}
	h := (&till.Notices{Sender: s, Serves: func(app string) bool { return app == "shop" }}).Handlers()
	pay := event.Payment{ID: "pay_1", CustomerID: "u1", Purpose: "order", Amount: 1999, Currency: "usd", Reference: "order-7"}
	sub := event.Subscription{ID: "sub_1", CustomerID: "u2", PlanID: "pro", Status: "canceled", TrialEnd: time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)}
	inv := event.Invoice{ID: "inv_1", AmountDue: 1500, AmountPaid: 0, Currency: "eur", HostedInvoiceURL: "https://pay/inv_1", NextAttemptTime: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)}
	for _, b := range []message{
		body(t, "e1", event.PaymentSucceeded, "shop", event.PaymentData{Payment: pay}),
		body(t, "e2", event.InvoicePaid, "shop", event.InvoiceData{Invoice: inv, Subscription: sub, Payment: &event.Payment{ID: "pay_2", CustomerID: "u2", Amount: 1500, Currency: "eur"}}),
		body(t, "e3", event.RefundSucceeded, "shop", event.RefundData{Refund: event.Refund{ID: "re_1", Amount: 500, Currency: "usd"}, Payment: pay}),
		body(t, "e4", event.InvoicePaymentFailed, "shop", event.InvoiceData{Invoice: inv, Subscription: sub}),
		body(t, "e5", event.SubscriptionTrialEnding, "shop", event.SubscriptionData{Subscription: sub}),
		body(t, "e6", event.SubscriptionCanceled, "shop", event.SubscriptionData{Subscription: sub}),
		// Dropped: a free invoice, a failed refund, an expired start, another
		// app, an event without customer, types bell does not word.
		body(t, "x1", event.InvoicePaid, "shop", event.InvoiceData{Invoice: inv, Subscription: sub}),
		body(t, "x2", event.RefundFailed, "shop", event.RefundData{Refund: event.Refund{ID: "re_2"}, Payment: pay}),
		body(t, "x3", event.SubscriptionCanceled, "shop", event.SubscriptionData{Subscription: event.Subscription{ID: "s", CustomerID: "u", Status: "incomplete_expired"}}),
		body(t, "x4", event.PaymentSucceeded, "blog", event.PaymentData{Payment: pay}),
		body(t, "x5", event.PaymentSucceeded, "shop", event.PaymentData{Payment: event.Payment{ID: "p"}}),
		body(t, "x6", event.PaymentFailed, "shop", event.PaymentData{Payment: pay}),
		body(t, "x7", event.SubscriptionCreated, "shop", event.SubscriptionData{Subscription: sub}),
	} {
		if err := h.Handle(ctx, b.id, b.body); err != nil {
			t.Fatal(err)
		}
	}
	want := []struct {
		template, user string
		data           map[string]string
	}{
		{templates.TillReceipt.Name, "u1", map[string]string{"amount": "19.99", "currency": "USD", "description": "order-7", "payment": "pay_1", "purpose": "order", "reference": "order-7"}},
		{templates.TillReceipt.Name, "u2", map[string]string{"amount": "15.00", "currency": "EUR", "description": "pro", "payment": "pay_2", "purpose": "", "reference": ""}},
		{templates.TillRefund.Name, "u1", map[string]string{"amount": "5.00", "currency": "USD", "description": "order-7", "payment": "pay_1", "refund": "re_1"}},
		{templates.TillPaymentFailed.Name, "u2", map[string]string{"amount": "15.00", "currency": "EUR", "plan": "pro", "url": "https://pay/inv_1", "next_attempt": "2026-12-18", "invoice": "inv_1", "subscription": "sub_1"}},
		{templates.TillTrialEnding.Name, "u2", map[string]string{"plan": "pro", "trial_end": "2026-12-20", "subscription": "sub_1"}},
		{templates.TillCanceled.Name, "u2", map[string]string{"plan": "pro", "subscription": "sub_1"}},
	}
	if len(s.got) != len(want) {
		t.Fatalf("sent %d notices: %+v", len(s.got), s.got)
	}
	for i, w := range want {
		g := s.got[i]
		if g.app != "shop" || g.draft.Template != w.template || g.draft.Recipient.UserID != w.user || !maps.Equal(g.draft.Data, w.data) {
			t.Errorf("notice %d: %+v; want %+v", i, g, w)
		}
		if g.draft.IdempotencyKey != "till:e"+string(rune('1'+i)) {
			t.Errorf("notice %d key %s", i, g.draft.IdempotencyKey)
		}
	}

	// Only the types asked for.
	s.got = nil
	h = (&till.Notices{Sender: s, Serves: func(app string) bool { return app == "shop" }, Events: []string{"subscription.*"}}).Handlers()
	for _, b := range []message{
		body(t, "e1", event.PaymentSucceeded, "shop", event.PaymentData{Payment: pay}),
		body(t, "e6", event.SubscriptionCanceled, "shop", event.SubscriptionData{Subscription: sub}),
	} {
		if err := h.Handle(ctx, b.id, b.body); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.got) != 1 || s.got[0].draft.Template != templates.TillCanceled.Name {
		t.Fatalf("filtered: %+v", s.got)
	}

	// Invalid drafts are dropped; other failures are delivered again.
	s.err = notify.Invalid("recipient", "bad")
	e7 := body(t, "e7", event.SubscriptionCanceled, "shop", event.SubscriptionData{Subscription: sub})
	if err := h.Handle(ctx, e7.id, e7.body); err != nil {
		t.Fatalf("invalid: %v", err)
	}
	s.err = errors.New("database down")
	e8 := body(t, "e8", event.SubscriptionCanceled, "shop", event.SubscriptionData{Subscription: sub})
	if err := h.Handle(ctx, e8.id, e8.body); err == nil {
		t.Fatal("a failure: want an error")
	}
}

func TestTemplatesWordEveryNotice(t *testing.T) {
	set, err := templates.Load(templates.Options{})
	if err != nil {
		t.Fatal(err)
	}
	data := map[string]string{"amount": "1", "currency": "USD", "description": "d", "payment": "p", "plan": "pro", "url": "u", "trial_end": "2026-12-20"}
	for _, tmpl := range []templates.Template{templates.TillReceipt, templates.TillRefund, templates.TillPaymentFailed, templates.TillTrialEnding, templates.TillCanceled} {
		got, ok := set.Template(tmpl.Name)
		if !ok || got.Category != "billing" || set.Category("billing").Required {
			t.Fatalf("%s: %+v", tmpl.Name, got)
		}
		for _, locale := range []string{"en", "zh-CN"} {
			for _, c := range got.Channels {
				content, err := set.Render(locale, got, c, data)
				if err != nil || content.Subject+content.Title == "" {
					t.Errorf("%s %s %s: %+v %v", tmpl.Name, locale, c, content, err)
				}
			}
		}
	}
}
