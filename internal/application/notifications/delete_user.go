package notifications

import (
	"context"
	"log/slog"
	"time"

	"github.com/luminyra/bell/internal/domain/notify"
)

// DeletedUser is a user, or a machine, of App that ward deleted.
type DeletedUser struct {
	App string
	ID  string
	// Email and Phone are the addresses that they had verified, if any:
	// notifications sent to these alone were theirs too, up to Time.
	Email string
	Phone string
	// Time is when they were deleted.
	Time time.Time
}

// Validate checks that there is a user.
func (u DeletedUser) Validate() error {
	if u.App == "" || u.ID == "" {
		return notify.Invalid("user", "Name an app and a user.")
	}
	return nil
}

// Erased counts what was deleted of a user.
type Erased struct {
	Notifications, InboxItems int64
	// Preferences is 1 when the user had set any.
	Preferences int64
	// Webhooks and Events are those that waited to be sent, and events that
	// had been and were still kept.
	Webhooks, Events int64
}

type deleteUser struct{ s *Service }

func (h deleteUser) Handle(ctx context.Context, u DeletedUser) (Erased, error) {
	return h.s.Store.DeleteUser(ctx, u)
}

// DeleteUser deletes what bell keeps of a user that ward deleted, with what
// was still to be sent to them, and refuses anything new for them from then
// on. Repeating it deletes nothing more. An app that bell does not serve
// has nobody to delete.
func (s *Service) DeleteUser(ctx context.Context, u DeletedUser) error {
	_, err := s.EraseUser(ctx, u)
	return err
}

// EraseUser is DeleteUser, and says what it deleted.
func (s *Service) EraseUser(ctx context.Context, u DeletedUser) (Erased, error) {
	if _, ok := s.Apps[u.App]; !ok {
		s.logger().DebugContext(ctx, "deleted user ignored: bell does not serve the app", slog.String("app", u.App))
		return Erased{}, nil
	}
	erased, err := s.useCases().deleteUser.Handle(ctx, u)
	if err != nil {
		return Erased{}, err
	}
	s.logger().InfoContext(ctx, "deleted what was kept of a deleted user", slog.String("app", u.App),
		slog.Int64("notifications", erased.Notifications), slog.Int64("inbox_items", erased.InboxItems),
		slog.Int64("preferences", erased.Preferences), slog.Int64("webhooks", erased.Webhooks), slog.Int64("events", erased.Events))
	return erased, nil
}
