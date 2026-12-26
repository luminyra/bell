package notifications

import (
	"context"
	"log/slog"
	"slices"

	"github.com/luminyra/bell/internal/domain/notify"
)

// RecordPlan plans an accepted notification for the recipient that ward
// and the preferences describe: it words it in the recipient's language,
// chooses its channels and adds a delivery on each, which a pending one
// stages. A notification of a template no longer configured fails. A
// notification that is no longer accepted is a writ.ErrConflict.
type RecordPlan struct {
	Notification notify.Notification
	Contact      Contact
	Preferences  notify.Preferences
}

// Validate checks that there is a notification.
func (c RecordPlan) Validate() error {
	if c.Notification.ID == "" {
		return notify.Invalid("notification", "Name a notification.")
	}
	return nil
}

type recordPlan struct{ s *Service }

func (h recordPlan) Handle(ctx context.Context, c RecordPlan) (struct{}, error) {
	s, n := h.s, c.Notification
	t, ok, err := s.template(ctx, n)
	if err != nil {
		return struct{}{}, err
	}
	if !ok {
		s.logger().WarnContext(ctx, "notification of a template no longer configured", slog.String("notification", n.ID), slog.String("template", n.Template))
		return struct{}{}, s.failPlan(ctx, n)
	}
	who := recipient{contact: c.Contact, prefs: c.Preferences}
	n.Locale = t.Locale(n.Locale, who.prefs.Locale, s.app(n.App).DefaultLocale)
	channels := n.Channels
	if len(channels) == 0 {
		channels = t.Template.Channels
	}
	now := s.now()
	var planned []*notify.Delivery
	for _, ch := range channels {
		planned = append(planned, s.chain(n, t, who, ch, "", now, channels)...)
	}
	if err := s.Store.SetState(ctx, n.ID, notify.NotificationAccepted, notify.NotificationPlanned, n.Locale); err != nil {
		return struct{}{}, err
	}
	if !slices.ContainsFunc(planned, func(d *notify.Delivery) bool { return d.State == notify.Pending }) {
		if err := s.wipe(ctx, n); err != nil {
			return struct{}{}, err
		}
	}
	return struct{}{}, s.Store.AddDeliveries(ctx, planned...)
}

// failPlan ends n, an accepted notification that cannot be planned.
func (s *Service) failPlan(ctx context.Context, n notify.Notification) error {
	if err := s.Store.SetState(ctx, n.ID, notify.NotificationAccepted, notify.NotificationFailed, n.Locale); err != nil {
		return err
	}
	return s.wipe(ctx, n)
}
