package persistence

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/cask"
)

// userKey names a user of an app, as the keys of the events about them do.
func userKey(app, user string) string { return app + "\x00" + user }

// digest is the SHA-256 of a user's key, in hex: the digest of
// deleted_users, and the key_hash that dove's outbox keeps of the key.
func digest(app, user string) string {
	h := sha256.Sum256([]byte(userKey(app, user)))
	return hex.EncodeToString(h[:])
}

// UserDeleted reports whether ward deleted the user, and holds off the
// deletion of one it did not until the transaction of ctx ends.
func (s *Store) UserDeleted(ctx context.Context, app, user string) (bool, error) {
	if err := s.lock(ctx, "pg_advisory_xact_lock_shared", "user", userKey(app, user)); err != nil {
		return false, err
	}
	return s.db.Get[bool](ctx, "SELECT EXISTS (SELECT 1 FROM deleted_users WHERE digest = @digest)", cask.Args{"digest": digest(app, user)})
}

// lock takes an advisory lock of a kind and a key until the transaction of
// ctx ends. Two keys that share a lock only wait for one another.
func (s *Store) lock(ctx context.Context, how, kind, key string) error {
	h := sha256.Sum256([]byte(key))
	_, err := s.db.Exec(ctx, "SELECT "+how+"(hashtextextended(@key, 0))", cask.Args{"key": "bell/" + kind + "/" + hex.EncodeToString(h[:])})
	return err
}

// ofUser picks the notifications n for a user: those that name them, and
// those to their bare address, as long as it was theirs.
//
// It is a union, not a condition with OR, so that each branch goes by an
// index of its own and none reads the whole table.
const ofUser = `n.id IN (
	SELECT id FROM notifications WHERE app_id = @app AND user_id = @user AND user_id <> ''
	UNION ALL
	SELECT id FROM notifications WHERE app_id = @app AND user_id = '' AND created_at <= @at AND lower(email) = lower(@email::text) AND email <> ''
	UNION ALL
	SELECT id FROM notifications WHERE app_id = @app AND user_id = '' AND created_at <= @at AND phone = @phone::text AND phone <> '')`

// userArgs are the arguments of the statements about a user, ofUser among
// them.
func userArgs(u notifications.DeletedUser) cask.Args {
	return cask.Args{"app": u.App, "user": u.ID, "email": u.Email, "phone": u.Phone, "at": u.Time, "digest": digest(u.App, u.ID)}
}

// DeleteUser deletes what bell has of a user, in the transaction of ctx, and
// marks them as deleted for good.
//
// It locks the deliveries before the notifications, as those who end a
// delivery do, and waits for them. Whoever comes later finds nothing left and
// rolls back.
func (s *Store) DeleteUser(ctx context.Context, u notifications.DeletedUser) (notifications.Erased, error) {
	var out notifications.Erased
	if err := s.lock(ctx, "pg_advisory_xact_lock", "user", userKey(u.App, u.ID)); err != nil {
		return out, err
	}
	args := userArgs(u)
	for _, q := range []struct {
		query string
		count *int64
	}{
		{"INSERT INTO deleted_users (digest, deleted_at) VALUES (@digest, now()) ON CONFLICT DO NOTHING", nil},
		{`SELECT d.id FROM deliveries d JOIN notifications n ON n.id = d.notification_id WHERE ` + ofUser + ` ORDER BY d.id FOR UPDATE OF d`, nil},
		// A queued webhook has the ID of its delivery, or that of an event
		// about the user, by whom it is ordered.
		{`DELETE FROM bell_webhooks WHERE tenant = @app AND id IN (
			SELECT d.id FROM deliveries d JOIN notifications n ON n.id = d.notification_id WHERE ` + ofUser + `)`, &out.Webhooks},
		{"DELETE FROM notifications n WHERE " + ofUser, &out.Notifications}, // and their deliveries
		{"DELETE FROM inbox_items WHERE app_id = @app AND user_id = @user", &out.InboxItems},
		// After the inbox items: this waited for whoever was marking them
		// read, and has queued an event about it.
		{"DELETE FROM bell_webhooks WHERE tenant = @app AND order_key = @user", &out.Webhooks},
		{"DELETE FROM preferences WHERE app_id = @app AND user_id = @user", &out.Preferences},
		{"DELETE FROM bell_events WHERE key_hash = @digest", &out.Events},
		// A provider's error may repeat the address.
		{`UPDATE test_sends SET error = '' WHERE app_id = @app AND (
			@email::text <> '' AND strpos(lower(error), lower(@email::text)) > 0 OR @phone::text <> '' AND strpos(error, @phone::text) > 0)`, nil},
	} {
		r, err := s.db.Exec(ctx, q.query, args)
		if err != nil {
			return out, err
		}
		if q.count != nil {
			n, err := r.RowsAffected()
			if err != nil {
				return out, err
			}
			*q.count += n
		}
	}
	return out, nil
}

// Users returns the users and machines of app that bell has something of, but
// those that DeleteUser has marked as deleted.
func (s *Store) Users(ctx context.Context, app string) ([]string, error) {
	return s.db.List[string](ctx, `SELECT user_id FROM (
			SELECT user_id FROM notifications WHERE app_id = @app
			UNION SELECT user_id FROM inbox_items WHERE app_id = @app
			UNION SELECT user_id FROM preferences WHERE app_id = @app
			UNION SELECT order_key FROM bell_webhooks WHERE tenant = @app
		) u WHERE user_id <> '' AND NOT EXISTS (
			SELECT 1 FROM deleted_users WHERE digest = encode(sha256(convert_to(@app::text, 'UTF8') || '\x00'::bytea || convert_to(user_id, 'UTF8')), 'hex')
		) ORDER BY user_id`, cask.Args{"app": app})
}

// Kept counts what DeleteUser would delete of a user.
func (s *Store) Kept(ctx context.Context, u notifications.DeletedUser) (notifications.Erased, error) {
	var out notifications.Erased
	args := userArgs(u)
	for _, q := range []struct {
		from  string
		count *int64
	}{
		{"notifications n WHERE " + ofUser, &out.Notifications},
		{"inbox_items WHERE app_id = @app AND user_id = @user", &out.InboxItems},
		{"preferences WHERE app_id = @app AND user_id = @user", &out.Preferences},
		{"bell_webhooks WHERE tenant = @app AND order_key = @user", &out.Webhooks},
		{"bell_events WHERE key_hash = @digest", &out.Events},
	} {
		n, err := s.db.Get[int64](ctx, "SELECT count(*) FROM "+q.from, args)
		if err != nil {
			return out, err
		}
		*q.count = n
	}
	return out, nil
}
