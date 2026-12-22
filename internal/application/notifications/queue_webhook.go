package notifications

import (
	"context"
	"encoding/json"

	"github.com/luminyra/bell/event"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/hail"
)

// QueueWebhook delivers Delivery, a webhook delivery of Notification, by
// queueing Content for the app's endpoint, in the same transaction, and
// ends the delivery sent. What the endpoint makes of it comes later, as a
// [RecordWebhookOutcome].
type QueueWebhook struct {
	Notification notify.Notification
	Delivery     notify.Delivery
	Content      templates.Content
}

// Validate checks that the delivery is a webhook's.
func (c QueueWebhook) Validate() error {
	if c.Delivery.Channel != notify.Webhook {
		return notify.Invalid("delivery", "Only a webhook delivery is queued for an endpoint.")
	}
	return nil
}

type queueWebhook struct{ s *Service }

func (h queueWebhook) Handle(ctx context.Context, c QueueWebhook) (struct{}, error) {
	s, n, d := h.s, c.Notification, c.Delivery
	chats := n.Recipient.Chats
	payload, err := json.Marshal(event.Message[event.NotificationData]{
		Type: event.Notification, Timestamp: s.now(),
		Data: event.NotificationData{
			AppID: n.App, NotificationID: n.ID, UserID: n.Recipient.UserID, Email: n.Recipient.Email, Phone: n.Recipient.Phone,
			WeComUserID: chats[notify.WeCom].ID, DingTalkUserID: chats[notify.DingTalk].ID, FeishuOpenID: chats[notify.Feishu].ID,
			WeChatOpenID: chats[notify.WeChat].ID, WeComGroup: chats[notify.WeCom].Group,
			DingTalkGroup: chats[notify.DingTalk].Group, FeishuGroup: chats[notify.Feishu].Group,
			Template: n.Template, Category: n.Category, Locale: n.Locale, Title: c.Content.Title, Body: c.Content.Body, Data: n.Data,
			CreateTime: n.CreateTime,
		},
	})
	if err != nil {
		return struct{}{}, err
	}
	e := hail.Event{ID: d.ID(), Tenant: n.App, Key: n.Recipient.UserID, Type: string(event.Notification), Payload: payload}
	if err := s.Senders.Webhook(ctx, n.App, e); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, s.finish(ctx, n, &d, notify.Sent, "", "", nil)
}
