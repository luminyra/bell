// Package till turns the events of till, the platform's payment service,
// into notices to its customers: a receipt for each payment, a notice of
// each refund, a reminder of an invoice that could not be collected and of
// a trial about to end, and a notice of a subscription that ended. It reads
// them from till's JetStream stream, so that apps' backends need not word
// billing mail themselves.
//
// A customer of till is a user of the ward app of the same ID: bell looks
// up their addresses, devices and language as for any notification.
package till

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/luminyra/bell/internal/adapter/templates"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/resil"
	"github.com/luminyra/till/api/event"
	tillsdk "github.com/luminyra/till/sdk"
	"github.com/nats-io/nats.go/jetstream"
)

// Types are the event types that bell words, and the default of the
// till.events setting.
var Types = []event.Type{
	event.PaymentSucceeded, event.InvoicePaid, event.RefundSucceeded,
	event.InvoicePaymentFailed, event.SubscriptionTrialEnding, event.SubscriptionCanceled,
}

// Known reports whether pattern names one of Types: a type, a prefix
// ending in "*", or "*".
func Known(pattern string) bool {
	return slices.ContainsFunc(Types, func(t event.Type) bool { return t.Matches(pattern) })
}

// Sender accepts a notification, as *notifications.Service does.
type Sender interface {
	Send(ctx context.Context, app string, d notifications.Draft) (notify.Notification, bool, error)
}

// Notices words till's events as notifications.
type Notices struct {
	Sender Sender
	// Apps are the apps bell serves; events of others are dropped.
	Apps []string
	// Events are the types to word, as patterns; empty is every one of
	// Types.
	Events []string
	Logger *slog.Logger
}

// Handlers returns the handlers of till's events.
func (n *Notices) Handlers() tillsdk.Events {
	return tillsdk.Events{
		PaymentSucceeded: func(ctx context.Context, m event.Message[event.PaymentData]) error {
			p := m.Data.Payment
			return n.send(ctx, m.ID, m.Type, m.App, p.CustomerID, templates.TillReceipt, receipt(p, ""))
		},
		InvoicePaid: func(ctx context.Context, m event.Message[event.InvoiceData]) error {
			p := m.Data.Payment
			if p == nil || p.Amount == 0 {
				return nil // a free invoice, such as a trial's: nothing was paid.
			}
			return n.send(ctx, m.ID, m.Type, m.App, p.CustomerID, templates.TillReceipt, receipt(*p, m.Data.Subscription.PlanID))
		},
		Refund: func(ctx context.Context, m event.Message[event.RefundData]) error {
			if m.Type != event.RefundSucceeded {
				return nil
			}
			r, p := m.Data.Refund, m.Data.Payment
			return n.send(ctx, m.ID, m.Type, m.App, p.CustomerID, templates.TillRefund, map[string]string{
				"amount": Amount(r.Amount, r.Currency), "currency": strings.ToUpper(r.Currency),
				"description": description(p, ""), "payment": p.ID, "refund": r.ID,
			})
		},
		InvoicePaymentFailed: func(ctx context.Context, m event.Message[event.InvoiceData]) error {
			inv, sub := m.Data.Invoice, m.Data.Subscription
			return n.send(ctx, m.ID, m.Type, m.App, sub.CustomerID, templates.TillPaymentFailed, map[string]string{
				"amount": Amount(max(inv.AmountDue-inv.AmountPaid, 0), inv.Currency), "currency": strings.ToUpper(inv.Currency),
				"plan": sub.PlanID, "url": inv.HostedInvoiceURL, "next_attempt": Date(inv.NextAttemptAt),
				"invoice": inv.ID, "subscription": sub.ID,
			})
		},
		SubscriptionTrialEnding: func(ctx context.Context, m event.Message[event.SubscriptionData]) error {
			sub := m.Data.Subscription
			return n.send(ctx, m.ID, m.Type, m.App, sub.CustomerID, templates.TillTrialEnding, map[string]string{
				"plan": sub.PlanID, "trial_end": Date(sub.TrialEnd), "subscription": sub.ID,
			})
		},
		SubscriptionCanceled: func(ctx context.Context, m event.Message[event.SubscriptionData]) error {
			sub := m.Data.Subscription
			if sub.Status == "incomplete_expired" {
				return nil // never paid for: it did not start, so it did not end.
			}
			return n.send(ctx, m.ID, m.Type, m.App, sub.CustomerID, templates.TillCanceled, map[string]string{
				"plan": sub.PlanID, "subscription": sub.ID,
			})
		},
	}
}

