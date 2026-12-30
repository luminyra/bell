# @luminyra/bell

Inbox, unread count, read state and notification preferences.
Browser ES modules with TypeScript declarations and no runtime dependencies.

## Install from source

With Node 22 or later, run `npm ci`, `npm test` and `npm pack` in
`sdk/typescript`. In your application install the resulting archive.

```sh
npm install /path/to/luminyra-bell-0.1.0.tgz
```

## Usage

```ts
import { BellClient } from '@luminyra/bell'

const bell = new BellClient({ baseUrl: '/bell', accessToken })
const controller = new AbortController()
const page = await bell.listInbox({ pageSize: 20, unreadOnly: true }, controller.signal)
const count = await bell.getUnreadCount()
```

Keep message delivery and templates on the backend. The browser client
operates on the signed-in user's inbox.

Use the service's HTTPS base URL including any gateway prefix. The sample
paths assume a same-origin gateway. HTTP is allowed only on localhost.
Supply the user's short-lived `accessToken` as a string or a callback
returning the latest token, optionally async. Never ship machine credentials.
You can inject `fetch` for testing.

HTTP failures throw `HttpError` with `status`, `code`, `message`, `details`
and `retryAfter`. Pass an optional `AbortSignal` last to cancel a request.
Fetch and abort errors propagate directly. Writes are never retried automatically.
A request takes at most 30 seconds, plus the wait of a long poll. Set `timeoutMs` for
another limit, or 0 for none but your signal.

## Contracts

The `Bell` type namespace follows ProtoJSON with lowerCamelCase,
decimal strings for 64-bit integers, Base64 bytes, enum names and timestamp
strings. Path fields are required. The server enforces business rules.

Review access and HTTP bindings before changing the shared user method
list in [sdk/contract/rpc.json](../../sdk/contract/rpc.json). Run `npm run generate` after
changing this list or the service's [protobuf contracts](../../api/proto).
The [generator](tool/generate.mjs) is the same file in every service.
Change it in [luminyra/.github](https://github.com/luminyra/.github/blob/main/sdk/generate.mjs)
and copy it over. Check in the generated source. `npm test` checks for drift, compiles the
package and its typed consumer, and runs mock transport tests.

## Inbox and notification devices

```ts
import { BellInbox, registerDevice, unregisterDevice } from '@luminyra/bell'
await registerDevice(ward, { provider: 'fcm', token: deviceToken })
const inbox = new BellInbox(bell, {
  subscribePush: listenToBeamData, pollMs: 60_000, onError: console.error,
  onChange: ({ items, unreadCount }) => render(items, unreadCount),
})
await inbox.refresh() // also call when the app returns to the foreground
await inbox.markRead(selectedInboxIds)
inbox.close()
await unregisterDevice(ward, 'fcm') // before signing out
```

Create one watcher per user. The subscription receives Beam's data object and returns an unsubscribe function. Push and inbox delivery are independent. Notifications with `notification_id` trigger a fresh first page and decimal unread count. Optional polling repairs missed pushes. Reads are coalesced, mutations serialized and IDs batched by 500. Use `markAllRead(before)` for a timestamp cutoff and `bell.listInbox` for older pages. Background errors go to `onError`, explicit operations reject on failure. Close before switching sessions.

Use a Ward user client for token registration and rotation. Bell supports FCM, WNS and APNs (supply `sandbox` or `production`). Its notification channel skips APNs VoIP.
