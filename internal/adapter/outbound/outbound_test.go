package outbound_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/luminyra/bell/internal/adapter/outbound"
	"github.com/luminyra/dove"
	"github.com/nats-io/nats.go/jetstream"
)

type capture struct {
	msgs []dove.Message
	err  error
}

func (c *capture) Publish(_ context.Context, msgs ...dove.Message) error {
	c.msgs = append(c.msgs, msgs...)
	return c.err
}

// TestStreamPublisher ensures the stream once, before the first event.
func TestStreamPublisher(t *testing.T) {
	next, ensured := &capture{}, 0
	p := &outbound.StreamPublisher{Next: next, Ensure: func(context.Context) error { ensured++; return nil }}
	in := dove.Message{Topic: "bell.events.a.inbox.read", Headers: map[string]string{"Bell-Event-Type": "inbox.read"}}
	for range 2 {
		if err := p.Publish(t.Context(), in); err != nil {
			t.Fatal(err)
		}
	}
	h := next.msgs[0].Headers
	if ensured != 1 || len(next.msgs) != 2 || len(h) != 1 || h["Bell-Event-Type"] != "inbox.read" {
		t.Errorf("ensured %d, published %+v, staged %v", ensured, next.msgs, in.Headers)
	}
	if p.System() != "nats" {
		t.Error(p.System())
	}
	// A publication that finds no stream, as when it was deleted, makes the
	// next one ensure it again.
	next.err = fmt.Errorf("publish: %w", jetstream.ErrNoStreamResponse)
	if err := p.Publish(t.Context(), in); err == nil {
		t.Fatal("published without a stream")
	}
	next.err = nil
	if err := p.Publish(t.Context(), in); err != nil || ensured != 2 {
		t.Errorf("ensured %d: %v", ensured, err)
	}
}