// send accepts the notification of one event, once per event ID. Events
// of apps bell does not serve, of types not asked for or that cannot be
// worded are dropped; other failures are returned, to have the event
// delivered again.
func (n *Notices) send(ctx context.Context, id string, t event.Type, app, customer string, tmpl templates.Template, data map[string]string) error {
	log := n.logger().With(slog.String("event", id), slog.String("type", string(t)), slog.String("app", app))
	switch {
	case !t.MatchesAny(n.Events):
		return nil
	case !slices.Contains(n.Apps, app):
		log.DebugContext(ctx, "till event dropped: bell does not serve the app")
		return nil
	case customer == "" || id == "":
		log.WarnContext(ctx, "till event dropped: no customer or ID")
		return nil
	}
	_, _, err := n.Sender.Send(ctx, app, notifications.Draft{
		Recipient: notify.Recipient{UserID: customer}, Template: tmpl.Name, Data: data, IdempotencyKey: "till:" + id,
	})
	if errors.Is(err, notify.ErrInvalid) || errors.Is(err, notify.ErrUnknownTemplate) {
		log.WarnContext(ctx, "till event dropped", slog.Any("error", err))
		return nil
	}
	return err
}

func (n *Notices) logger() *slog.Logger { return cmp.Or(n.Logger, slog.Default()) }

func receipt(p event.Payment, plan string) map[string]string {
	return map[string]string{
		"amount": Amount(p.Amount, p.Currency), "currency": strings.ToUpper(p.Currency),
		"description": description(p, plan), "payment": p.ID, "purpose": p.Purpose, "reference": p.Reference,
	}
}

// description says what a payment was for: its description, else the
// plan of a subscription's, else its reference, else its ID.
func description(p event.Payment, plan string) string {
	return cmp.Or(p.Description, plan, p.Reference, p.ID)
}

// Amount writes an amount in a currency's smallest unit in its major unit,
// with as many decimals as the currency has, such as 1999 USD as 19.99,
// 500 JPY as 500 and 1500 KWD as 1.500.
func Amount(minor int64, currency string) string {
	digits := decimals(strings.ToUpper(currency))
	s := strconv.FormatInt(minor, 10)
	sign := ""
	if minor < 0 {
		sign, s = "-", s[1:]
	}
	if digits == 0 {
		return sign + s
	}
	if len(s) <= digits {
		s = strings.Repeat("0", digits-len(s)+1) + s
	}
	return sign + s[:len(s)-digits] + "." + s[len(s)-digits:]
}

// decimals returns how many decimals a currency's amounts have at Stripe.
func decimals(currency string) int {
	switch currency {
	case "BIF", "CLP", "DJF", "GNF", "JPY", "KMF", "KRW", "MGA", "PYG", "RWF", "UGX", "VND", "VUV", "XAF", "XOF", "XPF":
		return 0
	case "BHD", "JOD", "KWD", "OMR", "TND":
		return 3
	}
	return 2
}

// Date writes the day of t in UTC, such as 2026-12-31, or "" for the zero
// time.
func Date(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.DateOnly)
}

