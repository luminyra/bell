// Package coffer turns the events of coffer, the platform's broker of
// credentials, into notices: to those who may approve an invocation that
// waits for it, and of the outcome to the person whose agent asked. It reads
// them from coffer's JetStream stream.
//
// A notice says which action with which credential, by their names, and
// until when, with a link to coffer. It never holds a secret, a token, a
// parameter of the action, or who else is involved: coffer's events hold
// none of the first three, and the rest is on coffer's page, for those who
// may see it.
package coffer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/coffer/event"
	coffersdk "github.com/luminyra/coffer/sdk/go"
	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/resil"
	"github.com/nats-io/nats.go/jetstream"
)

// Service accepts notifications and closes them, as *notifications.Service
// does.
type Service interface {
	Send(ctx context.Context, app string, d notifications.Draft) (notify.Notification, bool, error)
	CloseThread(ctx context.Context, c notifications.CloseThread) error
}

// Approvers finds who may decide, as ward knows: *ward.Client does.
type Approvers interface {
	// CredentialAdmins returns the users of app who manage the credentials
	// of an organization, and false when bell may not ask ward about app.
	CredentialAdmins(ctx context.Context, app, organization string) ([]string, bool, error)
}

// Notices words coffer's events as notifications.
type Notices struct {
	Service   Service
	Approvers Approvers
	// Serves reports whether bell serves an app; events of others are dropped.
	Serves func(app string) bool
	// Now is the clock. Nil means time.Now.
	Now    func() time.Time
	Logger *slog.Logger
}

type message = event.Message[event.ApprovalData]

// Handlers returns the handlers of coffer's events. The events of one
// invocation may come in any order, and more than once.
func (n *Notices) Handlers() coffersdk.Events {
	return coffersdk.Events{
		ApprovalRequested: n.served(n.requested),
		ApprovalApproved: n.served(func(ctx context.Context, log *slog.Logger, m message) error {
			return n.decided(ctx, log, m, notify.Approved, templates.CofferApproved)
		}),
		ApprovalDenied: n.served(func(ctx context.Context, log *slog.Logger, m message) error {
			return n.decided(ctx, log, m, notify.Denied, templates.CofferDenied)
		}),
		ApprovalExpired: n.served(func(ctx context.Context, log *slog.Logger, m message) error {
			if m.Data.DeciderID != "" {
				// Somebody had approved, and the caller did not come back: the
				// decision was made, whichever event comes first.
				return n.decided(ctx, log, m, notify.Approved, templates.CofferUnused)
			}
			return n.decided(ctx, log, m, notify.Lapsed, templates.CofferExpired)
		}),
		ApprovalCanceled: n.served(n.canceled),
	}
}

// served drops the events of apps that bell does not serve and those that
// lack what every one has.
func (n *Notices) served(handle func(context.Context, *slog.Logger, message) error) func(context.Context, message) error {
	return func(ctx context.Context, m message) error {
		d := m.Data
		log := n.logger().With(slog.String("event", m.ID), slog.String("type", string(m.Type)), slog.String("app", d.AppID))
		switch {
		case !n.Serves(d.AppID):
			log.DebugContext(ctx, "coffer event dropped: bell does not serve the app")
			return nil
		case m.ID == "" || d.InvocationID == "" || d.RequestTime.IsZero():
			log.WarnContext(ctx, "coffer event dropped: no ID, invocation or request time")
			return nil
		}
		return handle(ctx, log, m)
	}
}

// requested asks those who may decide. A request that replaces an earlier
// one of the same invocation closes what that one asked for.
func (n *Notices) requested(ctx context.Context, log *slog.Logger, m message) error {
	round := thread(m.Data)
	earlier := notify.Thread{Key: round.Key, Time: round.Round().Time.Add(-time.Microsecond)}
	if err := n.close(ctx, m.Data.AppID, earlier, notify.Superseded); err != nil {
		return err
	}
	if !m.Data.ExpireTime.After(n.now()) {
		log.InfoContext(ctx, "coffer event dropped: the request expired before it came")
		return nil
	}
	approvers, err := n.approvers(ctx, log, m.Data)
	if err != nil {
		return err
	}
	if len(approvers) == 0 {
		log.WarnContext(ctx, "coffer event dropped: nobody to ask", slog.String("organization", m.Data.OrganizationID))
	}
	for _, user := range approvers {
		if err := n.send(ctx, log, m, user, templates.CofferRequested, round); err != nil {
			return err
		}
	}
	return nil
}

// approvers returns whom to ask. The event names only the grantor, whose
// grant lets the caller ask; coffer lets every credential manager of the
// organization decide, so ward is asked for them, and its answer is all that
// counts: a grantor who is none of them may not see what is asked. Only when
// ward cannot be asked is it the grantor. A credential of a person's own is
// theirs to decide about, and they are the grantor.
func (n *Notices) approvers(ctx context.Context, log *slog.Logger, d event.ApprovalData) ([]string, error) {
	if d.OrganizationID != "" {
		admins, known, err := n.Approvers.CredentialAdmins(ctx, d.AppID, d.OrganizationID)
		switch {
		case errors.Is(err, notifications.ErrUnanswered), errors.Is(err, notifications.ErrWardKey):
			// It comes again until the request expires: what matches
			// ErrRejected does not count towards maxAttempts.
			log.WarnContext(ctx, "coffer event waits: ward does not say who may approve", slog.Any("error", err))
			return nil, fmt.Errorf("who may approve: %w: %w", resil.ErrRejected, err)
		case err != nil:
			return nil, fmt.Errorf("who may approve: %w", err)
		case known:
			return admins, nil
		}
		log.DebugContext(ctx, "the app has no secret_key to ask ward with; only the grantor is asked")
	}
	if d.GrantorID == "" {
		return nil, nil
	}
	return []string{d.GrantorID}, nil
}

