// Package persistence keeps bell's data in PostgreSQL through cask:
// notifications, deliveries, inbox items, preferences and templates.
package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/cask"
	"github.com/luminyra/writ"
)

// Store implements notifications.Store.
type Store struct{ db *cask.DB }

var _ notifications.Store = (*Store)(nil)

// New keeps bell's data in db, which must be migrated with migrations.FS.
func New(db *cask.DB) *Store { return &Store{db: db} }

func (s *Store) Tx(ctx context.Context, fn func(ctx context.Context) error) error {
	return s.db.Tx(ctx, fn)
}

type notificationPO struct {
	ID             string         `db:"id"`
	App            string         `db:"app_id"`
	UserID         string         `db:"user_id"`
	Email          string         `db:"email"`
	Phone          string         `db:"phone"`
	Chats          []byte         `db:"chats"`
	Template       string         `db:"template"`
	Version        int            `db:"template_version"`
	Category       string         `db:"category"`
	Data           []byte         `db:"data"`
	Channels       string         `db:"channels"`
	Locale         string         `db:"locale"`
	IdempotencyKey sql.NullString `db:"idempotency_key"`
	State          string         `db:"state"`
	CreatedAt      time.Time      `db:"created_at"`
	ExpiresAt      sql.NullTime   `db:"expires_at"`
	Thread         string         `db:"thread"`
	ThreadAt       sql.NullTime   `db:"thread_at"`
	Organization   string         `db:"organization_id"`
}

const notificationColumns = "id, app_id, user_id, email, phone, chats, template, template_version, category, data, channels, locale, idempotency_key, state, created_at, expires_at, thread, thread_at, organization_id"

func (po notificationPO) domain() (notify.Notification, error) {
	n := notify.Notification{
		ID: po.ID, App: po.App, Recipient: notify.Recipient{UserID: po.UserID, Email: po.Email, Phone: po.Phone},
		Template: po.Template, TemplateVersion: po.Version, Category: po.Category, Locale: po.Locale, IdempotencyKey: po.IdempotencyKey.String,
		State: notify.State(po.State), CreateTime: po.CreatedAt.UTC(), ExpireTime: utc(po.ExpiresAt),
		Thread: notify.Thread{Key: po.Thread, Time: utc(po.ThreadAt)}, Organization: po.Organization,
	}
	if po.Channels != "" {
		for c := range strings.SplitSeq(po.Channels, ",") {
			n.Channels = append(n.Channels, notify.Channel(c))
		}
	}
	if err := json.Unmarshal(po.Chats, &n.Recipient.Chats); err != nil {
		return n, err
	}
	if err := json.Unmarshal(po.Data, &n.Data); err != nil {
		return n, err
	}
	return n, nil
}

func (s *Store) CreateNotification(ctx context.Context, n notify.Notification) (notify.Notification, bool, error) {
	data, err := json.Marshal(nonNil(n.Data))
	if err != nil {
		return n, false, err
	}
	chats, err := json.Marshal(nonNil(n.Recipient.Chats))
	if err != nil {
		return n, false, err
	}
	channels := make([]string, len(n.Channels))
	for i, c := range n.Channels {
		channels[i] = string(c)
	}
	result, err := s.db.Exec(ctx, `
		INSERT INTO notifications (`+notificationColumns+`)
		VALUES (@id, @app, @user, @email, @phone, @chats::jsonb, @template, @version, @category, @data::jsonb, @channels, @locale, @key, @state, @created, @expires, @thread, @thread_at, @organization)
		ON CONFLICT (app_id, idempotency_key) WHERE idempotency_key IS NOT NULL DO NOTHING`,
		cask.Args{
			"id": n.ID, "app": n.App, "user": n.Recipient.UserID, "email": n.Recipient.Email, "phone": n.Recipient.Phone,
			"chats":    string(chats),
			"template": n.Template, "version": n.TemplateVersion, "category": n.Category, "data": string(data), "channels": strings.Join(channels, ","),
			"locale": n.Locale, "key": sql.NullString{String: n.IdempotencyKey, Valid: n.IdempotencyKey != ""},
			"state": string(n.State), "created": n.CreateTime, "expires": nullTime(n.ExpireTime),
			"thread": n.Thread.Key, "thread_at": nullTime(n.Thread.Time), "organization": n.Organization,
		})
	if err != nil {
		return n, false, err
	}
	if created, err := result.RowsAffected(); err != nil || created == 1 {
		return n, false, err
	}
	first, err := s.ByIdempotencyKey(ctx, n.App, n.IdempotencyKey)
	return first, err == nil, err
}

