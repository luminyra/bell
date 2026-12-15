package notifications

import (
	"context"
	"fmt"

	"github.com/luminyra/dove"
)

// Relay is the publisher of the outbox relay: it plans the notifications and
// makes the deliveries staged in the outbox.
type Relay struct{ Service *Service }

// Publish handles each message in turn and stops at the first failure.
func (r *Relay) Publish(ctx context.Context, msgs ...dove.Message) error {
	for _, msg := range msgs {
		var err error
		switch msg.Topic {
		case TopicPlan:
			err = r.Service.Plan(ctx, string(msg.Payload))
		case TopicDeliver:
			err = r.Service.Deliver(ctx, string(msg.Payload))
		default:
			err = dove.Permanent(fmt.Errorf("notifications: unknown topic %q", msg.Topic))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// DeadLetters is the dead-letter publisher of the outbox relay: it ends what
// the relay gave up on.
type DeadLetters struct{ Service *Service }

// Publish ends the notification or delivery of each message.
func (d *DeadLetters) Publish(ctx context.Context, msgs ...dove.Message) error {
	for _, msg := range msgs {
		if err := d.Service.GiveUp(ctx, msg.Headers["dove-original-topic"], string(msg.Payload), msg.Headers["dove-error"]); err != nil {
			return err
		}
	}
	return nil
}
