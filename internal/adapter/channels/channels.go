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
	"regexp"
	"strings"
	"time"

	"github.com/luminyra/beam"
	"github.com/luminyra/bell/internal/adapter/chat"
	"github.com/luminyra/bell/internal/adapter/sms"
	"github.com/luminyra/bell/internal/adapter/ward"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/hail"
	"github.com/luminyra/resil"
)

// Mailer sends a mail and returns the Message-ID that the server gave it, as
// *smtp.Publisher does.
type Mailer interface {
	Send(ctx context.Context, id string, m smtp.Mail) (string, error)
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

// Apps are the providers of the apps, as they are set up now.
type Apps interface {
	// Senders returns those of an app.
	Senders(app string) App
}

// AppMap is Apps that do not change.
type AppMap map[string]App

// Senders returns those of an app.
func (m AppMap) Senders(app string) App { return m[app] }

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
	// Unusable are the channels that are set up and cannot send, and why.
	// What goes through them is tried again later.
	Unusable map[notify.Channel]error
}

// Senders implements notifications.Senders.
type Senders struct {
	Apps    Apps
	Devices Devices
	Queue   Enqueuer
	Logger  *slog.Logger
}

var _ notifications.Senders = (*Senders)(nil)

var errNotConfigured = fmt.Errorf("%w: the channel is not configured", notifications.ErrRefused)

// missing says why a has no sender on c.
func (a App) missing(c notify.Channel) error {
	if err := a.Unusable[c]; err != nil {
		return err
	}
	return errNotConfigured
}

// Email sends c as a mail to to, and returns the Message-ID that the server
// gave it. A mail the server refuses for good is refused.
func (s *Senders) Email(ctx context.Context, app, to string, c templates.Content, id string) (string, error) {
	a := s.Apps.Senders(app)
	mailer := a.Mailer
	if mailer == nil {
		return "", a.missing(notify.Email)
	}
	m := smtp.Mail{To: to, Subject: c.Subject, Text: c.Text, HTML: c.HTML}
	if err := m.Validate(); err != nil {
		return "", fmt.Errorf("%w: %w", notifications.ErrRefused, err)
	}
	assigned, err := mailer.Send(ctx, id, m)
	if resil.IsStop(err) {
		return "", fmt.Errorf("%w: %w", notifications.ErrRefused, err)
	}
	if err != nil && beforeData.MatchString(err.Error()) {
		return "", notSent{err}
	}
	return assigned, err
}

// beforeData matches a failure of a session with a mail server that had not
// come to the mail itself. dove names the stage in the text alone.
var beforeData = regexp.MustCompile(`^smtp: (connect|greeting|EHLO|STARTTLS|AUTH|MAIL FROM|RCPT TO): `)

// notSent is an error that matches notifications.ErrNotSent and reads as it
// did.
type notSent struct{ error }

func (notSent) Is(target error) bool { return target == notifications.ErrNotSent }
func (e notSent) Unwrap() error      { return e.error }

// SMS sends m through the app's provider.
func (s *Senders) SMS(ctx context.Context, app string, m notifications.SMSMessage) (string, error) {
	a := s.Apps.Senders(app)
	sender := a.SMS
	if sender == nil {
		return "", a.missing(notify.SMS)
	}
	id, err := sender.Send(ctx, m)
	if errors.Is(err, sms.ErrRefused) {
		return "", fmt.Errorf("%w: %w", notifications.ErrRefused, err)
	}
	return id, err
}

// Chat sends m on c, one of the chat channels.
func (s *Senders) Chat(ctx context.Context, app string, c notify.Channel, m notifications.ChatMessage) (string, error) {
	a := s.Apps.Senders(app)
	sender := a.Chats[c]
	if sender == nil {
		return "", a.missing(c)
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
	a := s.Apps.Senders(app)
	if a.Push == nil {
		return a.missing(notify.Push)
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