func (s *Store) ByIdempotencyKey(ctx context.Context, app, key string) (notify.Notification, error) {
	return s.notification(ctx, "app_id = @app AND idempotency_key = @key", cask.Args{"app": app, "key": key})
}

func (s *Store) Notification(ctx context.Context, id string) (notify.Notification, error) {
	return s.notification(ctx, "id = @id", cask.Args{"id": id})
}

func (s *Store) notification(ctx context.Context, where string, args cask.Args) (notify.Notification, error) {
	po, err := s.db.Get[notificationPO](ctx, "SELECT "+notificationColumns+" FROM notifications WHERE "+where, args)
	if errors.Is(err, cask.ErrNotFound) {
		return notify.Notification{}, notify.ErrNotFound
	}
	if err != nil {
		return notify.Notification{}, err
	}
	n, err := po.domain()
	if err != nil {
		return n, err
	}
	n.Deliveries, err = s.deliveries(ctx, n.ID)
	return n, err
}

// SetState moves a notification from one state to another, or returns
// writ.ErrConflict when it is no longer in from.
func (s *Store) SetState(ctx context.Context, id string, from, to notify.State, locale string) error {
	result, err := s.db.Exec(ctx, "UPDATE notifications SET state = @to, locale = @locale WHERE id = @id AND state = @from",
		cask.Args{"id": id, "from": string(from), "to": string(to), "locale": locale})
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return orConflict(err, writ.Conflict("notification", id, 0))
	}
	return nil
}

// ClearData deletes the data of a notification.
func (s *Store) ClearData(ctx context.Context, id string) error {
	_, err := s.db.Exec(ctx, "UPDATE notifications SET data = '{}' WHERE id = @id", cask.Args{"id": id})
	return err
}

