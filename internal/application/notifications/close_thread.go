package notifications

import (
	"context"
	"log/slog"

	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/writ"
)

// CloseThread closes the round of Thread, which ended in Outcome, and those
// before it, which it supersedes. Nothing more of their notifications is
// sent, one that comes late is refused, and their inbox items say what came
// of them, in the words that Words names a template of for each outcome. With
// User it closes the round for them alone, and it stays open for others.
type CloseThread struct {
	App     string
	Thread  notify.Thread
	User    string
	Outcome notify.Outcome
	Words   func(notify.Outcome) string
}

// Validate checks that there is a round and an outcome.
func (c CloseThread) Validate() error {
	if c.Thread.Key == "" || c.Thread.Time.IsZero() || c.Outcome == "" {
		return notify.Invalid("thread", "Name a thread, its time and an outcome.")
	}
	return nil
}

type closeThread struct{ s *Service }

func (h closeThread) Handle(ctx context.Context, c CloseThread) (struct{}, error) {
	s, now, thread := h.s, h.s.now(), c.Thread.Round()
	ns, items, err := s.Store.CloseThread(ctx, c.App, thread, c.User, now)
	if err != nil {
		return struct{}{}, err
	}
	of := make(map[string]notify.Notification, len(ns))
	for _, n := range ns {
		of[n.ID] = n
	}
	for _, it := range items {
		n := of[it.NotificationID]
		outcome := c.Outcome
		if n.Thread.Time.Before(thread.Time) {
			outcome = notify.Superseded
		}
		if !it.Close(outcome, now) {
			continue
		}
		if words, err := h.words(ctx, n, c.Words(outcome)); err != nil {
			// The outcome is what counts: the item closes in its old words.
			s.logger().WarnContext(ctx, "closed inbox item not reworded", slog.String("item", it.ID), slog.Any("error", err))
		} else {
			it.Title, it.Body = words.Title, words.Body
		}
		if err := s.Store.CloseInboxItem(ctx, it); err != nil {
			return struct{}{}, err
		}
		unread, err := s.Store.UnreadCount(ctx, it.App, it.UserID)
		if err != nil {
			return struct{}{}, err
		}
		writ.Raise(ctx, notify.ItemClosed(it, unread))
	}
	return struct{}{}, nil
}

// words returns the words of the template name for the inbox item of n, in
// the language of n.
func (h closeThread) words(ctx context.Context, n notify.Notification, name string) (templates.Content, error) {
	t, err := h.s.Templates.Live(ctx, n.App, name)
	if err != nil {
		return templates.Content{}, err
	}
	return t.Render(n.Locale, t.Template, notify.Inbox, cloneData(n))
}

// CloseThread closes a round of a thread and those before it.
func (s *Service) CloseThread(ctx context.Context, c CloseThread) error {
	_, err := s.useCases().closeThread.Handle(ctx, c)
	return err
}
