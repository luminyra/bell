package persistence

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/luminyra/bell/internal/application/console"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/cask"
)

var _ console.Store = (*Store)(nil)

// Search lists notifications with their deliveries, the newest first.
func (s *Store) Search(ctx context.Context, q console.Search) ([]notify.Notification, error) {
	var where []string
	args := cask.Args{"limit": q.Limit}
	filter := func(clause, name string, value any) {
		where = append(where, clause)
		args[name] = value
	}
	if q.App != "" {
		filter("n.app_id = @app", "app", q.App)
	}
	if q.Recipient != "" {
		// A UNION, so that each part uses its own index. A chat ID is found
		// as the address of the delivery to it.
		filter(`n.id IN (
			SELECT id FROM notifications WHERE user_id = @recipient AND user_id <> ''
			UNION SELECT id FROM notifications WHERE lower(email) = lower(@recipient) AND email <> ''
			UNION SELECT id FROM notifications WHERE phone = @recipient AND phone <> ''
			UNION SELECT notification_id FROM deliveries WHERE lower(address) = lower(@recipient) AND address <> '')`, "recipient", q.Recipient)
	}
	if q.Template != "" {
		filter("n.template = @template", "template", q.Template)
	}
	if q.State != "" {
		filter("n.state = @state", "state", string(q.State))
	}
	if q.Channel != "" || q.DeliveryState != "" {
		filter(`EXISTS (SELECT 1 FROM deliveries d WHERE d.notification_id = n.id
			AND (@channel = '' OR d.channel = @channel) AND (@delivery = '' OR d.state = @delivery))`, "channel", string(q.Channel))
		args["delivery"] = string(q.DeliveryState)
	}
	if !q.Since.IsZero() {
		filter("n.created_at >= @since", "since", q.Since)
	}
	if !q.Until.IsZero() {
		filter("n.created_at < @until", "until", q.Until)
	}
	if !q.Before.Time.IsZero() {
		filter("(n.created_at, n.id) < (@before, @before_id)", "before", q.Before.Time)
		args["before_id"] = q.Before.ID
	}
	query := "SELECT n." + strings.ReplaceAll(notificationColumns, ", ", ", n.") + " FROM notifications n"
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	pos, err := s.db.List[notificationPO](ctx, query+" ORDER BY n.created_at DESC, n.id DESC LIMIT @limit", args)
	if err != nil || len(pos) == 0 {
		return nil, err
	}
	out, ids, index := make([]notify.Notification, len(pos)), make([]string, len(pos)), map[string]int{}
	for i, po := range pos {
		if out[i], err = po.domain(); err != nil {
			return nil, err
		}
		ids[i], index[po.ID] = po.ID, i
	}
	ds, err := s.db.List[deliveryPO](ctx, "SELECT "+deliveryColumns+" FROM deliveries WHERE notification_id IN (@ids) ORDER BY created_at, id", cask.Args{"ids": ids})
	if err != nil {
		return nil, err
	}
	for _, po := range ds {
		n := &out[index[po.NotificationID]]
		n.Deliveries = append(n.Deliveries, po.domain())
	}
	return out, nil
}

type statsPO struct {
	Channel     string         `db:"channel"`
	Sent        int64          `db:"sent"`
	Failed      int64          `db:"failed"`
	Pending     int64          `db:"pending"`
	NotSent     int64          `db:"not_sent"`
	LastSent    sql.NullTime   `db:"last_sent"`
	LastFailed  sql.NullTime   `db:"last_failed"`
	LastFailure sql.NullString `db:"last_failure"`
	LastError   sql.NullString `db:"last_error"`
	LastAddress sql.NullString `db:"last_address"`
}

// Stats counts the deliveries created since since by channel, of app unless
// it is empty.
func (s *Store) Stats(ctx context.Context, app string, since time.Time) (map[notify.Channel]console.Stats, error) {
	pos, err := s.db.List[statsPO](ctx, `
		SELECT d.channel,
			count(*) FILTER (WHERE d.state IN ('sent', 'delivered')) AS sent,
			count(*) FILTER (WHERE d.state = 'failed') AS failed,
			count(*) FILTER (WHERE d.state = 'pending') AS pending,
			count(*) FILTER (WHERE d.state IN ('skipped', 'throttled', 'expired')) AS not_sent,
			max(d.updated_at) FILTER (WHERE d.state IN ('sent', 'delivered')) AS last_sent,
			max(d.updated_at) FILTER (WHERE d.state = 'failed') AS last_failed,
			(array_agg(d.reason ORDER BY d.updated_at DESC) FILTER (WHERE d.state = 'failed'))[1] AS last_failure,
			(array_agg(d.error ORDER BY d.updated_at DESC) FILTER (WHERE d.state = 'failed'))[1] AS last_error,
			(array_agg(d.address ORDER BY d.updated_at DESC) FILTER (WHERE d.state = 'failed'))[1] AS last_address
		FROM deliveries d JOIN notifications n ON n.id = d.notification_id
		WHERE d.created_at >= @since AND (@app = '' OR n.app_id = @app)
		GROUP BY d.channel`, cask.Args{"app": app, "since": since})
	if err != nil {
		return nil, err
	}
	out := map[notify.Channel]console.Stats{}
	for _, po := range pos {
		out[notify.Channel(po.Channel)] = console.Stats{
			Sent: po.Sent, Failed: po.Failed, Pending: po.Pending, NotSent: po.NotSent,
			LastSent: moment(po.LastSent), LastFailed: moment(po.LastFailed), LastFailure: po.LastFailure.String,
			LastError: po.LastError.String, LastAddress: po.LastAddress.String,
		}
	}
	return out, nil
}

