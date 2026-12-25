// Package reports turns the reports that users make in lark and murmur into
// notices to the people who operate those, and closes the notices once the
// reports are settled. It reads both from the service's JetStream stream.
//
// Operators sign in to the app of bell's console, which the consoles of the
// services share, and those with a role that settles reports are told: each of
// them once, whichever apps they operate. A report waits for them without end.
//
// A notice says in which app something was reported, as what, under which ID, and
// where to look at it. It never holds what was reported, or by whom, or who wrote
// it: that is on the service's page, which records who looks at it. Package
// operators lets through no value but these, since the mail server that bell's
// admins chose reads them too.
package reports

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	larkevent "github.com/luminyra/lark/event"
	murmurevent "github.com/luminyra/murmur/event"
	"github.com/luminyra/resil"
	"github.com/nats-io/nats.go/jetstream"
)

// The services whose reports are told of. Each begins the keys of its threads.
const (
	Lark   = "lark"
	Murmur = "murmur"
)

// Service accepts notifications and closes them, as *notifications.Service
// does.
type Service interface {
	Send(ctx context.Context, app string, d notifications.Draft) (notify.Notification, bool, error)
	CloseThread(ctx context.Context, c notifications.CloseThread) error
}

// Reviewers finds who holds a role, as ward knows: *ward.Client does.
type Reviewers interface {
	// RoleHolders returns the users who hold any of roles in app, and false when
	// bell may not ask ward about app.
	RoleHolders(ctx context.Context, app string, roles []string) ([]string, bool, error)
}

// Notices words the reports of one service as notifications.
type Notices struct {
	// Source is Lark or Murmur.
	Source    string
	Service   Service
	Reviewers Reviewers
	// Names returns what ward calls apps, by ID, without those it does not name.
	Names func(ctx context.Context, apps ...string) map[string]string
	// App is the app that operators sign in to, and Roles those of its roles
	// whose holders are told.
	App   string
	Roles []string
	// URL is the page of a report, for Link. Empty is none.
	URL string
	// Serves reports whether bell serves an app.
	Serves func(app string) bool
	Logger *slog.Logger
}

// report is what somebody reported: in lark a report, in murmur the case of
// all open reports of one post or comment.
type report struct {
	app, id, kind string
	template      templates.Template
}

// thread names what waits for an operator. It never comes back once it is
// settled, so its events may come in any order: one time does for them all.
func thread(source, id string) notify.Thread {
	return notify.Thread{Key: source + ":" + id, Time: time.Unix(0, 0).UTC()}
}

// Handle handles an event of the service. One of another type is dropped.
func (n *Notices) Handle(ctx context.Context, id string, body []byte) error {
	if n.Source == Lark {
		return n.lark(ctx, id, body)
	}
	return n.murmur(ctx, id, body)
}

func (n *Notices) lark(ctx context.Context, id string, body []byte) error {
	t, err := larkevent.TypeOf(body)
	if err != nil || t != larkevent.ReportCreated && t != larkevent.ReportSettled {
		return err
	}
	m, err := larkevent.Decode[larkevent.ReportData](id, body)
	if err != nil {
		return err
	}
	d := m.Data
	report := report{app: d.AppID, kind: d.Kind, template: templates.LarkReport}
	if d.ReportID != 0 {
		report.id = strconv.FormatInt(d.ReportID, 10)
	}
	if t == larkevent.ReportCreated {
		return n.opened(ctx, id, report)
	}
	outcome := notify.Upheld
	if d.Outcome == larkevent.Dismissed {
		outcome = notify.Dismissed
	}
	return n.settled(ctx, id, report, outcome)
}

func (n *Notices) murmur(ctx context.Context, id string, body []byte) error {
	t, err := murmurevent.TypeOf(body)
	if err != nil {
		return err
	}
	switch t {
	case murmurevent.ReportCreated:
		m, err := murmurevent.Decode[murmurevent.ReportData](id, body)
		if err != nil {
			return err
		}
		d := m.Data
		template := templates.MurmurPostReport
		if d.CommentID != "" {
			template = templates.MurmurCommentReport
		}
		return n.opened(ctx, id, report{app: d.AppID, id: d.CaseID, kind: d.Kind, template: template})
	case murmurevent.ReportSettled:
		m, err := murmurevent.Decode[murmurevent.SettledData](id, body)
		if err != nil {
			return err
		}
		outcome := notify.Upheld
		switch m.Data.Resolution {
		case murmurevent.Dismissed:
			outcome = notify.Dismissed
		case murmurevent.UserDeleted:
			outcome = notify.Canceled
		}
		return n.settled(ctx, id, report{app: m.Data.AppID, id: m.Data.CaseID}, outcome)
	}
	return nil
}

