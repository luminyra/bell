// Package bell is what a Go backend needs to use bell, the notification
// service:
//
//   - Dial calls bell's API with one of the app's keys: Send a notification,
//     look up what became of it, and read or change a user's inbox and
//     preferences on their behalf.
//   - Events receives what bell tells of: inbox items, read marks, finished
//     deliveries and the notifications of the webhook channel, by webhook,
//     through Webhook, or over NATS, through NewConsumer.
//
// A client of an end user, such as a web or mobile app, calls the inbox API
// with the user's ward access token over HTTP/JSON and needs none of it.
//
// The package is named bell and its path ends in sdk, so import it by name:
//
//	import bell "github.com/luminyra/bell/sdk/go"
package bell
