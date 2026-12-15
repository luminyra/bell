package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"

	"github.com/luminyra/bell/api/event"
	"github.com/luminyra/bell/internal/adapter/sms"
	"github.com/luminyra/bell/internal/adapter/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/hail"
)

// Deliver makes one attempt at a pending delivery. A failure that may pass
// is recorded and returned, for the relay to try again; one that will not
// ends the delivery and plans its fallback.
func (s *Service) Deliver(ctx context.Context, id string) error {
	d, err := s.Store.Delivery(ctx, id)
	if errors.Is(err, notify.ErrNotFound) {
		return nil
	}
	if err != nil || d.State.Final() {
		return err
	}
	n, err := s.Store.Notification(ctx, d.NotificationID)
	if err != nil {
		return err
	}
	if n.Expired(s.now()) {
		return s.finish(ctx, n, d, notify.Expired, notify.ReasonExpired, "")
	}
	recipientKey := d.Address
	if d.Channel.NeedsUser() || recipientKey == "" {
		recipientKey = n.Recipient.UserID
	}
	if d.Attempts == 0 && s.Limits != nil && !s.Limits.Allow(ctx, n.App, d.Channel, recipientKey) {
		return s.finish(ctx, n, d, notify.Throttled, notify.ReasonRateLimited, "")
	}
	t, ok := s.Templates.Template(n.Template)
	if !ok {
		return s.finish(ctx, n, d, notify.Failed, notify.ReasonRefused, "the template is no longer configured")
	}
	content, err := s.Templates.Render(n.Locale, t, d.Channel, cloneData(n))
	if err != nil {
		return s.finish(ctx, n, d, notify.Failed, notify.ReasonRefused, err.Error())
	}
	d.Attempts++
	switch d.Channel {
	case notify.Inbox:
		return s.toInbox(ctx, n, d, content)
	case notify.Webhook:
		return s.toWebhook(ctx, n, d, content)
	}
	err = s.send(ctx, n, t, &d, content)
	switch {
	case err == nil:
		return s.finish(ctx, n, d, notify.Sent, "", "")
	case errors.Is(err, ErrNoDevices):
		return s.finish(ctx, n, d, notify.Skipped, notify.ReasonNoDevices, "")
	case errors.Is(err, ErrRefused):
		return s.finish(ctx, n, d, notify.Failed, notify.ReasonRefused, err.Error())
	}
	d.Error, d.UpdateTime = err.Error(), s.now()
	if saveErr := s.Store.SaveDelivery(ctx, d); saveErr != nil {
		return errors.Join(err, saveErr)
	}
	return err
}

// send sends d on its channel and sets its provider ID.
func (s *Service) send(ctx context.Context, n notify.Notification, t templates.Template, d *notify.Delivery, c templates.Content) error {
	switch d.Channel {
	case notify.Email:
		return s.Senders.Email(ctx, n.App, d.Address, c, d.ID)
	case notify.SMS:
		m := sms.Message{To: d.Address, Text: c.Text, Template: t.SMS.Template}
		for _, name := range t.SMS.Params {
			m.Params = append(m.Params, sms.Param{Name: name, Value: n.Data[name]})
		}
		id, err := s.Senders.SMS(ctx, n.App, m)
		d.ProviderID = id
		return err
	}
	return s.Senders.Push(ctx, n.App, n.Recipient.UserID, c, n)
}

func (s *Service) toInbox(ctx context.Context, n notify.Notification, d notify.Delivery, c templates.Content) error {
	now := s.now()
	item := notify.InboxItem{
		ID: d.ID, App: n.App, UserID: n.Recipient.UserID, NotificationID: n.ID, Template: n.Template, Category: n.Category,
		Title: c.Title, Body: c.Body, Data: n.Data, CreateTime: now,
	}
	return s.Store.Tx(ctx, func(ctx context.Context) error {
		if err := s.Store.AddInboxItem(ctx, item); err != nil {
			return err
		}
		if s.Events != nil {
			unread, err := s.Store.UnreadCount(ctx, n.App, item.UserID)
			if err != nil {
				return err
			}
			data := event.InboxItemData{
				AppID: n.App, UserID: item.UserID, ItemID: item.ID, NotificationID: n.ID, Template: n.Template, Category: n.Category,
				Title: c.Title, Body: c.Body, Data: n.Data, CreateTime: now, UnreadCount: unread,
			}
			if err := s.Events.Publish(ctx, n.App, item.UserID, event.InboxCreated, data); err != nil {
				return err
			}
		}
		return s.finishTx(ctx, n, d, notify.Delivered, "", "")
	})
}

