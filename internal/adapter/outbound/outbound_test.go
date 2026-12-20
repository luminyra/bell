package outbound_test

import (
	"context"
	"testing"

	"github.com/luminyra/bell/internal/adapter/outbound"
	"github.com/luminyra/dove"
)

type capture struct{ msgs []dove.Message }

func (c *capture) Publish(_ context.Context, msgs ...dove.Message) error {
	c.msgs = append(c.msgs, msgs...)
	return nil
}

// TestStreamPublisher publishes bell's events without the writ-* headers
// of how they were staged, and ensures the stream first.
func TestStreamPublisher(t *testing.T) {
	next, ensured := &capture{}, 0
	p := &outbound.StreamPublisher{Next: next, Ensure: func(context.Context) error { ensured++; return nil }}
	in := dove.Message{Topic: "bell.events.a.inbox.read", Headers: map[string]string{
		"Bell-Event-Type": "inbox.read", "writ-event": "inbox.read", "writ-aggregate": "a/u", "writ-version": "1",
	}}
	for range 2 {
		if err := p.Publish(t.Context(), in); err != nil {
			t.Fatal(err)
		}
	}
	h := next.msgs[0].Headers
	if ensured != 1 || len(next.msgs) != 2 || len(h) != 1 || h["Bell-Event-Type"] != "inbox.read" || len(in.Headers) != 4 {
		t.Errorf("ensured %d, published %+v, staged %v", ensured, next.msgs, in.Headers)
	}
	if p.System() != "nats" {
		t.Error(p.System())
	}
}