// decided closes what those who could decide were asked, and tells whom the
// request was for.
func (n *Notices) decided(ctx context.Context, log *slog.Logger, m message, outcome notify.Outcome, t templates.Template) error {
	if err := n.close(ctx, m.Data.AppID, thread(m.Data), outcome); err != nil {
		return err
	}
	user := asker(m.Data)
	if user == "" || user == m.Data.DeciderID && m.Type != event.ApprovalExpired {
		return nil // nobody to tell, or they did it themselves.
	}
	return n.send(ctx, log, m, user, t, notify.Thread{})
}

// canceled closes what those who could decide were asked. The request went
// with whom it was for, so there is nobody to tell.
func (n *Notices) canceled(ctx context.Context, _ *slog.Logger, m message) error {
	outcome := notify.Canceled
	if m.Data.DeciderID != "" {
		outcome = notify.Approved // whichever event comes first.
	}
	return n.close(ctx, m.Data.AppID, thread(m.Data), outcome)
}

// asker returns the person whom a request is for: the owner of the machine
// that asked, or the account that did. A machine that an organization owns
// has nobody.
func asker(d event.ApprovalData) string {
	if d.OwnerID == "" && !strings.HasPrefix(d.UserID, "machine_") {
		return d.UserID
	}
	return d.OwnerID
}

// thread names one round of asking for approval of an invocation.
func thread(d event.ApprovalData) notify.Thread {
	return notify.Thread{Key: "coffer:" + d.InvocationID, Time: d.RequestTime}
}

// Todo names the template that words an inbox item once it is settled.
func Todo(o notify.Outcome) string {
	switch o {
	case notify.Approved:
		return templates.CofferTodoApproved.Name
	case notify.Denied:
		return templates.CofferTodoDenied.Name
	case notify.Superseded:
		return templates.CofferTodoSuperseded.Name
	case notify.Canceled:
		return templates.CofferTodoCanceled.Name
	case notify.Withdrawn:
		return templates.CofferTodoWithdrawn.Name
	}
	return templates.CofferTodoExpired.Name
}

func (n *Notices) close(ctx context.Context, app string, t notify.Thread, o notify.Outcome) error {
	return n.Service.CloseThread(ctx, notifications.CloseThread{App: app, Thread: t, Outcome: o, Words: Todo})
}

// outcomeLifetime is for how long bell tries to tell of an outcome, such as
// while ward does not answer.
const outcomeLifetime = 24 * time.Hour

// send accepts the notification of one event to one user, once. What can
// never be sent is dropped; other failures are returned, to have the event
// delivered again.
func (n *Notices) send(ctx context.Context, log *slog.Logger, m message, user string, t templates.Template, round notify.Thread) error {
	d := m.Data
	draft := notifications.Draft{
		Recipient: notify.Recipient{UserID: user}, Template: t.Name, IdempotencyKey: "coffer:" + m.ID + ":" + user, Thread: round,
		Data: map[string]string{
			"action": d.Action, "effect": d.Effect, "credential": d.CredentialName, "expires": Time(d.ExpireTime), "url": d.URL,
			"invocation": d.InvocationID,
		},
	}
	if round.Key != "" {
		draft.ExpireTime, draft.Organization = d.ExpireTime, d.OrganizationID
	} else {
		draft.ExpireTime = n.now().Add(outcomeLifetime)
	}
	_, _, err := n.Service.Send(ctx, d.AppID, draft)
	switch {
	case notify.Moot(err):
		log.DebugContext(ctx, "coffer event dropped", slog.Any("error", err))
		return nil
	case errors.Is(err, notify.ErrInvalid), errors.Is(err, notify.ErrUnknownTemplate):
		log.WarnContext(ctx, "coffer event dropped", slog.Any("error", err))
		return nil
	}
	return err
}

// Time writes t to the minute in UTC, such as 2026-12-31 08:05 UTC, or "" for
// the zero time.
func Time(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02 15:04 UTC")
}

func (n *Notices) now() time.Time {
	if n.Now != nil {
		return n.Now()
	}
	return time.Now()
}

func (n *Notices) logger() *slog.Logger { return cmp.Or(n.Logger, slog.Default()) }

// Config is where coffer publishes its events.
type Config struct {
	// Stream is coffer's events.stream and SubjectPrefix its
	// events.subject_prefix.
	Stream, SubjectPrefix string
	// Group is the durable consumer that bell's replicas share.
	Group string
	// Concurrency is how many events are handled at once.
	Concurrency int
	// Middleware wraps the handling of each event, outermost first.
	Middleware []dove.Middleware
}

// maxAttempts bounds the tries of an event that bell cannot handle, a second apart at first and then
// up to five minutes, which is about eight hours: a request has expired by
// then.
const maxAttempts = 100

// NewConsumer returns the consumer of coffer's events, once across bell's
// replicas. It subscribes once there is a connection and coffer's stream,
// which coffer creates when it first publishes.
func NewConsumer(js jetstream.JetStream, cfg Config, n *Notices, log *slog.Logger) (*dove.Consumer, error) {
	c, err := dovenats.NewConsumer(dovenats.Config{JS: js, Stream: cfg.Stream},
		dovenats.Subscription{Topic: coffersdk.Subjects(cfg.SubjectPrefix, ""), Group: cfg.Group},
		n.Handlers().Dove(), dove.ConsumerConfig{
			Concurrency: cmp.Or(cfg.Concurrency, 4), MaxAttempts: maxAttempts, Middleware: cfg.Middleware, Logger: log.With(slog.String("source", "coffer events")),
		})
	if err != nil {
		return nil, fmt.Errorf("coffer events: %w", err)
	}
	return c, nil
}