func (s *Service) toWebhook(ctx context.Context, n notify.Notification, d notify.Delivery, c templates.Content) error {
	payload, err := json.Marshal(event.Message[event.NotificationData]{
		Type: event.Notification, Timestamp: s.now(),
		Data: event.NotificationData{
			AppID: n.App, NotificationID: n.ID, UserID: n.Recipient.UserID, Email: n.Recipient.Email, Phone: n.Recipient.Phone,
			Template: n.Template, Category: n.Category, Locale: n.Locale, Title: c.Title, Body: c.Body, Data: n.Data, CreateTime: n.CreateTime,
		},
	})
	if err != nil {
		return err
	}
	return s.Store.Tx(ctx, func(ctx context.Context) error {
		e := hail.Event{ID: d.ID, Tenant: n.App, Key: n.Recipient.UserID, Type: string(event.Notification), Payload: payload}
		if err := s.Senders.Webhook(ctx, n.App, e); err != nil {
			return err
		}
		return s.finishTx(ctx, n, d, notify.Sent, "", "")
	})
}

// WebhookOutcome records what came of a webhook: accepted, or given up.
func (s *Service) WebhookOutcome(ctx context.Context, id string, delivered bool, cause string) error {
	d, err := s.Store.Delivery(ctx, id)
	if errors.Is(err, notify.ErrNotFound) {
		return nil
	}
	if err != nil || d.Channel != notify.Webhook || d.State != notify.Sent {
		return err
	}
	n, err := s.Store.Notification(ctx, d.NotificationID)
	if err != nil {
		return err
	}
	if delivered {
		return s.finish(ctx, n, d, notify.Delivered, "", "")
	}
	return s.finish(ctx, n, d, notify.Failed, notify.ReasonError, cause)
}

// GiveUp ends what the relay gave up on: a notification that could not be
// planned, or a delivery that failed every attempt.
func (s *Service) GiveUp(ctx context.Context, topic, id, cause string) error {
	switch topic {
	case TopicPlan:
		n, err := s.Store.Notification(ctx, id)
		if errors.Is(err, notify.ErrNotFound) {
			return nil
		}
		if err != nil || n.State != notify.NotificationAccepted {
			return err
		}
		s.logger().WarnContext(ctx, "notification not planned", slog.String("notification", id), slog.String("error", cause))
		return s.Store.SetState(ctx, id, notify.NotificationFailed, n.Locale)
	case TopicDeliver:
		d, err := s.Store.Delivery(ctx, id)
		if errors.Is(err, notify.ErrNotFound) {
			return nil
		}
		if err != nil || d.State.Final() {
			return err
		}
		n, err := s.Store.Notification(ctx, d.NotificationID)
		if err != nil {
			return err
		}
		return s.finish(ctx, n, d, notify.Failed, notify.ReasonError, cause)
	}
	return nil
}

// finish ends a delivery in a transaction of its own.
func (s *Service) finish(ctx context.Context, n notify.Notification, d notify.Delivery, state notify.DeliveryState, reason, cause string) error {
	return s.Store.Tx(ctx, func(ctx context.Context) error { return s.finishTx(ctx, n, d, state, reason, cause) })
}

// finishTx records the end of a delivery and, when it did not reach its
// recipient, plans the fallback of its channel, unless the notification
// already used that channel.
func (s *Service) finishTx(ctx context.Context, n notify.Notification, d notify.Delivery, state notify.DeliveryState, reason, cause string) error {
	d.State, d.Reason, d.UpdateTime = state, reason, s.now()
	if cause != "" || state == notify.Sent || state == notify.Delivered {
		d.Error = cause
	}
	if err := s.Store.SaveDelivery(ctx, d); err != nil {
		return err
	}
	if s.Events != nil {
		data := event.DeliveryData{
			AppID: n.App, NotificationID: n.ID, DeliveryID: d.ID, UserID: n.Recipient.UserID, Template: n.Template,
			Category: n.Category, Channel: string(d.Channel), State: string(state), Reason: reason, FallbackOf: d.FallbackOf,
			Attempts: d.Attempts, FinishTime: d.UpdateTime,
		}
		if err := s.Events.Publish(ctx, n.App, n.Recipient.UserID, event.DeliveryFinished, data); err != nil {
			return err
		}
	}
	if !state.Failing() {
		return nil
	}
	t, ok := s.Templates.Template(n.Template)
	next, has := t.Fallback[d.Channel]
	if !ok || !has {
		return nil
	}
	used := make([]notify.Channel, 0, len(n.Deliveries))
	for _, x := range n.Deliveries {
		used = append(used, x.Channel)
	}
	if slices.Contains(used, next) {
		return nil
	}
	var who recipient
	if user := n.Recipient.UserID; user != "" {
		contact, err := s.Directory.Contact(ctx, n.App, user)
		if err != nil {
			return err
		}
		prefs, err := s.Store.Preferences(ctx, n.App, user)
		if err != nil {
			return err
		}
		who = recipient{contact: contact, prefs: prefs}
	}
	return s.add(ctx, s.chain(n, t, who, next, d.ID, s.now(), used)...)
}
