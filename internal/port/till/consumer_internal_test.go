package till

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/resil"
	"github.com/luminyra/till/event"
	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// A notice that bell cannot accept, as while its database is down, is
// tried again for hours before the event is dropped.
func TestConsumerRetriesForHours(t *testing.T) {
	cfg := consumerConfig(Config{}, nil)
	var total time.Duration
	for attempt := 1; attempt < cfg.MaxAttempts; attempt++ {
		total += cfg.Backoff.Backoff(attempt)
	}
	if cfg.Concurrency != 4 || total < 4*time.Hour {
		t.Errorf("concurrency %d, retries for %v", cfg.Concurrency, total)
	}
}

// An event with the body of a till before the shared one, without
// data.appId, is not taken for one of an app bell does not serve: it fails,
// for the log at its default level, and is tried again.
func TestEventWithoutAppFails(t *testing.T) {
	n := &Notices{Sender: make(sends, 1), Serves: func(app string) bool { return app == "shop" }}
	body := []byte(`{"id":"e1","type":"payment.succeeded","app_id":"shop","payment":{"id":"pay","customer_id":"u1"}}`)
	err := n.Handlers().Dove()(t.Context(), dove.Message{ID: "e1", Topic: "till.events.shop.payment.succeeded", Payload: body})
	if err == nil || resil.IsStop(err) {
		t.Errorf("error = %v, want one to try again", err)
	}
}

type sends chan string

func (s sends) Send(_ context.Context, _ string, d notifications.Draft) (notify.Notification, bool, error) {
	s <- d.Recipient.UserID
	return notify.Notification{}, false, nil
}

// The consumer outlives the deletion of till's stream: an error would end
// bell.
func TestConsumerSubscribesAgain(t *testing.T) {
	srv, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: t.TempDir(), NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	go srv.Start()
	if !srv.ReadyForConnections(10 * time.Second) {
		t.Fatal("NATS did not start")
	}
	t.Cleanup(srv.Shutdown)
	nc, err := nats.Connect(srv.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	js, _ := jetstream.New(nc)
	got := make(sends, 1)
	c, err := NewConsumer(js, Config{Stream: "TILL_EVENTS", SubjectPrefix: "till.events", Group: "bell"},
		&Notices{Sender: got, Serves: func(app string) bool { return app == "shop" }}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	for _, customer := range []string{"u1", "u2"} {
		if _, err := js.CreateStream(t.Context(), jetstream.StreamConfig{Name: "TILL_EVENTS", Subjects: []string{"till.events.>"}}); err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(event.Message[any]{Type: event.PaymentSucceeded, Timestamp: time.Now(),
			Data: event.PaymentData{AppID: "shop", UserID: customer, Payment: event.Payment{ID: "pay", CustomerID: customer, Amount: 1999, Currency: "usd"}}})
		if err := dovenats.NewPublisher(js).Publish(t.Context(), dove.Message{ID: customer, Topic: "till.events.shop." + string(event.PaymentSucceeded), Payload: body}); err != nil {
			t.Fatal(err)
		}
		select {
		case user := <-got:
			if user != customer {
				t.Fatalf("notified %q, want %q", user, customer)
			}
		case err := <-done:
			t.Fatalf("the consumer ended: %v", err)
		case <-time.After(20 * time.Second):
			t.Fatalf("%s not notified", customer)
		}
		if err := js.DeleteStream(t.Context(), "TILL_EVENTS"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := c.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
