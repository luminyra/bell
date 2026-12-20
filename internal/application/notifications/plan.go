package notifications

import (
	"context"
	"errors"

	"github.com/luminyra/bell/internal/domain/notify"
)

// PlanNotification is the relay's job of planning the accepted
// notification ID: it looks the recipient up in ward and their
// preferences, outside any transaction, then runs [RecordPlan]. A
// notification that is gone or planned already is left alone.
type PlanNotification struct{ ID string }

type planNotification struct{ s *Service }

func (h planNotification) Handle(ctx context.Context, c PlanNotification) (struct{}, error) {
	s := h.s
	n, err := s.Store.Notification(ctx, c.ID)
	if errors.Is(err, notify.ErrNotFound) {
		return struct{}{}, nil
	}
	if err != nil || n.State != notify.NotificationAccepted {
		return struct{}{}, err
	}
	var who recipient
	if _, ok := s.Templates.Template(n.Template); ok {
		if who, err = s.lookUp(ctx, n); err != nil {
			return struct{}{}, err
		}
	}
	_, err = s.useCases().recordPlan.Handle(ctx, RecordPlan{Notification: n, Contact: who.contact, Preferences: who.prefs})
	return struct{}{}, err
}