// Config is where till publishes its events.
type Config struct {
	// Stream is till's events.stream and SubjectPrefix its
	// events.subject_prefix.
	Stream, SubjectPrefix string
	// Group is the durable consumer that bell's replicas share.
	Group string
	// Concurrency is how many events are handled at once.
	Concurrency int
	// Middleware wraps the handling of each event, outermost first.
	Middleware []dove.Middleware
}

// Consumer consumes till's events, once across bell's replicas.
type Consumer struct {
	JS      jetstream.JetStream
	Config  Config
	Notices *Notices
	Logger  *slog.Logger
	// Retry is the first wait before subscribing again while till's stream
	// is missing or its consumer stopped, doubling up to 30 seconds. Zero is
	// a second.
	Retry time.Duration
}

// maxWait bounds the wait before subscribing again.
const maxWait = 30 * time.Second

// Run consumes until ctx ends. When the consumer stops, such as because the
// stream was deleted, it subscribes again: bell serves on without the events.
func (c *Consumer) Run(ctx context.Context) error {
	first := cmp.Or(c.Retry, time.Second)
	delay := first
	for {
		started := time.Now()
		err := c.consume(ctx)
		if ctx.Err() != nil {
			return err
		}
		if time.Since(started) > maxWait {
			delay = first // It worked for a while.
		}
		cmp.Or(c.Logger, slog.Default()).ErrorContext(ctx, "till's events consumer stopped; subscribing again", slog.String("stream", c.Config.Stream), slog.Duration("in", delay), slog.Any("error", err))
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
		delay = min(2*delay, maxWait)
	}
}

// consume subscribes once till's stream exists, which till creates when it
// first starts with events on, then consumes until ctx ends or the consumer
// stops.
func (c *Consumer) consume(ctx context.Context) error {
	log := cmp.Or(c.Logger, slog.Default())
	topic := tillsdk.Subjects(c.Config.SubjectPrefix)
	delay := cmp.Or(c.Retry, time.Second)
	var src *dovenats.Source
	for {
		var err error
		src, err = dovenats.NewSubscription(dovenats.Config{JS: c.JS, Stream: c.Config.Stream}, dovenats.Subscription{Topic: topic, Group: c.Config.Group})
		if err == nil {
			break
		}
		log.WarnContext(ctx, "till's events not subscribed yet; retrying", slog.String("stream", c.Config.Stream), slog.String("subject", topic), slog.Any("error", err))
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
		delay = min(2*delay, maxWait)
	}
	consumer := tillsdk.NewConsumer(src, c.Notices.Handlers(), consumerConfig(c.Config, log))
	if err := consumer.Start(ctx); err != nil {
		_ = src.Close()
		return fmt.Errorf("till events: %w", err)
	}
	log.InfoContext(ctx, "consuming till's events", slog.String("stream", c.Config.Stream), slog.String("subject", topic), slog.String("group", c.Config.Group))
	done := make(chan error, 1)
	go func() { done <- consumer.Wait() }()
	select {
	case err := <-done:
		_ = consumer.Close()
		return err
	case <-ctx.Done():
	}
	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return errors.Join(consumer.Shutdown(stop), consumer.Close())
}

// Retries of an event whose notice could not be accepted, such as while
// bell's database is down: a second, doubling up to five minutes, 100
// attempts in all, about eight hours. An event that fails every attempt is
// logged and dropped, since till's stream is till's to configure and has
// no subject for dead letters.
const (
	maxAttempts = 100
	firstRetry  = time.Second
	maxRetry    = 5 * time.Minute
)

// consumerConfig is the configuration of the consumer of till's events.
func consumerConfig(c Config, log *slog.Logger) dove.ConsumerConfig {
	return dove.ConsumerConfig{
		Concurrency: cmp.Or(c.Concurrency, 4), MaxAttempts: maxAttempts, Middleware: c.Middleware, Logger: log,
		Backoff: resil.Retry{Delay: firstRetry, MaxDelay: maxRetry, Multiplier: 2, Jitter: 0.2},
	}
}
