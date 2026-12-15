package notifications

import (
	"context"
	"slices"
	"time"

	"github.com/luminyra/bell/api/event"
	"github.com/luminyra/bell/internal/domain/notify"
)

// User is a signed-in user of an app.
type User struct {
	App string
	ID  string
}

// Page is a page of an inbox.
type Page struct {
	Items []notify.InboxItem
	// Next is the cursor of the next page; zero on the last.
	Next   Cursor
	Unread int64
}

// The sizes of inbox pages.
const (
	DefaultPageSize = 20
	MaxPageSize     = 100
	MaxMarkRead     = 500
)

// Inbox lists a page of the user's inbox.
func (s *Service) Inbox(ctx context.Context, u User, size int, after Cursor, unreadOnly bool) (Page, error) {
	switch {
	case size < 0 || size > MaxPageSize:
		return Page{}, notify.Invalid("page_size", "The page size must be from 0 to 100.")
	case size == 0:
		size = DefaultPageSize
	}
	items, err := s.Store.Inbox(ctx, u.App, u.ID, InboxQuery{UnreadOnly: unreadOnly, Before: after, Limit: size + 1})
	if err != nil {
		return Page{}, err
	}
	var p Page
	if len(items) > size {
		items = items[:size]
		last := items[size-1]
		p.Next = Cursor{Time: last.CreateTime, ID: last.ID}
	}
	p.Items = items
	p.Unread, err = s.Store.UnreadCount(ctx, u.App, u.ID)
	return p, err
}

// Unread counts the user's unread items.
func (s *Service) Unread(ctx context.Context, u User) (int64, error) {
	return s.Store.UnreadCount(ctx, u.App, u.ID)
}

// MarkRead marks items of the user's inbox read and returns the unread count.
func (s *Service) MarkRead(ctx context.Context, u User, ids []string) (int64, error) {
	if len(ids) > MaxMarkRead {
		return 0, notify.Invalid("ids", "Mark at most 500 items at once.")
	}
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	var unread int64
	err := s.Store.Tx(ctx, func(ctx context.Context) error {
		marked, err := s.Store.MarkRead(ctx, u.App, u.ID, ids, s.now())
		if err != nil {
			return err
		}
		if unread, err = s.Store.UnreadCount(ctx, u.App, u.ID); err != nil || len(marked) == 0 || s.Events == nil {
			return err
		}
		return s.Events.Publish(ctx, u.App, u.ID, event.InboxRead, event.InboxReadData{AppID: u.App, UserID: u.ID, ItemIDs: marked, UnreadCount: unread})
	})
	return unread, err
}

// MarkAllRead marks the user's items created up to before, or all when
// before is zero, read, and returns the unread count.
func (s *Service) MarkAllRead(ctx context.Context, u User, before time.Time) (int64, error) {
	var unread int64
	err := s.Store.Tx(ctx, func(ctx context.Context) error {
		n, err := s.Store.MarkAllRead(ctx, u.App, u.ID, before, s.now())
		if err != nil {
			return err
		}
		if unread, err = s.Store.UnreadCount(ctx, u.App, u.ID); err != nil || n == 0 || s.Events == nil {
			return err
		}
		return s.Events.Publish(ctx, u.App, u.ID, event.InboxRead, event.InboxReadData{AppID: u.App, UserID: u.ID, All: true, Before: before.UTC(), UnreadCount: unread})
	})
	return unread, err
}

// Preferences returns the user's preferences.
func (s *Service) Preferences(ctx context.Context, u User) (notify.Preferences, error) {
	return s.Store.Preferences(ctx, u.App, u.ID)
}

// SetPreferences replaces the user's preferences.
func (s *Service) SetPreferences(ctx context.Context, u User, p notify.Preferences) (notify.Preferences, error) {
	if err := p.Validate(); err != nil {
		return notify.Preferences{}, err
	}
	p = p.Normalize()
	return p, s.Store.SavePreferences(ctx, u.App, u.ID, p)
}

// Housekeep deletes notifications older than keep and read inbox items read
// longer than keepRead ago.
func (s *Service) Housekeep(ctx context.Context, keep, keepRead time.Duration) (int64, error) {
	now := s.now()
	return s.Store.Housekeep(ctx, now.Add(-keep), now.Add(-keepRead))
}
