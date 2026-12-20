package notifications

import (
	"context"
	"slices"
	"time"

	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/writ"
)

// MarkRead marks the items IDs of the user's inbox read and returns its
// unread count. When it marked any, it raises the read mark with the IDs
// it marked.
type MarkRead struct {
	User
	IDs []string
}

// Validate checks how many items are marked.
func (c MarkRead) Validate() error {
	if len(c.IDs) > MaxMarkRead {
		return notify.Invalid("ids", "Mark at most 500 items at once.")
	}
	return nil
}

type markRead struct{ s *Service }

func (h markRead) Handle(ctx context.Context, c MarkRead) (int64, error) {
	s, u := h.s, c.User
	ids := slices.Compact(slices.Sorted(slices.Values(c.IDs)))
	now := s.now()
	marked, err := s.Store.MarkRead(ctx, u.App, u.ID, ids, now)
	if err != nil {
		return 0, err
	}
	unread, err := s.Store.UnreadCount(ctx, u.App, u.ID)
	if err != nil || len(marked) == 0 {
		return unread, err
	}
	writ.Raise(ctx, notify.Read(u.App, u.ID, marked, false, time.Time{}, unread, now))
	return unread, nil
}

// MarkRead marks items of the user's inbox read and returns the unread count.
func (s *Service) MarkRead(ctx context.Context, u User, ids []string) (int64, error) {
	return s.useCases().markRead.Handle(ctx, MarkRead{User: u, IDs: ids})
}
