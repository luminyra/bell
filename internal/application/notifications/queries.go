package notifications

import (
	"context"
	"time"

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

// GetNotification reads a notification of App, with its deliveries.
type GetNotification struct {
	App string
	ID  string
}

func (s *Service) getNotification(ctx context.Context, q GetNotification) (notify.Notification, error) {
	n, err := s.Store.Notification(ctx, q.ID)
	if err != nil {
		return notify.Notification{}, err
	}
	if n.App != q.App {
		return notify.Notification{}, notify.ErrNotFound
	}
	return n, nil
}

// Get returns a notification of app.
func (s *Service) Get(ctx context.Context, app, id string) (notify.Notification, error) {
	return s.useCases().get.Handle(ctx, GetNotification{App: app, ID: id})
}

// ListInbox reads a page of Size items, DefaultPageSize when zero, of the
// user's inbox, after the cursor After, unread ones only with UnreadOnly.
type ListInbox struct {
	User
	Size       int
	After      Cursor
	UnreadOnly bool
}

// Validate checks the page size.
func (q ListInbox) Validate() error {
	if q.Size < 0 || q.Size > MaxPageSize {
		return notify.Invalid("page_size", "The page size must be from 0 to 100.")
	}
	return nil
}

func (s *Service) listInbox(ctx context.Context, q ListInbox) (Page, error) {
	size := q.Size
	if size == 0 {
		size = DefaultPageSize
	}
	u := q.User
	items, err := s.Store.Inbox(ctx, u.App, u.ID, InboxQuery{UnreadOnly: q.UnreadOnly, Before: q.After, Limit: size + 1})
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

// Inbox lists a page of the user's inbox.
func (s *Service) Inbox(ctx context.Context, u User, size int, after Cursor, unreadOnly bool) (Page, error) {
	return s.useCases().inbox.Handle(ctx, ListInbox{User: u, Size: size, After: after, UnreadOnly: unreadOnly})
}

func (s *Service) countUnread(ctx context.Context, u User) (int64, error) {
	return s.Store.UnreadCount(ctx, u.App, u.ID)
}

// Unread counts the user's unread items.
func (s *Service) Unread(ctx context.Context, u User) (int64, error) {
	return s.useCases().unread.Handle(ctx, u)
}

// Find returns the notification id of any app, for operators.
func (s *Service) Find(ctx context.Context, id string) (notify.Notification, error) {
	return s.useCases().find.Handle(ctx, FindNotification{ID: id})
}

// FindNotification reads a notification of any app.
type FindNotification struct{ ID string }

func (s *Service) findNotification(ctx context.Context, q FindNotification) (notify.Notification, error) {
	return s.Store.Notification(ctx, q.ID)
}

// GetPreferences reads a user's preferences.
type GetPreferences struct{ User }

func (s *Service) getPreferences(ctx context.Context, q GetPreferences) (notify.Preferences, error) {
	return s.Store.Preferences(ctx, q.App, q.ID)
}

// Preferences returns the user's preferences.
func (s *Service) Preferences(ctx context.Context, u User) (notify.Preferences, error) {
	return s.useCases().preferences.Handle(ctx, GetPreferences{u})
}

// Keep is how long Housekeep leaves records.
type Keep struct {
	// Notifications is counted from when they were made, WardMail likewise
	// for those of ward's mail, and ReadInbox from when an item was read.
	Notifications, WardMail, ReadInbox time.Duration
}

// Housekeep deletes the records older than keep says, and the data of
// secret notifications that expired, which are texts with a code and mail that
// the relay had not ended. It is a chore of the housekeeping worker, not a
// use case: it raises nothing and needs no transaction of its own.
func (s *Service) Housekeep(ctx context.Context, keep Keep) (int64, error) {
	now := s.now()
	cleared, err := s.Store.ClearExpired(ctx, notify.SecretTemplates, now)
	if err != nil {
		return 0, err
	}
	deleted, err := s.Store.Housekeep(ctx, now.Add(-keep.Notifications), now.Add(-keep.ReadInbox))
	if err != nil {
		return cleared + deleted, err
	}
	ward, err := s.Store.DeleteNotifications(ctx, notify.WardMailTemplates, now.Add(-keep.WardMail))
	return cleared + deleted + ward, err
}
