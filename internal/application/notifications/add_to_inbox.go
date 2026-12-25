package notifications

import (
	"context"

	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/writ"
)

// AddToInbox delivers Delivery, an inbox delivery of Notification, by
// putting Content in the user's inbox, which raises the item with the
// inbox's unread count, and ends the delivery delivered. When the
// notification expired meanwhile, as one whose thread was closed does, the
// delivery ends expired instead, without its fallback, which would be late
// too.
type AddToInbox struct {
	Notification notify.Notification
	Delivery     notify.Delivery
	Content      templates.Content
}

// Validate checks that the delivery is the inbox's.
func (c AddToInbox) Validate() error {
	if c.Delivery.Channel != notify.Inbox {
		return notify.Invalid("delivery", "Only an inbox delivery goes to an inbox.")
	}
	return nil
}

type addToInbox struct{ s *Service }

func (h addToInbox) Handle(ctx context.Context, c AddToInbox) (struct{}, error) {
	s, n, d := h.s, c.Notification, c.Delivery
	expires, err := s.Store.OpenDelivery(ctx, &d)
	if err != nil {
		return struct{}{}, err
	}
	if n.ExpireTime = expires; n.Expired(s.now()) {
		d.Finish(n, notify.Expired, notify.ReasonExpired, "", s.now())
		return struct{}{}, s.Store.SaveDelivery(ctx, &d)
	}
	item := notify.InboxItem{
		ID: d.ID(), App: n.App, UserID: n.Recipient.UserID, NotificationID: n.ID, Template: n.Template, Category: n.Category,
		Title: c.Content.Title, Body: c.Content.Body, Data: n.Data, CreateTime: s.now(),
	}
	if n.Thread.Key != "" {
		item.ExpireTime = n.ExpireTime
	}
	if err := s.Store.AddInboxItem(ctx, item); err != nil {
		return struct{}{}, err
	}
	unread, err := s.Store.UnreadCount(ctx, n.App, item.UserID)
	if err != nil {
		return struct{}{}, err
	}
	writ.Raise(ctx, notify.ItemAdded(item, unread))
	return struct{}{}, s.finish(ctx, n, &d, notify.Delivered, "", "", nil)
}
