package bell_test

import (
	"context"
	"log"
	"net/http"
	"time"

	"github.com/luminyra/bell/api/event"
	bell "github.com/luminyra/bell/sdk"
)

func ExampleDial() {
	client, err := bell.Dial(bell.ClientConfig{Address: "bell.internal:9090", Key: "bk_...", Insecure: true})
	if err != nil {
		log.Print(err)
		return
	}
	defer func() { _ = client.Close() }()
	// The order ID makes the key: a retried handler sends it once.
	n, duplicate, err := client.Send(context.Background(), bell.Message{
		UserID:         "the-user-id",
		Template:       "order.shipped",
		Data:           map[string]string{"order": "A-1042", "carrier": "DHL"},
		IdempotencyKey: "order-shipped:A-1042",
	})
	if err != nil {
		log.Print(err)
		return
	}
	log.Print(n.GetId(), duplicate)
}

func ExampleClient_ListInbox() {
	client, err := bell.Dial(bell.ClientConfig{Address: "bell.internal:9090", Key: "bk_...", Insecure: true})
	if err != nil {
		log.Print(err)
		return
	}
	defer func() { _ = client.Close() }()
	ctx := context.Background()
	page, err := client.ListInbox(ctx, "the-user-id", nil)
	if err != nil {
		log.Print(err)
		return
	}
	for _, item := range page.GetItems() {
		log.Print(item.GetTitle())
	}
	unread, err := client.MarkAllRead(ctx, "the-user-id", time.Time{})
	log.Print(unread, err)
}

func ExampleWebhook() {
	handler, err := bell.Webhook{
		Events: bell.Events{
			DeliveryFinished: func(_ context.Context, m event.Message[event.DeliveryData]) error {
				log.Printf("%s by %s: %s %s", m.Data.NotificationID, m.Data.Channel, m.Data.State, m.Data.Reason)
				return nil
			},
			InboxCreated: func(_ context.Context, m event.Message[event.InboxItemData]) error {
				log.Printf("tell %s: %s (%d unread)", m.Data.UserID, m.Data.Title, m.Data.UnreadCount)
				return nil
			},
		},
		// The app's webhook.secrets in bell's configuration.
		Secrets: []string{"whsec_c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0"},
	}.Handler()
	if err != nil {
		log.Print(err)
		return
	}
	http.Handle("/hooks/bell", handler)
}
