package notifications

import (
	"context"
	"time"

	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/writ"
)

// MarkAllRead marks the items of the user's inbox created up to Before, or
// all of them when Before is zero, read and returns its unread count. When
// it marked any, it raises the read mark.
type MarkAllRead struct {
	User
	Before time.Time
}

type markAllRead struct{ s *Service }

func (h markAllRead) Handle(ctx context.Context, c MarkAllRead) (int64, error) {
	s, u := h.s, c.User
	now := s.now()
	n, err := s.Store.MarkAllRead(ctx, u.App, u.ID, c.Before, now)
	if err != nil {
		return 0, err
	}
	unread, err := s.Store.UnreadCount(ctx, u.App, u.ID)
	if err != nil || n == 0 {
		return unread, err
	}
	writ.Raise(ctx, notify.Read(u.App, u.ID, nil, true, c.Before.UTC(), unread, now))
	return unread, nil
}

// MarkAllRead marks the user's items created up to before, or all when
// before is zero, read, and returns the unread count.
func (s *Service) MarkAllRead(ctx context.Context, u User, before time.Time) (int64, error) {
	return s.useCases().markAllRead.Handle(ctx, MarkAllRead{User: u, Before: before})
}
