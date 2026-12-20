package notifications

import (
	"context"

	"github.com/luminyra/bell/internal/domain/notify"
)

// FinishDelivery ends Delivery, a delivery of Notification loaded before,
// in State, for Reason, with the error Cause, and records it finished.
// When it did not reach its recipient, the fallback of its channel is
// planned, unless the notification already used that channel. A delivery
// that changed since it was loaded is a writ.ErrConflict.
type FinishDelivery struct {
	Notification notify.Notification
	Delivery     notify.Delivery
	State        notify.DeliveryState
	Reason       string
	Cause        string

	// who is the recipient that the fallback needs, looked up before the
	// transaction.
	who *recipient
}

// Validate checks that there is a delivery and a final state.
func (c FinishDelivery) Validate() error {
	if c.Delivery.ID() == "" || !c.State.Final() {
		return notify.Invalid("delivery", "Name a delivery and the state it ends in.")
	}
	return nil
}

type finishDelivery struct{ s *Service }

func (h finishDelivery) Handle(ctx context.Context, c FinishDelivery) (struct{}, error) {
	d := c.Delivery
	return struct{}{}, h.s.finish(ctx, c.Notification, &d, c.State, c.Reason, c.Cause, c.who)
}
