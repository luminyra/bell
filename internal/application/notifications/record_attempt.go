package notifications

import (
	"context"

	"github.com/luminyra/bell/internal/domain/notify"
)

// RecordAttempt records an attempt at Delivery that failed with Cause and
// may pass: its attempts and error. The delivery stays pending, for the
// relay to try again. A delivery that changed since it was loaded is a
// writ.ErrConflict.
type RecordAttempt struct {
	Delivery notify.Delivery
	Cause    string
}

// Validate checks that there is a delivery.
func (c RecordAttempt) Validate() error {
	if c.Delivery.ID() == "" {
		return notify.Invalid("delivery", "Name a delivery.")
	}
	return nil
}

type recordAttempt struct{ s *Service }

func (h recordAttempt) Handle(ctx context.Context, c RecordAttempt) (struct{}, error) {
	d := c.Delivery
	d.Retry(c.Cause, h.s.now())
	return struct{}{}, h.s.Store.SaveDelivery(ctx, &d)
}
