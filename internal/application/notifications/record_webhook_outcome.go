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
		return struct{}{}, s.finish(ctx, n, &d, notify.Delivered, "", "")
	}
	return struct{}{}, s.finish(ctx, n, &d, notify.Failed, notify.ReasonError, c.Cause)
}

// WebhookOutcome records what came of a webhook: accepted, or given up.
// An outcome that another one beat is ignored, as one of a webhook no
// longer sent.
func (s *Service) WebhookOutcome(ctx context.Context, id string, delivered bool, cause string) error {
	_, err := s.useCases().webhookOutcome.Handle(ctx, RecordWebhookOutcome{ID: id, Delivered: delivered, Cause: cause})
	return ignoreConflict(err)
}
