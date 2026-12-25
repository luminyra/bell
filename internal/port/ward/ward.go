// Package ward receives the events of ward, the platform's identity service,
// about users and machines that it deleted, by its signed webhooks or from
// its JetStream stream, and has bell delete what it keeps of them.
package ward

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/ward/event"
	wardsdk "github.com/luminyra/ward/sdk"
	"github.com/nats-io/nats.go/jetstream"
)

// Eraser deletes what bell keeps of a user, as *notifications.Service does.
type Eraser interface {
	DeleteUser(ctx context.Context, u notifications.DeletedUser) error
}

// Deletions act on the users and machines that ward deleted. One that is gone
// never comes back, so neither a repeated event nor the order matters. Ward
// sends one for each app.
func Deletions(e Eraser) wardsdk.Events {
	return wardsdk.Events{
		User: func(ctx context.Context, m event.Message[event.UserData]) error {
			if m.Type != event.UserDeleted {
				return nil
			}
			u := notifications.DeletedUser{App: m.Data.AppID, ID: m.Data.UserID, Time: m.Timestamp}
			// An address that nobody verified may be someone else's.
			if m.Data.User.EmailVerified {
				u.Email = m.Data.User.Email
			}
			if m.Data.User.PhoneVerified {
				u.Phone = m.Data.User.Phone
			}
			return e.DeleteUser(ctx, u)
		},
		Machine: func(ctx context.Context, m event.Message[event.MachineData]) error {
			if m.Type != event.MachineDeleted {
				return nil
			}
			return e.DeleteUser(ctx, notifications.DeletedUser{App: m.Data.AppID, ID: m.Data.UserID, Time: m.Timestamp})
		},
	}
}

// Config is where ward publishes its events.
type Config struct {
	// Stream is ward's nats.stream and SubjectPrefix its nats.subject_prefix.
	Stream, SubjectPrefix string
	// Group is the durable consumer that bell's replicas share.
	Group string
	// Middleware wraps the handling of each event, outermost first.
	Middleware []dove.Middleware
}

// NewConsumer returns the consumer of ward's events of deletions, through one
// durable that all replicas share. It subscribes once there is a connection
// and a stream. An event is never given up while its handling fails, such as
// through an outage of the database: a lost one would leave what bell keeps
// of a deleted user. One that is no event is dropped.
func NewConsumer(js jetstream.JetStream, cfg Config, e Eraser, log *slog.Logger) (*dove.Consumer, error) {
	c, err := dovenats.NewConsumer(dovenats.Config{JS: js, Stream: cfg.Stream},
		dovenats.Subscription{Topic: event.Filter(cfg.SubjectPrefix, "", "*.deleted"), Group: cfg.Group},
		Deletions(e).Dove(), dove.ConsumerConfig{
			Concurrency: 2, HandlerTimeout: 5 * time.Minute, Middleware: cfg.Middleware, Logger: log.With(slog.String("source", "ward events")),
		})
	if err != nil {
		return nil, fmt.Errorf("ward events: %w", err)
	}
	return c, nil
}
