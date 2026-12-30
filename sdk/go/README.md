# bell/sdk

What a Go backend uses [bell](https://github.com/luminyra/bell) with, without bell's server.

```sh
go get github.com/luminyra/bell/sdk/go
```

The package is named `bell`:

```go
import bell "github.com/luminyra/bell/sdk/go"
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

The event types are in [`github.com/luminyra/bell/event`](../../event).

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

[MIT](../../LICENSE)

## Operator API (`sdk/admin`)

`Admin` covers the console's apps, channels, templates, delivery diagnostics and operator inbox. The service checks console roles per operation. Its personal inbox methods are also available to signed-in console users. Keep using `bell.Client.Templates` with an app admin key for template changes within one app, and `Notifications` or `Inbox` for app traffic. The server registers this service only when its console is configured. Use the operator's Ward access token for that console app.

Import the [admin subpackage](admin) in a trusted Go backend from a revision
that includes it. Keep credentials off the frontend. Dial once, share the
connection across requests and call `Close` at shutdown. Use `Connect` with
`rpc.ClientOptions` for service discovery (`disc:///bell`), custom TLS or
interceptors. TLS is on by default.

```go
import (
    "context"
    adminv1 "github.com/luminyra/bell/api/gen/go/bell/admin/v1"
    "github.com/luminyra/bell/sdk/go/admin"
)

func listApps(ctx context.Context, c *admin.Client, token string) (*adminv1.ListAppsResponse, error) {
    return c.Admin.ListApps(admin.AsOperator(ctx, token), &adminv1.ListAppsRequest{})
}
```

Create `c` with `admin.Dial(admin.ClientConfig{Address: "bell.example.org:9090"})`
and check the error. Pass a context with a deadline and the raw token without
`Bearer `. Calls replace outgoing authorization and remove delegated identities.
A missing or malformed credential returns `admin.ErrOperatorToken` locally.
The server authenticates the operator and enforces permissions. Use
`c.Admin.GetOperator` to read the caller's role before showing controls.
