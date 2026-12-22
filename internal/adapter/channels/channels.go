// Package channels sends notifications on each channel but the inbox: mail
// over SMTP with dove/smtp, texts through an SMS provider, push
// notifications with beam to the devices ward knows of, messages through the
// chat platforms, and webhooks queued in hail.
package channels

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/luminyra/beam"
	"github.com/luminyra/bell/internal/adapter/chat"
	"github.com/luminyra/bell/internal/adapter/sms"
	"github.com/luminyra/bell/internal/adapter/ward"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/dove"
	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/hail"
	"github.com/luminyra/resil"
)

// Mailer sends a mail message, as *smtp.Publisher does.
type Mailer interface {
	Publish(ctx context.Context, msgs ...dove.Message) error
}

// PushSender sends to devices, as *beam.Router does.
type PushSender interface {
	Send(ctx context.Context, n beam.Notification, targets ...beam.Target) beam.Results
}

// Devices finds and forgets users' push tokens, as *ward.Client does.
type Devices interface {
	PushTargets(ctx context.Context, app, user string) ([]ward.Target, error)
	Unregister(ctx context.Context, app, provider, token string) error
}

// Enqueuer queues webhooks in the transaction of the context, as *hail.Queue
// does when given no transaction.
type Enqueuer interface {
	Enqueue(ctx context.Context, tx *sql.Tx, events ...hail.Event) error
}

// App is an app's providers. Each is optional.
type App struct {
	Mailer Mailer
	SMS    sms.Sender
	Push   PushSender
	// PushTTL is how long push services keep a notification for an offline
	// device. Zero is a day.
	PushTTL time.Duration
	// Chats send on the chat channels.
	Chats map[notify.Channel]chat.Sender
}

// Senders implements notifications.Senders.
type Senders struct {
	Apps    map[string]App
	Devices Devices
	Queue   Enqueuer
	Logger  *slog.Logger
}

var _ notifications.Senders = (*Senders)(nil)

var errNotConfigured = fmt.Errorf("%w: the channel is not configured", notifications.ErrRefused)

// Email sends c as a plain-text mail to to. A mail the server refuses for
// good is refused.
func (s *Senders) Email(ctx context.Context, app, to string, c templates.Content, id string) error {
	mailer := s.Apps[app].Mailer
	if mailer == nil {
		return errNotConfigured
	}
	msg, err := smtp.Message("bell.email", smtp.Mail{To: to, Subject: c.Subject, Text: c.Text, HTML: c.HTML})
	if err != nil {
		return fmt.Errorf("%w: %w", notifications.ErrRefused, err)
	}
	msg.ID = id
	if err := mailer.Publish(ctx, msg); err != nil {
		if resil.IsStop(err) {
			return fmt.Errorf("%w: %w", notifications.ErrRefused, err)
		}
		return err
	}
	return nil
}

// SMS sends m through the app's provider.
func (s *Senders) SMS(ctx context.Context, app string, m notifications.SMSMessage) (string, error) {
	sender := s.Apps[app].SMS
	if sender == nil {
		return "", errNotConfigured
	}
	id, err := sender.Send(ctx, m)
	if errors.Is(err, sms.ErrRefused) {
		return "", fmt.Errorf("%w: %w", notifications.ErrRefused, err)
	}
	return id, err
}

// Chat sends m on c, one of the chat channels.
func (s *Senders) Chat(ctx context.Context, app string, c notify.Channel, m notifications.ChatMessage) (string, error) {
	sender := s.Apps[app].Chats[c]
	if sender == nil {
		return "", errNotConfigured
	}
	id, err := sender.Send(ctx, m)
	if errors.Is(err, chat.ErrRefused) {
		return "", fmt.Errorf("%w: %w", notifications.ErrRefused, err)
	}
	return id, err
}

// Push sends c to the devices of user's open sessions. It succeeds when one
// device takes it. Tokens that a push service no longer takes are reported
// to ward; when only those remain, the user has no devices. When no device
// took it and some may later, it fails to be tried again.
func (s *Senders) Push(ctx context.Context, app, user string, c templates.Content, n notify.Notification) error {
	a := s.Apps[app]
	if a.Push == nil {
		return errNotConfigured
	}
	all, err := s.Devices.PushTargets(ctx, app, user)
	if err != nil {
		return err
	}
	var targets []beam.Target
	for _, t := range all {
		switch {
		case t.Provider == "apns_voip":
		case t.Provider == "apns" && t.Environment == "sandbox":
			targets = append(targets, beam.Target{Provider: "apns_sandbox", Token: t.Token})
		default:
			targets = append(targets, beam.Target{Provider: t.Provider, Token: t.Token})
		}
	}
	if len(targets) == 0 {
		return notifications.ErrNoDevices
	}
	ttl := a.PushTTL
	if ttl == 0 {
		ttl = 24 * time.Hour
	}
	data := map[string]string{"notification_id": n.ID, "template": n.Template, "category": n.Category}
	for k, v := range n.Data {
		if _, taken := data[k]; !taken {
			data[k] = v
		}
	}
	note := beam.Notification{
		Title: c.Title, Body: c.Body, Sound: "default", Category: n.Category, Collapse: collapse(n.ID), TTL: ttl, Data: data,
	}
	results := a.Push.Send(ctx, note, targets...)
	var sent, retry bool
	var last error
	for _, r := range results {
		switch r.Status {
		case beam.Sent:
			sent = true
		case beam.Unregistered:
			provider := strings.TrimSuffix(r.Provider, "_sandbox")
			if err := s.Devices.Unregister(ctx, app, provider, r.Token); err != nil {
				s.logger().WarnContext(ctx, "push token not unregistered at ward", slog.String("provider", provider), slog.Any("error", err))
			}
		case beam.Retryable:
			retry, last = true, r.Err
		default:
			last = r.Err
		}
	}
	switch {
	case sent:
		return nil
	case retry:
		return fmt.Errorf("push: %w", last)
	case last == nil:
		return notifications.ErrNoDevices
	}
	return fmt.Errorf("%w: %w", notifications.ErrRefused, last)
}

// collapse keeps a notification's retries from showing twice: APNs takes at
// most 64 bytes.
func collapse(id string) string {
	if len(id) > 64 {
		return id[:64]
	}
	return id
}

// Webhook queues e for the app's endpoint in the transaction of ctx.
func (s *Senders) Webhook(ctx context.Context, _ string, e hail.Event) error {
	if s.Queue == nil {
		return errNotConfigured
	}
	return s.Queue.Enqueue(ctx, nil, e)
}

func (s *Senders) logger() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}