// ClearExpired deletes the data of the notifications of templates that
// expired before before, and returns how many had any.
func (s *Store) ClearExpired(ctx context.Context, templates []string, before time.Time) (int64, error) {
	result, err := s.db.Exec(ctx, "UPDATE notifications SET data = '{}' WHERE template IN (@templates) AND expires_at < @before AND data <> '{}'",
		cask.Args{"templates": templates, "before": before})
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// DeleteNotifications deletes the notifications of templates made before
// before, with their deliveries, and returns how many there were.
func (s *Store) DeleteNotifications(ctx context.Context, templates []string, before time.Time) (int64, error) {
	result, err := s.db.Exec(ctx, "DELETE FROM notifications WHERE template IN (@templates) AND created_at < @before", cask.Args{"templates": templates, "before": before})
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// orConflict returns err, or conflict when err is nil.
func orConflict(err, conflict error) error {
	if err != nil {
		return err
	}
	return conflict
}

type deliveryPO struct {
	ID             string       `db:"id"`
	NotificationID string       `db:"notification_id"`
	Channel        string       `db:"channel"`
	State          string       `db:"state"`
	Address        string       `db:"address"`
	Reason         string       `db:"reason"`
	Error          string       `db:"error"`
	Attempts       int          `db:"attempts"`
	ProviderID     string       `db:"provider_id"`
	FallbackOf     string       `db:"fallback_of"`
	ResendOf       string       `db:"resend_of"`
	CreatedAt      time.Time    `db:"created_at"`
	UpdatedAt      time.Time    `db:"updated_at"`
	DeliverAt      sql.NullTime `db:"deliver_at"`
	Version        int64        `db:"version"`
}

const deliveryColumns = "id, notification_id, channel, state, address, reason, error, attempts, provider_id, fallback_of, resend_of, created_at, updated_at, deliver_at, version"

func (po deliveryPO) domain() notify.Delivery {
	return notify.Delivery{
		Root: writ.LoadRoot(po.ID, po.Version), NotificationID: po.NotificationID, Channel: notify.Channel(po.Channel), State: notify.DeliveryState(po.State),
		Address: po.Address, Reason: po.Reason, Error: po.Error, Attempts: po.Attempts, ProviderID: po.ProviderID,
		FallbackOf: po.FallbackOf, ResendOf: po.ResendOf, CreateTime: po.CreatedAt.UTC(), UpdateTime: po.UpdatedAt.UTC(),
		DeliverTime: utc(po.DeliverAt),
	}
}

func deliveryArgs(d *notify.Delivery) cask.Args {
	return cask.Args{
		"id": d.ID(), "version": d.Version(), "next": d.Next(), "notification": d.NotificationID, "channel": string(d.Channel), "state": string(d.State), "address": d.Address,
		"reason": d.Reason, "error": truncate(d.Error, 1000), "attempts": d.Attempts, "provider": d.ProviderID, "fallback_of": d.FallbackOf, "resend_of": d.ResendOf,
		"created": d.CreateTime, "updated": d.UpdateTime, "deliver_at": nullTime(d.DeliverTime),
	}
}

func (s *Store) deliveries(ctx context.Context, id string) ([]notify.Delivery, error) {
	pos, err := s.db.List[deliveryPO](ctx, "SELECT "+deliveryColumns+" FROM deliveries WHERE notification_id = @id ORDER BY created_at, id", cask.Args{"id": id})
	if err != nil {
		return nil, err
	}
	out := make([]notify.Delivery, len(pos))
	for i, po := range pos {
		out[i] = po.domain()
	}
	return out, nil
}

const insertDelivery = "INSERT INTO deliveries (" + deliveryColumns + `)
	VALUES (@id, @notification, @channel, @state, @address, @reason, @error, @attempts, @provider, @fallback_of, @resend_of, @created, @updated, @deliver_at, @next)`

// AddDeliveries stores new deliveries at version 1.
func (s *Store) AddDeliveries(ctx context.Context, ds ...*notify.Delivery) error {
	for _, d := range ds {
		if _, err := s.db.Exec(ctx, insertDelivery, deliveryArgs(d)); err != nil {
			return err
		}
		writ.Track(ctx, d)
	}
	return nil
}

// AddResend stores d, which sends the delivery d.ResendOf again, and
// reports whether it did: false when that was sent again before. Of two
// transactions that add one at once, the second waits for the first.
func (s *Store) AddResend(ctx context.Context, d *notify.Delivery) (bool, error) {
	result, err := s.db.Exec(ctx, insertDelivery+` ON CONFLICT (resend_of) WHERE resend_of <> '' DO NOTHING`, deliveryArgs(d))
	if err != nil {
		return false, err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	writ.Track(ctx, d)
	return true, nil
}

func (s *Store) Delivery(ctx context.Context, id string) (notify.Delivery, error) {
	po, err := s.db.Get[deliveryPO](ctx, "SELECT "+deliveryColumns+" FROM deliveries WHERE id = @id", cask.Args{"id": id})
	if errors.Is(err, cask.ErrNotFound) {
		return notify.Delivery{}, notify.ErrNotFound
	}
	return po.domain(), err
}

// SMSByProvider returns the text of app that the provider calls id and
// that waits for its report, or notify.ErrNotFound.
func (s *Store) SMSByProvider(ctx context.Context, app, id string) (notify.Delivery, error) {
	po, err := s.db.Get[deliveryPO](ctx, `
		SELECT d.`+strings.ReplaceAll(deliveryColumns, ", ", ", d.")+` FROM deliveries d JOIN notifications n ON n.id = d.notification_id
		WHERE d.provider_id = @provider AND d.channel = 'sms' AND d.state = 'sent' AND n.app_id = @app`,
		cask.Args{"provider": id, "app": app})
	if errors.Is(err, cask.ErrNotFound) {
		return notify.Delivery{}, notify.ErrNotFound
	}
	return po.domain(), err
}

// SentSMS returns up to limit texts of app that wait for their report and
// were sent since since, the oldest first, after the text at after unless
// it is zero.
func (s *Store) SentSMS(ctx context.Context, app string, since time.Time, after notifications.Cursor, limit int) ([]notify.Delivery, error) {
	query := `
		SELECT d.` + strings.ReplaceAll(deliveryColumns, ", ", ", d.") + ` FROM deliveries d JOIN notifications n ON n.id = d.notification_id
		WHERE d.provider_id <> '' AND d.channel = 'sms' AND d.state = 'sent' AND n.app_id = @app AND d.updated_at >= @since`
	args := cask.Args{"app": app, "since": since, "limit": limit}
	if after != (notifications.Cursor{}) {
		query += ` AND (d.updated_at, d.id) > (@after_time, @after_id)`
		args["after_time"], args["after_id"] = after.Time, after.ID
	}
	pos, err := s.db.List[deliveryPO](ctx, query+`
		ORDER BY d.updated_at, d.id LIMIT @limit`, args)
	if err != nil {
		return nil, err
	}
	out := make([]notify.Delivery, len(pos))
	for i, po := range pos {
		out[i] = po.domain()
	}
	return out, nil
}

// SaveDelivery updates a delivery where it still has the version it was
// loaded at, or returns writ.ErrConflict.
func (s *Store) SaveDelivery(ctx context.Context, d *notify.Delivery) error {
	result, err := s.db.Exec(ctx, `
		UPDATE deliveries SET state = @state, reason = @reason, error = @error, attempts = @attempts,
			provider_id = @provider, updated_at = @updated, deliver_at = @deliver_at, version = @next
		WHERE id = @id AND version = @version`, deliveryArgs(d))
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return orConflict(err, writ.Conflict("delivery", d.ID(), d.Version()))
	}
	writ.Track(ctx, d)
	return nil
}

type preferencesPO struct {
	Locale     string `db:"locale"`
	TimeZone   string `db:"time_zone"`
	QuietStart string `db:"quiet_start"`
	QuietEnd   string `db:"quiet_end"`
	OptOuts    []byte `db:"opt_outs"`
}

type optOutJSON struct {
	Category string `json:"category"`
	Channel  string `json:"channel,omitempty"`
}

func (s *Store) Preferences(ctx context.Context, app, user string) (notify.Preferences, error) {
	po, err := s.db.Get[preferencesPO](ctx, `
		SELECT locale, time_zone, quiet_start, quiet_end, opt_outs FROM preferences WHERE app_id = @app AND user_id = @user`,
		cask.Args{"app": app, "user": user})
	if errors.Is(err, cask.ErrNotFound) {
		return notify.Preferences{}, nil
	}
	if err != nil {
		return notify.Preferences{}, err
	}
	p := notify.Preferences{Locale: po.Locale, TimeZone: po.TimeZone, Quiet: notify.QuietHours{Start: po.QuietStart, End: po.QuietEnd}}
	var outs []optOutJSON
	if err := json.Unmarshal(po.OptOuts, &outs); err != nil {
		return p, err
	}
	for _, o := range outs {
		p.OptOuts = append(p.OptOuts, notify.OptOut{Category: o.Category, Channel: notify.Channel(o.Channel)})
	}
	return p, nil
}

func (s *Store) SavePreferences(ctx context.Context, app, user string, p notify.Preferences) error {
	outs := make([]optOutJSON, len(p.OptOuts))
	for i, o := range p.OptOuts {
		outs[i] = optOutJSON{Category: o.Category, Channel: string(o.Channel)}
	}
	encoded, err := json.Marshal(outs)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		INSERT INTO preferences (app_id, user_id, locale, time_zone, quiet_start, quiet_end, opt_outs, updated_at)
		VALUES (@app, @user, @locale, @zone, @start, @end, @outs::jsonb, now())
		ON CONFLICT (app_id, user_id) DO UPDATE SET locale = EXCLUDED.locale, time_zone = EXCLUDED.time_zone,
			quiet_start = EXCLUDED.quiet_start, quiet_end = EXCLUDED.quiet_end, opt_outs = EXCLUDED.opt_outs, updated_at = now()`,
		cask.Args{"app": app, "user": user, "locale": p.Locale, "zone": p.TimeZone, "start": p.Quiet.Start, "end": p.Quiet.End, "outs": string(encoded)})
	return err
}

type inboxPO struct {
	ID             string       `db:"id"`
	App            string       `db:"app_id"`
	UserID         string       `db:"user_id"`
	NotificationID string       `db:"notification_id"`
	Template       string       `db:"template"`
	Category       string       `db:"category"`
	Title          string       `db:"title"`
	Body           string       `db:"body"`
	Data           []byte       `db:"data"`
	CreatedAt      time.Time    `db:"created_at"`
	ReadAt         sql.NullTime `db:"read_at"`
	ExpiresAt      sql.NullTime `db:"expires_at"`
	ClosedAt       sql.NullTime `db:"closed_at"`
	Outcome        string       `db:"outcome"`
}

const inboxColumns = "id, app_id, user_id, notification_id, template, category, title, body, data, created_at, read_at, expires_at, closed_at, outcome"

func (po inboxPO) domain() (notify.InboxItem, error) {
	it := notify.InboxItem{
		ID: po.ID, App: po.App, UserID: po.UserID, NotificationID: po.NotificationID, Template: po.Template,
		Category: po.Category, Title: po.Title, Body: po.Body, CreateTime: po.CreatedAt.UTC(), ReadTime: utc(po.ReadAt),
		ExpireTime: utc(po.ExpiresAt), CloseTime: utc(po.ClosedAt), Outcome: notify.Outcome(po.Outcome),
	}
	return it, json.Unmarshal(po.Data, &it.Data)
}

func (s *Store) AddInboxItem(ctx context.Context, it notify.InboxItem) error {
	data, err := json.Marshal(nonNil(it.Data))
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		INSERT INTO inbox_items (`+inboxColumns+`)
		VALUES (@id, @app, @user, @notification, @template, @category, @title, @body, @data::jsonb, @created, NULL, @expires, NULL, '')
		ON CONFLICT (id) DO NOTHING`,
		cask.Args{
			"id": it.ID, "app": it.App, "user": it.UserID, "notification": it.NotificationID, "template": it.Template,
			"category": it.Category, "title": it.Title, "body": it.Body, "data": string(data), "created": it.CreateTime,
			"expires": nullTime(it.ExpireTime),
		})
	return err
}

func (s *Store) Inbox(ctx context.Context, app, user string, q notifications.InboxQuery) ([]notify.InboxItem, error) {
	query := "SELECT " + inboxColumns + " FROM inbox_items WHERE app_id = @app AND user_id = @user"
	args := cask.Args{"app": app, "user": user, "limit": q.Limit}
	if q.UnreadOnly {
		query += " AND read_at IS NULL"
	}
	if !q.Before.Time.IsZero() {
		query += " AND (created_at, id) < (@before, @before_id)"
		args["before"], args["before_id"] = q.Before.Time, q.Before.ID
	}
	pos, err := s.db.List[inboxPO](ctx, query+" ORDER BY created_at DESC, id DESC LIMIT @limit", args)
	if err != nil {
		return nil, err
	}
	out := make([]notify.InboxItem, len(pos))
	for i, po := range pos {
		if out[i], err = po.domain(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) UnreadCount(ctx context.Context, app, user string) (int64, error) {
	return s.db.Get[int64](ctx, "SELECT count(*) FROM inbox_items WHERE app_id = @app AND user_id = @user AND read_at IS NULL",
		cask.Args{"app": app, "user": user})
}

func (s *Store) MarkRead(ctx context.Context, app, user string, ids []string, at time.Time) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return s.db.List[string](ctx, `
		UPDATE inbox_items SET read_at = @at
		WHERE app_id = @app AND user_id = @user AND read_at IS NULL AND id IN (@ids)
		RETURNING id`, cask.Args{"app": app, "user": user, "ids": ids, "at": at})
}

func (s *Store) MarkAllRead(ctx context.Context, app, user string, before, at time.Time) (int64, error) {
	query := "UPDATE inbox_items SET read_at = @at WHERE app_id = @app AND user_id = @user AND read_at IS NULL"
	args := cask.Args{"app": app, "user": user, "at": at}
	if !before.IsZero() {
		query += " AND created_at <= @before"
		args["before"] = before
	}
	result, err := s.db.Exec(ctx, query, args)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (s *Store) Housekeep(ctx context.Context, notificationsBefore, readBefore time.Time) (int64, error) {
	var total int64
	for _, q := range []struct {
		query  string
		before time.Time
	}{
		// What asks for something without end is kept while it is open: its
		// inbox items are found by it, to be closed.
		{"DELETE FROM notifications WHERE created_at < @before AND NOT (thread <> '' AND expires_at IS NULL)", notificationsBefore},
		{"DELETE FROM closed_threads WHERE closed_at < @before", notificationsBefore},
		{`DELETE FROM inbox_items i WHERE read_at < @before AND NOT EXISTS (
			SELECT 1 FROM notifications n WHERE n.id = i.notification_id AND n.thread <> '' AND n.expires_at IS NULL)`, readBefore},
		{"DELETE FROM test_sends WHERE created_at < @before", notificationsBefore},
	} {
		r, err := s.db.Exec(ctx, q.query, cask.Args{"before": q.before})
		if err != nil {
			return total, err
		}
		n, _ := r.RowsAffected()
		total += n
	}
	return total, nil
}

// utc returns the time of t, zero for none.
func utc(t sql.NullTime) time.Time {
	if !t.Valid {
		return time.Time{}
	}
	return t.Time.UTC()
}

// nullTime returns t, NULL when it is zero.
func nullTime(t time.Time) sql.NullTime { return sql.NullTime{Time: t, Valid: !t.IsZero()} }

func nonNil[M ~map[K]V, K comparable, V any](m M) M {
	if m == nil {
		return M{}
	}
	return m
}

// truncate returns at most n bytes of s, without what PostgreSQL does not
// store as text: a server's odd answer must not fail the record of it.
func truncate(s string, n int) string {
	if len(s) > n {
		s = s[:n]
	}
	return strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", "")
}