// opened tells those who may settle r. While there is nobody to tell, or no way
// to find out who, the event comes again: the report waits too.
func (n *Notices) opened(ctx context.Context, event string, r report) error {
	log := n.log(event, r)
	if r.app == "" || r.id == "" {
		log.WarnContext(ctx, "report dropped: no app or ID")
		return nil
	}
	if !n.Serves(n.App) {
		return n.wait(ctx, log, "bell does not serve the console's app; add it in bell's console", nil)
	}
	users, known, err := n.Reviewers.RoleHolders(ctx, n.App, n.Roles)
	switch {
	case errors.Is(err, notifications.ErrWardKey):
		return n.wait(ctx, log, "ward refuses the key of the console's app, or it cannot be used; set another in bell's console", err)
	case err != nil:
		return n.wait(ctx, log, "ward does not say who may settle it", err)
	case !known:
		return n.wait(ctx, log, "the console's app has no ward key to find out who may settle it; set one in bell's console", nil)
	case len(users) == 0:
		return n.wait(ctx, log, "nobody has a role that settles it", nil)
	}
	data := map[string]string{"app": cmp.Or(n.Names(ctx, r.app)[r.app], r.app), "kind": r.kind, "report": r.id, "url": Link(n.URL, r.app, r.id)}
	for _, user := range users {
		_, _, err := n.Service.Send(ctx, n.App, notifications.Draft{
			// One for all reports of the same thing: the key is of what waits,
			// not of the event.
			Recipient: notify.Recipient{UserID: user}, Template: r.template.Name, Thread: thread(n.Source, r.id), Data: data,
			IdempotencyKey: n.Source + ":" + r.id + ":" + user,
		})
		switch {
		case notify.Moot(err):
			log.DebugContext(ctx, "report dropped", slog.Any("error", err))
		case errors.Is(err, notify.ErrInvalid), errors.Is(err, notify.ErrUnknownTemplate):
			log.WarnContext(ctx, "report dropped", slog.Any("error", err))
		case err != nil:
			return err
		}
	}
	return nil
}

// wait has the event delivered again, without end: what matches ErrRejected
// does not count towards maxAttempts.
func (n *Notices) wait(ctx context.Context, log *slog.Logger, why string, err error) error {
	log.WarnContext(ctx, "a report waits: "+why, slog.Any("error", err))
	if err == nil {
		err = errors.New(why)
	}
	return fmt.Errorf("%w: %w", resil.ErrRejected, err)
}

// settled closes what operators were told of r.
func (n *Notices) settled(ctx context.Context, event string, r report, o notify.Outcome) error {
	if r.id == "" {
		n.log(event, r).WarnContext(ctx, "settled report dropped: no ID")
		return nil
	}
	return n.Service.CloseThread(ctx, notifications.CloseThread{
		App: n.App, Thread: thread(n.Source, r.id), Outcome: o, Words: func(o notify.Outcome) string { return Todo(n.Source, o) },
	})
}

func (n *Notices) log(event string, r report) *slog.Logger {
	return cmp.Or(n.Logger, slog.Default()).With(slog.String("event", event), slog.String("source", n.Source), slog.String("app", r.app), slog.String("report", r.id))
}

// Todo names the template that words an inbox item of source once it is settled.
func Todo(source string, o notify.Outcome) string {
	words := map[notify.Outcome]templates.Template{notify.Dismissed: templates.LarkTodoDismissed, notify.Withdrawn: templates.LarkTodoWithdrawn}
	other := templates.LarkTodoUpheld
	if source == Murmur {
		words = map[notify.Outcome]templates.Template{
			notify.Dismissed: templates.MurmurTodoDismissed, notify.Withdrawn: templates.MurmurTodoWithdrawn, notify.Canceled: templates.MurmurTodoCanceled,
		}
		other = templates.MurmurTodoUpheld
	}
	if t, ok := words[o]; ok {
		return t.Name
	}
	return other.Name
}

// Link returns page with the IDs of an app and a report in the place of {app}
// and {report}.
func Link(page, app, id string) string {
	return strings.NewReplacer("{app}", url.PathEscape(app), "{report}", url.PathEscape(id)).Replace(page)
}

// Config is where the service publishes its events.
type Config struct {
	// Stream is the service's events.stream and SubjectPrefix its
	// events.subject_prefix.
	Stream, SubjectPrefix string
	// Group is the durable consumer that bell's replicas share.
	Group string
	// Concurrency is how many events are handled at once.
	Concurrency int
	// Middleware wraps the handling of each event, outermost first.
	Middleware []dove.Middleware
}

// maxAttempts bounds the tries of an event that bell cannot handle, a second
// apart at first and then up to five minutes, which is about eight hours.
const maxAttempts = 100

// NewConsumer returns the consumer of the reports of n.Source, of every app,
// once across bell's replicas. It takes no other event of the service. It
// subscribes once there is a connection and the stream, which the service
// creates.
func NewConsumer(js jetstream.JetStream, cfg Config, n *Notices, log *slog.Logger) (*dove.Consumer, error) {
	c, err := dovenats.NewConsumer(dovenats.Config{JS: js, Stream: cfg.Stream},
		dovenats.Subscription{Topic: cfg.SubjectPrefix + ".*.report.*", Group: cfg.Group},
		dove.EventHandler(n.Handle, larkevent.ErrMalformed), dove.ConsumerConfig{
			Concurrency: cmp.Or(cfg.Concurrency, 2), MaxAttempts: maxAttempts, Middleware: cfg.Middleware, Logger: log.With(slog.String("source", n.Source+" events")),
		})
	if err != nil {
		return nil, fmt.Errorf("%s events: %w", n.Source, err)
	}
	return c, nil
}
