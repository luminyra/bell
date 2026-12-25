package persistence

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/cask"
	"github.com/luminyra/writ"
)

// ThreadClosed reports whether the round of t was closed, and holds off its
// closing until the transaction of ctx ends when it was not.
func (s *Store) ThreadClosed(ctx context.Context, app string, t notify.Thread) (bool, error) {
	if err := s.lock(ctx, "pg_advisory_xact_lock_shared", "thread", app+"\x00"+t.Key); err != nil {
		return false, err
	}
	return s.db.Get[bool](ctx, "SELECT EXISTS (SELECT 1 FROM closed_threads WHERE app_id = @app AND thread = @thread AND through >= @at)",
		cask.Args{"app": app, "thread": t.Key, "at": t.Time})
}

// CloseThread records that the round of t and those before it are closed at
// at, ends the time of their notifications, so that nothing more of them is
// sent, and returns those with their inbox items. With a user it closes the
// round for them alone.
func (s *Store) CloseThread(ctx context.Context, app string, t notify.Thread, user string, at time.Time) ([]notify.Notification, []notify.InboxItem, error) {
	if err := s.lock(ctx, "pg_advisory_xact_lock", "thread", app+"\x00"+t.Key); err != nil {
		return nil, nil, err
	}
	args := cask.Args{"app": app, "thread": t.Key, "through": t.Time, "at": at, "user": user}
	if user == "" {
		if _, err := s.db.Exec(ctx, `
		INSERT INTO closed_threads (app_id, thread, through, closed_at) VALUES (@app, @thread, @through, @at)
		ON CONFLICT (app_id, thread) DO UPDATE SET through = GREATEST(closed_threads.through, EXCLUDED.through), closed_at = EXCLUDED.closed_at`, args); err != nil {
			return nil, nil, err
		}
	}
	round := "app_id = @app AND thread = @thread AND thread_at <= @through"
	if user != "" {
		round += " AND user_id = @user"
	}
	// This waits for the items being added to inboxes, and those added later
	// find the time over: see OpenDelivery.
	if _, err := s.db.Exec(ctx, "UPDATE notifications SET expires_at = @at WHERE "+round+" AND (expires_at IS NULL OR expires_at > @at)", args); err != nil {
		return nil, nil, err
	}
	pos, err := s.db.List[notificationPO](ctx, "SELECT "+notificationColumns+" FROM notifications WHERE "+round+" ORDER BY id", args)
	if err != nil {
		return nil, nil, err
	}
	ns := make([]notify.Notification, len(pos))
	for i, po := range pos {
		if ns[i], err = po.domain(); err != nil {
			return nil, nil, err
		}
	}
	rows, err := s.db.List[inboxPO](ctx, "SELECT "+inboxColumns+" FROM inbox_items WHERE notification_id IN (SELECT id FROM notifications WHERE "+round+") ORDER BY id FOR UPDATE", args)
	if err != nil {
		return nil, nil, err
	}
	items := make([]notify.InboxItem, len(rows))
	for i, po := range rows {
		if items[i], err = po.domain(); err != nil {
			return nil, nil, err
		}
	}
	return ns, items, nil
}

// OverdueThreads returns up to limit rounds whose time was over at at and that
// inboxes still show as open, in order and after the round of after.
func (s *Store) OverdueThreads(ctx context.Context, at time.Time, after notifications.Ask, limit int) ([]notifications.Ask, error) {
	return s.asks(ctx, `
		SELECT n.app_id, n.thread, max(n.thread_at) AS thread_at, '' AS organization_id, '' AS user_id
		FROM inbox_items i JOIN notifications n ON n.id = i.notification_id
		WHERE i.expires_at <= @at AND i.closed_at IS NULL AND n.thread <> ''
			AND (n.app_id, n.thread) > (@app::text, @thread::text)
		GROUP BY n.app_id, n.thread ORDER BY n.app_id, n.thread LIMIT @limit`,
		cask.Args{"app": after.App, "thread": after.Thread.Key, "at": at, "limit": limit})
}

// RestrictedAsks returns whom the notifications ask that are open at at and
// that only the credential managers of an organization may see, and those of
// sources, which have no end of their own.
func (s *Store) RestrictedAsks(ctx context.Context, at time.Time, sources []string) ([]notifications.Ask, error) {
	return s.asks(ctx, `
		SELECT app_id, thread, max(thread_at) AS thread_at, organization_id, user_id FROM (
			SELECT app_id, thread, thread_at, organization_id, user_id FROM notifications
			WHERE organization_id <> '' AND expires_at > @at AND thread <> ''
			UNION ALL
			SELECT app_id, thread, thread_at, organization_id, user_id FROM notifications
			WHERE organization_id = '' AND thread <> '' AND expires_at IS NULL
				AND split_part(thread, ':', 1) = ANY (string_to_array(@sources, ','))
		) asks GROUP BY app_id, organization_id, user_id, thread
		ORDER BY app_id, organization_id, user_id, thread`, cask.Args{"at": at, "sources": strings.Join(sources, ",")})
}

func (s *Store) asks(ctx context.Context, query string, args cask.Args) ([]notifications.Ask, error) {
	rows, err := s.db.List[struct {
		App          string    `db:"app_id"`
		Thread       string    `db:"thread"`
		ThreadAt     time.Time `db:"thread_at"`
		Organization string    `db:"organization_id"`
		User         string    `db:"user_id"`
	}](ctx, query, args)
	out := make([]notifications.Ask, len(rows))
	for i, r := range rows {
		out[i] = notifications.Ask{App: r.App, User: r.User, Organization: r.Organization, Thread: notify.Thread{Key: r.Thread, Time: r.ThreadAt.UTC()}}
	}
	return out, err
}

// CloseInboxItem saves the words and the outcome of a closed item.
func (s *Store) CloseInboxItem(ctx context.Context, it notify.InboxItem) error {
	_, err := s.db.Exec(ctx, "UPDATE inbox_items SET title = @title, body = @body, closed_at = @closed, outcome = @outcome WHERE id = @id",
		cask.Args{"id": it.ID, "title": it.Title, "body": it.Body, "closed": nullTime(it.CloseTime), "outcome": string(it.Outcome)})
	return err
}

// OpenDelivery locks d and its notification against being ended, expired or
// deleted until the transaction of ctx ends, and returns when the
// notification expires. A delivery that is gone, or was ended since it was
// loaded, is a writ.ErrConflict.
func (s *Store) OpenDelivery(ctx context.Context, d *notify.Delivery) (time.Time, error) {
	conflict := writ.Conflict("delivery", d.ID(), d.Version())
	found, err := s.db.List[string](ctx, "SELECT id FROM deliveries WHERE id = @id AND version = @version FOR UPDATE", cask.Args{"id": d.ID(), "version": d.Version()})
	if err != nil || len(found) == 0 {
		return time.Time{}, orConflict(err, conflict)
	}
	expires, err := s.db.List[struct {
		At sql.NullTime `db:"expires_at"`
	}](ctx, "SELECT expires_at FROM notifications WHERE id = @id FOR SHARE", cask.Args{"id": d.NotificationID})
	if err != nil || len(expires) == 0 {
		return time.Time{}, orConflict(err, conflict)
	}
	return utc(expires[0].At), nil
}
