# bell/sdk

What a Go backend uses [bell](https://github.com/luminyra/bell) with, without bell's server.

```sh
go get github.com/luminyra/bell/sdk
```

The package is named `bell`:

```go
import bell "github.com/luminyra/bell/sdk"
```

| To | Use |
|---|---|
| Call bell with one of the app's `bk_` keys | `Dial(ClientConfig)`, `Connect(ClientConfig, rpc.ClientOptions)`, `Client.Notifications`, `Client.Inbox` |
| Send a notification, once per idempotency key | `Client.Send(ctx, Message)` |
| Notify someone in WeCom, DingTalk, Feishu or WeChat | `Message.WeComUserID`, `DingTalkUserID`, `FeishuOpenID`, `WeChatOpenID`, or `WeComGroup`, `DingTalkGroup`, `FeishuGroup` |
| Edit, preview and publish the app's templates in bell's database, with an admin key | `Client.Templates` |
| Look up what became of it | `Client.Notification` |
| Read and change a user's inbox | `Client.ListInbox`, `UnreadCount`, `MarkRead`, `MarkAllRead`, or `ForUser` with the raw clients |
| Read and change a user's preferences | `Client.Preferences`, `Client.SetPreferences` |
| Receive events | `Events` with `Webhook` (HTTP, Standard Webhooks signatures) or `Events.Dove`, `NewConsumer`, `Subjects` (NATS). An app names itself in `Events.AppID`, and over NATS reads [the consumer made for it](https://github.com/luminyra/dove#let-an-app-read-its-own-events-alone) |

An empty `AppID` takes the events of every app and says nothing about it: over a webhook or a consumer that several apps share, always set it. With a wrong one every event is logged, acknowledged and dropped, and does not come again: compare it with the app's ID at ward.

The event types are in [`github.com/luminyra/bell/event`](../event).

```go
client, err := bell.Dial(bell.ClientConfig{Address: "bell.internal:9090", Key: os.Getenv("BELL_KEY")})
if err != nil {
	return err
}
n, duplicate, err := client.Send(ctx, bell.Message{
	UserID:         userID,
	Template:       "order.shipped",
	Data:           map[string]string{"order": order.ID},
	IdempotencyKey: "order-shipped:" + order.ID,
})
```

Every call carries the app's key, in place of an authorization that `ctx` already carries, such as a user's ward token; `ctx` itself is left as it is. The user a call is for is the one its arguments, or `ForUser`, name.

`Connect` takes the options of [trans/rpc](https://github.com/luminyra/trans) instead of gRPC dial options: with a discoverer, `Address` may be `disc:///bell`, and [obs/oteltrans](https://github.com/luminyra/obs) `Client` adds tracing, a default deadline, retries of idempotent methods and a breaker.

```go
handler, err := bell.Webhook{
	Secrets: []string{os.Getenv("BELL_WEBHOOK_SECRET")},
	Events: bell.Events{
		InboxCreated: func(ctx context.Context, m event.Message[event.InboxItemData]) error {
			return notifyOpenSessions(ctx, m.Data.UserID, m.Data.UnreadCount)
		},
	},
}.Handler()
```

`InboxUpdated` says that what an item asks for was settled, with its `Outcome`. The same event may arrive twice with the same ID: drop one already handled. When a function fails, bell sends the event again; one that does not decode is logged and dropped, since no retry would help.

## License

[MIT](../LICENSE)