func moment(t sql.NullTime) time.Time {
	if !t.Valid {
		return time.Time{}
	}
	return t.Time.UTC()
}

type failurePO struct {
	App     string `db:"app_id"`
	Channel string `db:"channel"`
	Reason  string `db:"reason"`
	Count   int64  `db:"count"`
}

// Failures counts what failed since since, the most frequent first.
func (s *Store) Failures(ctx context.Context, app string, since time.Time, limit int) ([]console.Failure, error) {
	pos, err := s.db.List[failurePO](ctx, `
		SELECT n.app_id, d.channel, d.reason, count(*) AS count
		FROM deliveries d JOIN notifications n ON n.id = d.notification_id
		WHERE d.state = 'failed' AND d.created_at >= @since AND (@app = '' OR n.app_id = @app)
		GROUP BY n.app_id, d.channel, d.reason
		ORDER BY count(*) DESC, n.app_id, d.channel, d.reason LIMIT @limit`, cask.Args{"app": app, "since": since, "limit": limit})
	if err != nil {
		return nil, err
	}
	out := make([]console.Failure, len(pos))
	for i, po := range pos {
		out[i] = console.Failure{App: po.App, Channel: notify.Channel(po.Channel), Reason: po.Reason, Count: po.Count}
	}
	return out, nil
}

type unplannedPO struct {
	Accepted int64 `db:"accepted"`
	Failed   int64 `db:"failed"`
}

// Unplanned counts the notifications created since since that wait to be
// planned, and those whose planning failed.
func (s *Store) Unplanned(ctx context.Context, app string, since time.Time) (accepted, failed int64, err error) {
	po, err := s.db.Get[unplannedPO](ctx, `
		SELECT count(*) FILTER (WHERE state = 'accepted') AS accepted, count(*) FILTER (WHERE state = 'failed') AS failed
		FROM notifications WHERE created_at >= @since AND (@app = '' OR app_id = @app)`, cask.Args{"app": app, "since": since})
	return po.Accepted, po.Failed, err
}

type testPO struct {
	App        string    `db:"app_id"`
	RequestID  string    `db:"request_id"`
	Digest     string    `db:"digest"`
	State      string    `db:"state"`
	Error      string    `db:"error"`
	ProviderID string    `db:"provider_id"`
	CreatedAt  time.Time `db:"created_at"`
}

// ClaimTest stores a new test, or returns the earlier one of its app and
// request ID with true. Of two transactions that claim one at once, the
// second waits for the first.
func (s *Store) ClaimTest(ctx context.Context, t console.TestRecord) (console.TestRecord, bool, error) {
	result, err := s.db.Exec(ctx, `
		INSERT INTO test_sends (app_id, request_id, digest, state, created_at) VALUES (@app, @request, @digest, @state, @created)
		ON CONFLICT (app_id, request_id) DO NOTHING`,
		cask.Args{"app": t.App, "request": t.RequestID, "digest": t.Digest, "state": string(t.State), "created": t.CreateTime})
	if err != nil {
		return t, false, err
	}
	if n, err := result.RowsAffected(); err != nil || n == 1 {
		return t, false, err
	}
	po, err := s.db.Get[testPO](ctx, `
		SELECT app_id, request_id, digest, state, error, provider_id, created_at FROM test_sends
		WHERE app_id = @app AND request_id = @request`, cask.Args{"app": t.App, "request": t.RequestID})
	return console.TestRecord{
		App: po.App, RequestID: po.RequestID, Digest: po.Digest, State: console.TestState(po.State), Error: po.Error,
		ProviderID: po.ProviderID, CreateTime: po.CreatedAt.UTC(),
	}, true, err
}

// FinishTest records the outcome of a test.
func (s *Store) FinishTest(ctx context.Context, t console.TestRecord) error {
	_, err := s.db.Exec(ctx, `
		UPDATE test_sends SET state = @state, error = @error, provider_id = @provider WHERE app_id = @app AND request_id = @request`,
		cask.Args{"app": t.App, "request": t.RequestID, "state": string(t.State), "error": truncate(t.Error, 1000), "provider": t.ProviderID})
	return err
}
