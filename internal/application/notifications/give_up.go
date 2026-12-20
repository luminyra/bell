package notifications

import (
	"context"
	"errors"
	"log/slog"

	"github.com/luminyra/bell/internal/domain/notify"
)

// GiveUp ends what the relay gave up on, with the message's Topic and ID
// and the last error, Cause: a notification that could not be planned
// fails, and a delivery that failed every attempt fails, which plans its
// fallback. What is gone, or no longer waits, is left alone.
type GiveUp struct {
	Topic string
	ID    string
	Cause string
}

type giveUp struct{ s *Service }

func (h giveUp) Handle(ctx context.Context, c GiveUp) (struct{}, error) {
	s := h.s
	switch c.Topic {
	case TopicPlan:
		n, err := s.Store.Notification(ctx, c.ID)
		if errors.Is(err, notify.ErrNotFound) {
			return struct{}{}, nil
		}
		if err != nil || n.State != notify.NotificationAccepted {
			return struct{}{}, err
		}
		s.logger().WarnContext(ctx, "notification not planned", slog.String("notification", c.ID), slog.String("error", c.Cause))
		return struct{}{}, s.Store.SetState(ctx, c.ID, notify.NotificationAccepted, notify.NotificationFailed, n.Locale)
	case TopicDeliver:
		d, err := s.Store.Delivery(ctx, c.ID)
		if errors.Is(err, notify.ErrNotFound) {
			return struct{}{}, nil
		}
		if err != nil || d.State.Final() {
			return struct{}{}, err
		}
		n, err := s.Store.Notification(ctx, d.NotificationID)
		if err != nil {
			return struct{}{}, err
		}
		return struct{}{}, s.finish(ctx, n, &d, notify.Failed, notify.ReasonError, c.Cause)
	}
	return struct{}{}, nil
}

// GiveUp ends what the relay gave up on: a notification that could not be
// planned, or a delivery that failed every attempt.
func (s *Service) GiveUp(ctx context.Context, topic, id, cause string) error {
	_, err := s.useCases().giveUp.Handle(ctx, GiveUp{Topic: topic, ID: id, Cause: cause})
	return err
}
