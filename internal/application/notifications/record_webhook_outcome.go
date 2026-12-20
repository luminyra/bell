package notifications

import (
	"context"
	"errors"

	"github.com/luminyra/bell/internal/domain/notify"
)

// RecordWebhookOutcome records what came of the webhook of the delivery
// ID: accepted by the endpoint with Delivered, or given up for Cause,
// which plans the delivery's fallback. An outcome of what is not a sent
// webhook is ignored.
type RecordWebhookOutcome struct {
	ID        string
	Delivered bool
	Cause     string

	// who is the recipient that the fallback needs, looked up before the
	// transaction.
	who *recipient
}

type recordWebhookOutcome struct{ s *Service }

func (h recordWebhookOutcome) Handle(ctx context.Context, c RecordWebhookOutcome) (struct{}, error) {
	s := h.s
	d, err := s.Store.Delivery(ctx, c.ID)
	if errors.Is(err, notify.ErrNotFound) {
		return struct{}{}, nil
	}
	if err != nil || d.Channel != notify.Webhook || d.State != notify.Sent {
		return struct{}{}, err
	}
	n, err := s.Store.Notification(ctx, d.NotificationID)
	if err != nil {
		return struct{}{}, err
	}
	if c.Delivered {
		return struct{}{}, s.finish(ctx, n, &d, notify.Delivered, "", "", nil)
	}
	return struct{}{}, s.finish(ctx, n, &d, notify.Failed, notify.ReasonError, c.Cause, c.who)
}

// WebhookOutcome records what came of a webhook: accepted, or given up.
// An outcome that another one beat is ignored, as one of a webhook no
// longer sent.
func (s *Service) WebhookOutcome(ctx context.Context, id string, delivered bool, cause string) error {
	c := RecordWebhookOutcome{ID: id, Delivered: delivered, Cause: cause}
	if !delivered {
		d, err := s.Store.Delivery(ctx, id)
		if errors.Is(err, notify.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if c.who, err = s.deliveryRecipient(ctx, d.NotificationID, d.Channel, notify.Failed); err != nil {
			return err
		}
	}
	_, err := s.useCases().webhookOutcome.Handle(ctx, c)
	return ignoreConflict(err)
}
