package notifications

import (
	"context"

	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/dove"
	"github.com/luminyra/writ"
)

// The topics of the work outbox: a notification to plan, and a delivery to
// make. Each payload is the ID, and so is each key.
const (
	TopicPlan    = "bell.plan"
	TopicDeliver = "bell.deliver"
)

// Messages maps the domain events of bell's own work to the messages of the
// work outbox, for writsql.Commit: an accepted notification to plan, a planned
// delivery to make, at its deliver time, and either again when it was put
// off. Other events are none of
// the work outbox's.
func Messages(_ context.Context, e writ.Event) ([]dove.Message, error) {
	switch e := e.(type) {
	case *notify.Accepted:
		return []dove.Message{{Topic: TopicPlan, Key: e.Aggregate, Payload: []byte(e.Aggregate)}}, nil
	case *notify.DeliveryPlanned:
		return []dove.Message{{Topic: TopicDeliver, Key: e.Aggregate, Payload: []byte(e.Aggregate), DeliverAt: e.DeliverAt}}, nil
	case *Postponed:
		return []dove.Message{{Topic: e.Topic, Key: e.Aggregate, Payload: []byte(e.Aggregate), DeliverAt: e.Until}}, nil
	}
	return nil, nil
}
