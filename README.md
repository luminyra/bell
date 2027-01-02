<img align="right" src="https://images.luminyra.dev/luminyra/github/bell/logo-v5.webp" alt="A ringing brass bell with a red ribbon." width="96" height="96">

# bell

bell is the notification service of the Luminyra platform. Your backends ask it to notify someone, a [ward](https://github.com/luminyra/ward) user or a bare address, with a template and its data. bell words the notification in the user's language, honours the user's preferences, and delivers it by email, text message, push notification, in-app inbox, webhook, or a message in WeCom, DingTalk, Feishu, Lark or WeChat. It retries failures and falls back from one channel to another, and keeps a record of every delivery that backends can look up.

- **One call.** `Send` takes the recipient, a template, its data, optionally the channels, and an idempotency key. The same key returns the first notification and sends nothing again, so a retried event handler notifies once.
- **Nine channels.** Email through [dove/smtp](https://github.com/luminyra/dove). Text messages through Aliyun, Tencent Cloud or Twilio, with bell's own standard-library clients, signed as each documents. Push through [beam](https://github.com/luminyra/beam) to the devices that users register with ward, as [lark](https://github.com/luminyra/lark) does. An in-app inbox with unread counts and read marks. And webhooks through [hail](https://github.com/luminyra/hail), for an app that delivers in its own way. Messages to people and groups in WeCom (企业微信), DingTalk (钉钉) and Feishu (飞书) or Lark, and template messages of a WeChat Official Account (微信服务号).
- **Set up while it runs.** Apps, their keys, channels, limits and templates are in the database and changed in the console. A change is checked, in use on every replica within about a second, and can be rolled back. [Secrets are sealed](#secrets) and never shown again. Settings that turn out broken leave the ones before them in use.
- **Templates per category and locale**, rendered with [glot](https://github.com/luminyra/glot). The language is the sender's choice, else the user's, else the app's. Templates are edited, previewed, published as versions and rolled back in the console or [through the API](#templates).
- **Preferences.** Users opt out of a category, on one channel or all. Quiet hours in their own time zone hold back push, text and chat messages until morning. Required categories, such as security, ignore both.
- **Fallbacks.** A template says which channel takes over when another cannot deliver: push with no device falls back to email, a refused mail to a text.
- **Reliable.** Notifications and deliveries are stored with a transactional outbox, delivered after commit, and retried with backoff up to `delivery.max_attempts`. Rate limits per recipient or per app, shared across replicas, keep a bug from flooding anyone.
- **A console.** Operators sign in through ward to a [web console](#the-console) that shows what was sent, what failed and why, sends failed deliveries again, sets up apps and channels, and edits, previews, tests and publishes templates. Every change is in an audit log.
- **Records.** Every delivery has a state, a reason, its attempts and the provider's ID. Backends read them with `GetNotification`, or hear of them as `delivery.finished` events.
- **ward's texts.** bell serves ward's `sms.url`. ward posts its sign-in codes and notices, signed as Standard Webhooks, and bell words them in the user's language and texts them, with no change to ward.
- **Billing notices from till.** bell reads [till](https://github.com/luminyra/till)'s events from NATS and tells customers of their receipts, refunds, failed invoices, trials that end and subscriptions that ended, so that no backend words billing mail.
- **Reports from lark and murmur.** Those who operate them are told when a user reports something, and see in the console once it is settled.
- **Approval notices from coffer.** Those who may approve what an agent asks [coffer](https://github.com/luminyra/coffer) for are told, and see in their inbox once it is settled; whom the agent works for is told of the outcome.
- **Deleted users.** When ward deletes a user, bell deletes [what it has of them](#when-ward-deletes-a-user) and refuses more.
- **Events.** Inbox items, read marks and finished deliveries go to NATS JetStream and, if the app asks, to its webhook. The Go SDK receives both.

<p align="center"><img src="https://images.luminyra.dev/luminyra/github/bell/cover.webp" alt="Envelopes fan out from a brass bell with a red bow." width="640"></p>

**Client SDKs** · [TypeScript](sdk/typescript) · [Swift](sdk/swift) · [Kotlin](sdk/kotlin)

Use these clients for inbox, read state and notification preferences. Keep application secrets on the backend with the [Go SDK](sdk/go).

## Contents

- [Status](#status) · [Quick start](#quick-start) · [Sending](#sending) · [Apps](#apps) · [Channels](#channels) · [Chat channels](#chat-channels) · [Templates](#templates) · [Preferences](#preferences) · [Delivery](#delivery)
- [The inbox](#the-inbox) · [Texts for ward](#texts-for-ward) · [Mail for ward](#mail-for-ward) · [Billing notices from till](#billing-notices-from-till) · [Approval notices from coffer](#approval-notices-from-coffer) · [Reports from lark and murmur](#reports-from-lark-and-murmur) · [When ward deletes a user](#when-ward-deletes-a-user) · [Events](#events) · [Without NATS](#without-nats) · [The console](#the-console) · [Control plane and data plane](#control-plane-and-data-plane) · [Secrets](#secrets) · [API](#api) · [Go SDK](#go-sdk) · [Configuration](#configuration) · [Limitations](#limitations) · [Development](#development)

## Status

Released as v0.x. The configuration, the API and the error codes may still change before 1.0.

```sh
go install github.com/luminyra/bell/cmd/bell@latest
```

| Module | What it is |
|---|---|
| `github.com/luminyra/bell` | The service |
| [`github.com/luminyra/bell/api`](api) | The protobuf API and its Go bindings |
| [`github.com/luminyra/bell/event`](event) | The events bell sends, for services that decode them without the SDK or gRPC |
| [`github.com/luminyra/bell/sdk/go`](sdk/go) | The Go client and event receivers, package `bell` |

## Quick start

bell needs PostgreSQL, a ward, and NATS with JetStream if `events.enabled`. `make dev` runs bell, PostgreSQL, NATS and [Mailpit](https://mailpit.axllent.org) with Compose. The first time, it writes `deploy/bell.local.toml` from [deploy/bell.toml](deploy/bell.toml). Name the ward app that operators sign in to first:

```sh
make dev                        # Writes deploy/bell.local.toml and stops
$EDITOR deploy/bell.local.toml  # console.app and console.cors_origins
make dev                        # bell on :8080 (HTTP), :9090 (gRPC) and :9100 (metrics, probes, ward's texts)
```

Open [Deck](#the-console), sign in with the role `bell.admin`, add an app, create a key for its backend, and publish a template. Then send, with the app's key:

```sh
curl -s localhost:8080/v1/notifications -H "Authorization: Bearer $BELL_KEY" -H "Content-Type: application/json" -d '{
  "recipient": {"userId": "the-user-id"},
  "template": "order.shipped",
  "data": {"order": "A-1042"},
  "idempotencyKey": "order-shipped:A-1042"
}'
# {"notification":{"id":"01a2…","state":"NOTIFICATION_STATE_ACCEPTED",…}}
curl -s localhost:8080/v1/notifications/01a2… -H "Authorization: Bearer $BELL_KEY"
# {"id":"01a2…","state":"NOTIFICATION_STATE_PLANNED","deliveries":[{"channel":"CHANNEL_INBOX","state":"DELIVERY_STATE_DELIVERED",…},…]}
```

## Sending

A backend calls `Send` with one of its app's `bk_` keys:

| Field | Meaning |
|---|---|
| `recipient` | `userId`, a ward user of the app; or `email` or `phone` (E.164), an address of someone who need not be a user. A user's own addresses come from ward, verified ones only. For the chat channels, the IDs and groups of [their table](#chat-channels). |
| `template` | A live [template](#templates) of the app's, else a built-in one. Its category decides preferences. |
| `data` | The values of the template's placeholders: at most 50, 16 KiB in all. |
| `channels` | Optional: a subset of the channels the template may reach. Empty means the template's. |
| `idempotencyKey` | Optional, up to 200 characters. The same key in the same app returns the first notification with `duplicate` set, also when its template has changed since. |
| `locale` | Optional: the language to word it in, before the user's. |
| `expireTime` | Optional: after it nothing more is sent, and pending deliveries end as `expired`. |

`Send` returns at once. bell then plans the notification: it looks the user up in ward, reads their preferences, picks a language, and makes one delivery per channel. Each delivery ends in one state:

| State | Meaning |
|---|---|
| `sent` | The provider took it: the mail server, SMS provider, a push service, a chat platform, or the queue of a webhook. |
| `delivered` | In the inbox, the app's webhook answered 2xx, or the SMS provider reported it delivered. |
| `failed` | Refused (`refused`), every attempt failed (`error`), or the SMS provider reported it undelivered (`undelivered`, with the provider's code). |
| `skipped` | Not attempted: `opted_out`, `no_address`, `no_devices`, `not_configured`, `unknown_user`, `country_not_allowed`, or `not_allowed` for one who may no longer see it, [an approval](#approval-notices-from-coffer) or [a report](#reports-from-lark-and-murmur), and for [a code](#texts-for-ward) on a channel that the app's backend can read. |
| `throttled` | A rate limit held it back (`rate_limited`). |
| `expired` | The notification expired first. |

A `failed`, `skipped` or `expired` delivery starts the template's fallback channel, unless the notification already used it.

A user ward does not have, or has disabled, gets nothing at the addresses ward knows: every channel is `skipped` with `unknown_user`, except email, SMS or chat to an address the notification itself names, such as `recipient.email`.

## Apps

An app of bell is an app of [ward](https://github.com/luminyra/ward), by the same ID. bell asks ward's public profile endpoint what it is called, so its name is set in one place; while ward does not answer, bell shows the ID.

An app has these settings, on its settings page in the console:

| Setting | Meaning |
|---|---|
| On or off | An app that is off sends nothing: its keys and its users' tokens are refused, and what waits is `skipped` |
| Default language | For users who chose none. A template must be complete in it to be published |
| Categories | Its own besides `security`, `billing` and `approvals`. Opt-outs and quiet hours do not hold for a required one |
| Limits | How much goes out on a channel per recipient or for the whole app, in a window; see [Delivery](#delivery) |
| ward key | One of the app's `sk_` keys at ward, with which bell looks up users' addresses and devices, and who may approve. ward is asked whether it is the app's before it is saved. It needs `ward.address` |
| Backend keys | `bk_` keys, up to 20. bell shows a key once, when it is made, and keeps its SHA-256. An admin key may also edit the app's templates |

Here, an app that was used can be turned off but not deleted: its users still have their inboxes, which must go when ward deletes them, or [with the app](#when-ward-deletes-a-user) when ward deletes that.

## Channels

Each app sets up the channels that it needs, in the console. An administrator can change a channel, turn it off, send a test, go back to one of the last 10 versions, or delete it.

| Channel | Needs | Address |
|---|---|---|
| `email` | An SMTP server | `recipient.email`, else the user's verified email |
| `sms` | One of `aliyun`, `tencent`, `twilio` | `recipient.phone`, else the user's verified phone. `countries` limits the calling codes |
| `push` | APNs, FCM or WNS, as in lark, and the app's ward key | The push tokens of the user's open sessions, from ward. Tokens a push service no longer takes are unregistered at ward |
| `inbox` | Nothing; it is on in a new app | The user's inbox in bell |
| `webhook` | A URL and a `whsec_` secret, which the console makes | The app's endpoint gets a `notification` event with the worded texts |
| `wecom`, `dingtalk`, `feishu`, `wechat` | See [below](#chat-channels) | What the recipient names |

Through the API, settings are names and values, both text. Secrets, marked *, go in a field of their own and come back only as a hint of how they end:

| Channel | Settings |
|---|---|
| `email` | `addr` (host:port), `security` (`starttls`, the default, `tls` or `none`), `from`, `username`, `password`*, `timeout`, `local_name` |
| `sms` | `aliyun.access_key_id`, `aliyun.access_key_secret`*, `aliyun.sign_name`, `aliyun.region_id`, `aliyun.endpoint`; `tencent.secret_id`, `tencent.secret_key`*, `tencent.sdk_app_id`, `tencent.sign_name`, `tencent.region`, `tencent.endpoint`; `twilio.account_sid`, `twilio.username`, `twilio.password`*, `twilio.from`, `twilio.messaging_service_sid`, `twilio.status_callback`, `twilio.auth_token`*, `twilio.endpoint`; `countries`, such as `+86, +65` |
| `push` | `apns.team_id`, `apns.key_id`, `apns.key`*, `apns.topic`, `apns.push_type`, `apns.token_refresh`, `apns.development`, `apns.endpoint`, and the same under `apns_sandbox`; `fcm.credentials`*, `fcm.project_id`, `fcm.channel`, `fcm.validate_only`, `fcm.endpoint`; `wns.tenant_id`, `wns.client_id`, `wns.client_secret`*, `wns.token_url`, `wns.scope`; `ttl` |
| `webhook` | `url`*, `secret`*, `previous_secret`*, which signs too while the endpoint moves to a new one, and `events` |
| `wecom` | `corp_id`, `agent_id`, `secret`*, `endpoint`, `groups.<name>.url`* |
| `dingtalk` | `client_id`, `client_secret`*, `robot_code`, `endpoint`, `groups.<name>.url`*, `groups.<name>.secret`* |
| `feishu` | `app_id`, `app_secret`*, `endpoint`, `accounts_endpoint`, `groups.<name>.url`*, `groups.<name>.secret`* |
| `wechat` | `app_id`, `app_secret`*, `endpoint` |

- **Saving** checks the settings, makes a new version and puts it to use. `SaveChannel` takes the `revision` that was read, and fails with `BELL_SETTINGS_CHANGED` when somebody changed the channel since. It lists all settings; secrets are either new or named in `keep_secrets`.
- **A secret stays with its server.** When the address that it is sent to changes, such as the mail server's, it must be entered again. Otherwise whoever may change a channel could have the stored password sent to a server of their own.
- **Internal networks are out of reach.** bell connects only to public addresses, for every channel, and checks the address that a name resolves to when it connects, not only when the channel is saved. An IP address in an unusual form, such as `127.1` or `0x7f000001`, is refused when it is saved. To use a mail server of your own network, list it in the configuration file, which the console cannot change: `channels.allow_networks = ["10.1.2.3/32"]`.
- **A test** sends one real message with the saved settings, also while the channel is off, and answers with the provider's words. It counts towards the limits.

Aliyun and Tencent Cloud send a provider template with parameters: set the template's `sms.template` to the provider's template ID and `sms.params` to the data keys in order. Twilio sends the worded text.

### Chat channels

A chat message goes to a person, by the ID that the caller gives, or to a group through a robot that the channel's settings name. A notification names a person or a group on each channel, not both:

| Channel | Person | Group | Provider |
|---|---|---|---|
| `wecom` | `recipient.wecomUserId`, the member's `userid` | `recipient.wecomGroup` | The company's own app: `corp_id`, `agent_id`, `secret`. Groups: message push (group robots) |
| `dingtalk` | `recipient.dingtalkUserId`, the member's `userId` | `recipient.dingtalkGroup` | The company's own app with a robot: `client_id`, `client_secret`, `robot_code`. Groups: custom robots |
| `feishu` | `recipient.feishuOpenId`, the member's `open_id` for this app | `recipient.feishuGroup` | The company's own app with a bot: `app_id`, `app_secret`. Groups: custom robots. Lark with its `endpoint` and `accounts_endpoint` |
| `wechat` | `recipient.wechatOpenid`, else the openid that ward has | None | A verified Official Account with template messages: `app_id`, `app_secret` |

ward knows no WeCom, DingTalk or Feishu IDs, so without a named one these channels are `skipped` with `no_address`, and a fallback takes over. ward does know the WeChat openid of a user who signed in inside WeChat with the same Official Account; with the app's ward key, bell asks for it when the notification may go by `wechat` and names none.

A group robot is added under a name, such as `ops`, by which backends then call it: `recipient.feishuGroup = "ops"`. It takes the robot's URL and, when the robot checks a signature, its secret; WeCom's robots have none.

- **Texts.** `wecom`, `dingtalk` and `feishu` send the template's `text` part as a plain-text message. A value of the data cannot mention anyone or hide a link: `<`, `>` and `](` in it are rewritten. The text itself may use the platform's tags. A text over the platform's limit (2048 bytes in WeCom, 20 KB to a Feishu robot, 150 KB to a person in Feishu) is refused, so that a fallback sends all of it.
- **WeChat** words its templates itself: the template's `wechat` setting names one and the data key of each keyword. A `thing` over 20 characters is cut with an ellipsis; another keyword over its limit is refused, as is a missing value.
- **Preferences.** Opt-outs and quiet hours of `recipient.userId` hold for these channels as for push. A notification that names no user has none.
- **Access tokens** are kept until shortly before they expire; deliveries at the same time share one request for a token. One that the platform ended early is replaced once within the delivery. Credentials that a platform refuses fail the delivery and are not tried again for a minute, since WeCom blocks an address that keeps trying.
- **Rate limits** that the platforms document are kept across replicas: 20 messages a minute per robot in WeCom and DingTalk, 5 a second and 100 a minute in Feishu, 30 a minute and 1000 an hour per person in WeCom, 5 a second per person in Feishu. A message over one is tried again later, which counts towards `delivery.max_attempts`. The app's limits may be lower, which throttle.
- **Errors.** Busy, rate-limited and network answers are tried again; any other code of the platform, such as an unknown user or a robot's failed security check, ends the delivery as `refused` with the code in its error.
- **Duplicates.** After a lost answer a message is sent again with the same ID, which Feishu drops for an hour when it goes to a person, WeChat for ten minutes, and DingTalk's group robots too. The others take no such ID; see [Limitations](#limitations).

A robot's URL is its credential: bell keeps it out of its logs, errors and API, which show only the group's name.

### SMS delivery reports

A text stays `sent` until its provider reports on it; then it becomes `delivered`, or `failed` with `undelivered`, which emits `delivery.finished` and starts the template's fallback channel.

- **Aliyun** and **Tencent Cloud** are polled every `reports.every` (1m) for texts sent in the last `reports.window` (48h), `reports.batch` (100) at a time: Aliyun with `QuerySendDetails`, Tencent Cloud with `PullSmsSendStatus`, which needs pull mode for status reports enabled in its console, pulling again while a pull comes back full, up to 1000 reports a poll. Their push callbacks are not signed, so bell does not take them.
- Each poll goes on from the last text the previous one asked about, and starts over from the oldest once it has asked about the newest, so texts that never get a report do not keep newer ones waiting. A text the provider cannot answer for, or a report bell cannot record, is logged and does not stop the others.
- **Twilio** is polled the same way, unless the channel sets `twilio.status_callback`. Then Twilio posts each status to that URL, which must reach bell's internal listener at `POST /hooks/sms/twilio/<app id>`, and bell checks its `X-Twilio-Signature` against that exact URL with the account's auth token: `auth_token`, or `password` when signing in with the account SID. A callback that is not signed gets 403.

## Templates

A template has a category, the channels it goes to, the channel that takes over when one cannot deliver, and texts by language and channel. bell comes with those of ward's texts, till's billing notices, coffer's approvals and the reports of lark and murmur, in English and Simplified Chinese. They are part of the program, since what fills them in is, too. Each app writes its own in [the console](#the-console), or through `TemplateService` with one of its admin keys, and may replace a built-in one with a template of the same name. An admin key can also do what the app's other keys can, and sees only its own app's templates.

| Call | HTTP |
|---|---|
| Create a draft | `POST /v1/templates` |
| Read a template with its draft; list the app's | `GET /v1/templates/{name}`, `GET /v1/templates` |
| Replace the draft of a `revision` | `PUT /v1/templates/{name}` |
| Preview the draft or a version with sample data, in a locale | `POST /v1/templates/{name}:preview` |
| Publish a `revision` as the next version | `POST /v1/templates/{name}:publish` |
| Make an earlier `version` live again, or none with `0` | `POST /v1/templates/{name}:rollback` |
| Read the published versions | `GET /v1/templates/{name}/versions`, `GET /v1/templates/{name}/versions/{version}` |

```sh
curl -s localhost:8080/v1/templates -H "Authorization: Bearer $BELL_ADMIN_KEY" -H "Content-Type: application/json" -d '{
  "name": "order.shipped",
  "content": {
    "category": "orders",
    "channels": ["CHANNEL_INBOX", "CHANNEL_PUSH"],
    "fallbacks": [{"channel": "CHANNEL_PUSH", "fallback": "CHANNEL_EMAIL"}],
    "texts": [
      {"locale": "en", "channel": "CHANNEL_INBOX", "title": "Order {order} shipped"},
      {"locale": "zh-CN", "channel": "CHANNEL_INBOX", "title": "订单 {order} 已发货"},
      {"locale": "en", "channel": "CHANNEL_PUSH", "title": "Order {order} shipped"},
      {"locale": "en", "channel": "CHANNEL_EMAIL", "subject": "Order {order} shipped", "text": "It is on its way."}
    ]
  }
}'
# {"name":"order.shipped","revision":"1","liveVersion":0,"problems":[],…}
```

- **Precedence.** Once a version is live, it takes the place of the built-in template of the same name for that app: its category, channels, fallbacks and all its texts. Nothing is merged; a text it lacks in a locale comes from its own default locale. Without a live version, the built-in one words the app's notifications, if there is one. Other apps are not affected.
- **Drafts.** A draft may be unfinished and words nothing. `problems` lists what keeps it from being published: a category that the app does not have, or a reachable channel that is not worded in the app's default language. Each change raises its `revision`; an edit or publication of an older one fails with `BELL_TEMPLATE_CHANGED`, so that two editors cannot overwrite each other, nor one publish what they did not preview.
- **Versions** are numbered from 1 and never change. Publishing a revision again makes no second version, and a rollback leaves the draft alone. A version keeps the default language that the app had when it was published.
- **In flight.** `Send` binds a notification to the version live at that moment, `templateVersion`, 0 for a built-in one. Its planning, retries and fallbacks keep it, whatever is published meanwhile.
- **Replicas** read which version is live from PostgreSQL at each `Send`, so a publication or rollback holds for the next one on every replica.
- An email with an `html` part is sent as `multipart/alternative` with its text; data in the HTML is escaped, so a value such as `<b>` shows as written. A webhook carries its own texts, else the inbox's, else push's.
- A preview's `html` is what the template says, with the data escaped: show it in a sandboxed frame.

An app has at most 500 templates of 256 KiB each. A text that its data would make larger than 1 MiB is refused.

## Preferences

Each user has preferences, which they set with their ward token and backends set for them:

- `locale`: the language of their notifications.
- `optOuts`: categories they do not want, on one channel or, without a channel, all.
- `quietHours` with `timeZone`: push, text and chat messages wait until the hours end. Spans across midnight, such as 22:00 to 07:00, work. The user's wall clock decides, also when it changes for daylight saving time: hours that end at a skipped time end at the change, and an hour that is repeated is quiet both times.

<p align="center"><a href="https://images.luminyra.dev/luminyra/github/bell/demo.webp"><img src="https://images.luminyra.dev/luminyra/github/bell/demo.webp" alt="An optional offer arrives at 23:30 during quiet hours from 22:00 to 07:00. Inbox delivery is queued immediately, push waits until 07:00 and email is skipped because the user opted out." width="760"></a></p>

## Delivery

Notifications are planned and delivered from a transactional outbox in PostgreSQL: work staged in the transaction that stores it, relayed after it commits, and retried with backoff from `delivery.retry_delay` to `delivery.max_retry_delay` up to `delivery.max_attempts`, after which the delivery fails with `error`. While ward does not answer, a notification with an `expireTime` counts no attempts: bell asks again within a minute each time until it expires. The app's limits are counted in PostgreSQL across replicas, such as 5 texts an hour per recipient, or 1000 emails a minute for the app.

Each delivery carries a version, so that when the relay, a provider's report and a webhook's outcome race to end it, only the first is recorded and only one fallback is planned; a duplicate report is ignored.

A delivery over a limit is `throttled` and not retried. Webhooks go through hail's queue with its own retries for `webhooks.lifetime`. Notifications are kept for `retention.notifications` read inbox items for `retention.read_inbox`, and the records of [ward's mail](#mail-for-ward) for `retention.ward_mail`.

## The inbox

The inbox channel stores an item per notification. Users call the inbox API with their ward access token, or through [quay](https://github.com/luminyra/quay) with its signed identity; backends call it with their key and the user in the `Bell-User-Id` header.

| Call | HTTP |
|---|---|
| List, newest first, paged, optionally unread only | `GET /v1/inbox` |
| Unread count | `GET /v1/inbox:unreadCount` |
| Mark items read | `POST /v1/inbox:markRead` |
| Mark all read, optionally up to a time | `POST /v1/inbox:markAllRead` |
| Preferences | `GET` and `PUT /v1/preferences` |

An item that asks for something until a time has an `expireTime`, and once that is settled a `closeTime` and an `outcome`: show it then as done. Today those are the requests of [coffer](#approval-notices-from-coffer), and the [reports](#reports-from-lark-and-murmur) of lark and murmur, which have no `expireTime`: they wait until they are settled.

## Texts for ward

ward sends no text messages itself: it posts them to its `sms.url`. Point it at bell's internal listener and give both the same secret:

```toml
# ward.toml
[sms]
url = "http://bell.internal:9100/hooks/ward/sms"
secret = "whsec_…"
```

```toml
# bell.toml
[ward.texts]
path = "/hooks/ward/sms"
secrets = ["whsec_…"]
```

bell verifies each post, then sends `sms.code` with the `ward.sms.code` template and `sms.notice` with `ward.sms.notice`, in the language of ward's request, through the SMS provider of the app named in the post, until the code expires. ward's retries carry the same webhook ID and send nothing twice. A code is shown to nobody, neither by `GetNotification` nor in the console, an event or a provider's error, and is deleted within `retention.every` (an hour) of its expiry; until then a text that failed can be sent again. It goes to the recipient alone: if a template of yours for `ward.sms.code` names the `webhook` or `inbox` channel, that delivery is skipped as `not_allowed`. Posts for apps that bell does not serve are acknowledged and dropped.

## Mail for ward

ward can send its own mail through an SMTP server, or hand it to bell. With bell, one place holds the mail server's credentials and shows what became of each mail:

```toml
# ward.toml
[mail]
transport = "bell"

[mail.bell]
url = "http://bell.internal:9100/hooks/ward/mail"
secret = "whsec_…"
```

```toml
# bell.toml
[ward.mail]
secrets = ["whsec_…"]
app = "platform"         # the app whose email, set up in the console, sends it
```

ward words the mail, with its own templates and languages; bell sends it as it is, from the address of `app`, under which it is recorded for every ward app. Set up the app and its email in the console before you turn ward over. `app` cannot be `console.app`.

- **What bell answers.** `204` for a mail it has stored, now or before, and for one that expired; `401` for a request that ward did not sign within the last five minutes, `500` when it cannot store the mail or `app` has no email that can be used, and `503` while it starts, after all of which ward tries again; `413` over 128 KiB and `422` for a mail that can never be sent, which ward gives up. A request repeated with the same webhook ID sends nothing twice.
- **Links and codes.** A mail with a link or a code (`ward.mail.link`, `ward.mail.code`) lets whoever reads it into the account. Its subject and text are sealed with [the key of `secrets`](#secrets), appear in no log, event or API, and are deleted in the transaction that ends the mail, whether it was sent, failed or expired. So it cannot be sent again: have ward send a new one. The stored text opens only for the address that ward named. Notices (`ward.mail.notice`) hold no secret and are kept as they are.
- **How long.** What tells who changed a password or an address, and when, is deleted after `retention.ward_mail`, a week by default, sooner than other notifications.
- **Expiry.** A link or code that expires while it waits is not sent. To carry mail over a longer outage of the mail server than the few minutes of the default, raise `delivery.max_attempts`: each try waits at most `delivery.max_retry_delay`.
- **Only ward sends them.** Backends cannot name these templates, no template replaces them, and the app's limits do not hold them back: ward limits its own mail, per address. For the total there is `ward.mail.alert`, such as `{ limit = 100, window = "1h" }`: above it bell logs an error, once per window, and sends the mail all the same.

The mail server gets a mail twice only if bell stops between the server's answer and recording it.

## Billing notices from till

[till](https://github.com/luminyra/till), the payment service, publishes its events to NATS JetStream. With `till.enabled`, bell consumes them from till's stream on bell's `nats`, once across its replicas, and tells the customer, a user of the ward app of the same ID, through the built-in templates of the `billing` category:

| till event | Template | Data |
|---|---|---|
| `payment.succeeded`, `invoice.paid` (not a free invoice) | `till.payment.receipt` | `amount`, `currency`, `description`, `payment`, `purpose`, `reference` |
| `refund.succeeded` | `till.refund.succeeded` | `amount`, `currency`, `description`, `payment`, `refund` |
| `invoice.payment_failed` | `till.invoice.payment_failed` | `amount`, `currency`, `plan`, `url` (the invoice's page), `next_attempt`, `invoice`, `subscription` |
| `subscription.trial_ending` | `till.subscription.trial_ending` | `plan`, `trial_end`, `subscription` |
| `subscription.canceled` (not one that never started) | `till.subscription.canceled` | `plan`, `subscription` |

```toml
[nats]
url = "nats://nats:4222"     # the NATS that till publishes to

[till]
enabled = true
# stream = "TILL_EVENTS"         # till's events.stream
# subject_prefix = "till.events" # till's events.subject_prefix
# group = "bell"                 # the durable consumer of bell's replicas
# events = ["invoice.*", "subscription.*"]   # default: all of the table
```

Amounts are written in the currency's major unit, as Stripe counts its decimals: 1999 USD is `19.99`, 1500 JPY is `1500`. Dates are days in UTC. The templates go by email, push and the inbox, in English and Simplified Chinese; a template of the app's own of the same name rewords them or changes their channels, and users may opt out of `billing`. Each event sends one notification, keyed `till:<event ID>`, so redeliveries send nothing twice. Events of apps bell does not serve are dropped. An event bell cannot accept, as while its database is down, is redelivered after a second, doubling up to five minutes, 100 times in all, about eight hours; then it is logged and dropped, since till's stream has no subject for dead letters. bell runs without the stream, and subscribes again after it was deleted. `description` is the payment's description, else the plan of a subscription's payment, else its reference.

## Approval notices from coffer

[coffer](https://github.com/luminyra/coffer), the broker of credentials, holds some invocations until a person approves them. With `coffer.enabled`, bell reads its events from its JetStream stream on bell's `nats` and tells those concerned, in the `approvals` category, by email, push and the inbox, in English and Simplified Chinese:

| coffer event | Template | To |
|---|---|---|
| `approval.requested` | `coffer.approval.requested` | Those who may approve |
| `approval.approved` | `coffer.approval.approved` | Whom the request is for |
| `approval.denied` | `coffer.approval.denied` | Whom the request is for |
| `approval.expired`, undecided | `coffer.approval.expired` | Whom the request is for |
| `approval.expired`, approved but not run in time | `coffer.approval.unused` | Whom the request is for |
| `approval.canceled` | none | Nobody: whom it was for is gone, and the request closes in the inboxes |

```toml
[coffer]
enabled = true
# stream = "COFFER_EVENTS"         # coffer's events.stream
# subject_prefix = "coffer.events" # coffer's events.subject_prefix
# group = "bell"                   # the durable consumer of bell's replicas
# check_every = "1m"               # how often what no event closes is closed
```

- **Who may approve** is not in the event, which names the grantor alone. For a credential of an organization, bell asks ward, with the app's ward key, for the members with the role `credential_admin`, and leaves out accounts with the role `agent`, as coffer does. When there is none, nobody is told, and the log warns: the grantor may be someone who may not see what is asked. Only without a ward key, when bell cannot ask ward, does it ask the grantor. Before each delivery, such as one that quiet hours or a failure put off, it asks ward again, and does not send to who may no longer decide. For a person's own credential it asks the grantor, who is that person.
- **Whom the request is for** is the owner of the machine that asked, or the account that did; a machine that an organization owns has nobody to tell. Who denied or approved their own request is not told of it.
- **What a notice says**: the action, the credential's name, the deadline and coffer's link. Never a secret, a token, a parameter or who else is involved. The data are `action`, `effect`, `credential`, `expires`, `url` and `invocation`.
- **Once it is settled**, what was not yet sent of a request is not sent any more, and its inbox items change: they get a `closeTime` and an `outcome`, `approved`, `denied`, `expired`, `canceled`, or `superseded` when asked again, and the words of `coffer.todo.<outcome>`. Every `check_every`, with or without an event, bell closes the requests whose time is over as `expired`, and those of people who no longer manage the organization's credentials as `withdrawn`, for them alone. A denial that withdraws an approval counts. A request that comes after its outcome is not sent. Mail and push messages already sent cannot change, so they name the deadline.

Events may come twice and in any order. An event of an app that bell does not serve is dropped; one that bell cannot handle, as while its database is down, comes again for about eight hours. While ward does not answer, a request waits until it expires, whether bell is still to ask who may approve or already to deliver the notices; the notice of an outcome waits for up to a day. Users may opt out of `approvals`, and a template of the app's own of the same name rewords one.

## Reports from lark and murmur

Users report messages in [lark](https://github.com/luminyra/lark), and posts and comments in [murmur](https://github.com/luminyra/murmur). With `lark.enabled` and `murmur.enabled`, bell reads the reports from their JetStream streams on bell's `nats` and tells those who may settle them, in the `reports` category, by email, push and the inbox, in English and Simplified Chinese:

| Event | Template |
|---|---|
| lark's `report.created` | `lark.report.created` |
| murmur's `report.created`, the first of a post or a comment | `murmur.report.post`, `murmur.report.comment` |
| `report.settled` of either | none: the to-do closes, with the outcome `dismissed`, `upheld`, or `canceled` when the author was deleted |

```toml
[lark]
enabled = true
# roles = ["lark.admin"]           # lark's console.admin_roles
# url = "https://console.example.com/#/lark/apps/{app}/reports/{report}"
# stream = "LARK_EVENTS"           # lark's events.stream
# subject_prefix = "lark.events"   # lark's events.subject_prefix
# group = "bell"

[murmur]                           # the same, with murmur.admin and MURMUR_EVENTS
enabled = true
```

- **Who is told.** The users of `console.app` who hold one of `roles` there: lark, murmur and bell must name the same `console.app`, as [deck](https://github.com/luminyra/deck) asks. Those who may only look are not told, as they cannot settle anything. Each is told once of a report, whatever roles and apps they have, and once of everything that waits for the same post.
- **Set it up** by adding the console's app in the console, with a read-only key of it from ward; see [below](#the-app-of-the-console). Its inbox works at once. Set up its email or push to have those too. Until then, and while nobody has a role, ward does not answer or ward refuses the key, such as one that was revoked, reports wait without end, and the log says why. Of a refused key the console says so too, on the overview and the app's settings; once it has another, everything that waited is told.
- **What a notice says**: the app, the kind of report and a link, if `url` is set. Never what was reported, by whom, or who wrote it: that is on lark's or murmur's page, which records who looks. The data are `app`, `kind`, `report`, its ID, and `url`, and bell refuses a notice with any other.
- **Without end.** A to-do stays until the report is settled, also past `retention`. Then nothing more of it is sent, and the words change to `lark.todo.<outcome>` or `murmur.todo.<outcome>`. Every `coffer.check_every` it closes as `withdrawn` for those who hold none of the roles any more, or whom ward has disabled. Before each delivery bell asks ward again.
- **Who gets the role later** is told of what is reported from then on, not of the reports that are open already. A to-do that closed as `withdrawn` stays closed when its user has the role again, or is enabled again. Both find the open reports in lark's and murmur's own consoles, which have all of them.
- **What can be turned off.** Under *To-dos* each operator turns off the email and the push about reports for themselves, by `PUT /v1/admin/inbox/notices`. The to-do itself cannot be turned off.

### The app of the console

Operators find what waits for them under *To-dos* in bell's console, by `GET /v1/admin/inbox`. It is their own list and nobody else's, so it needs no role in bell: somebody with `lark.admin` alone sees it, and nothing else of bell.

bell did not serve `console.app` before, and serves it in this way alone, because of what the app is. **Whoever is its backend can give its users any role, and so make anybody an operator of every service whose console signs in to it.** So that no such backend comes to be:

- **It has no keys.** bell makes none for it and takes none that the database has. Only the platform's services tell its users something, by their events.
- **Its key at ward only reads.** bell asks ward what a key is before it saves it, and refuses one that does more. A full key that is in the database from before is not used. Whoever got into bell could read the operators' addresses, and make nobody one.
- **`InboxService` does not know it.** Tokens of operators work in `AdminService` alone.

An admin of bell is not an operator of everything, and yet chooses the servers that the channels of this app send to. **Whoever sets up a channel can read what goes through it.** A sign-in code that ward texted by way of such a channel would let them sign in as somebody else. So bell sends nothing for the app but what is on a list, [internal/application/operators](internal/application/operators/operators.go), and refuses all else, wherever it comes from:

| | Allowed | Everything else, such as |
|---|---|---|
| Notices | `lark.report.created`, `murmur.report.post`, `murmur.report.comment`, each from its own service, and the inbox test `bell.test` | ward's texts, till's and coffer's notices, what a backend sends, a source that is new and not on the list |
| Data | `app`, `kind`, `report`, `url` | Any other value |
| Recipient | A user of the app | An address, a phone number or a group that somebody names |
| Channels | Inbox, email, push | SMS, webhook, WeCom, DingTalk, Feishu, WeChat: they cannot be set up, tested or turned on, and one that the database has is not used |
| Words | bell's own templates | Templates of the app, which could lead operators to another page |

The mail server that a bell admin sets up therefore sees which app something was reported in, the kind of report, its ID, the link, and the operators' addresses. It sees no codes: ward sends its own mail, by its own SMTP server. With ward's `sms.url` pointed at bell, bell drops a text to a user of `console.app` and logs a warning, so operators cannot sign in by text message: let them use a password, a passkey or an authenticator app.

Other apps may have a read-only key too, and it is enough for all that bell does but one thing: a push token that a push service no longer takes is then not unregistered at ward, and stays until its session ends.

## When ward deletes a user

bell hears of the users and machines that ward deletes with `[ward.events]`, over NATS JetStream, or `[ward.webhook]`, on the internal listener, or both. Without either it warns at startup, and what it has of them stays.

```toml
[ward.events]                      # on bell's nats
enabled = true
# stream = "WARD_EVENTS"           # ward's nats.stream
# subject_prefix = "ward.events"   # ward's nats.subject_prefix
# group = "bell"                   # the durable consumer of bell's replicas

[ward.webhook]                     # http://<bell>:9100/hooks/ward
# path = "/hooks/ward"
secrets = ["whsec_…"]              # of a webhook with the events of every app
app_secrets = { "<app>" = ["whsec_…"] }   # or of the app's own webhook
```

Point the webhook at `user.deleted` and `machine.deleted`. An app's own secret speaks for that app alone. Both ways may bring the same deletion, more than once and in any order, and events of apps that bell does not serve are ignored.

In one transaction bell deletes what is in the first rows of the table and marks the user as deleted. From then on whatever is for them is refused with `BELL_USER_DELETED`: a new notification, preferences, a delivery sent again; and work that was under way leaves nothing behind. A message that was with a provider at that moment may still arrive, which the log says by the delivery's ID.

| Where | What it has of a user | When ward deletes them |
|---|---|---|
| `notifications`, `deliveries` | User ID, addresses, the data of the text, provider errors | Deleted, whatever their state, when they name the user. Those to a bare address name nobody, and are kept for `retention.notifications`, or those of [ward's mail](#mail-for-ward) for `retention.ward_mail` |
| `inbox_items` | User ID, title, body, data | Deleted |
| `preferences` | User ID, language, time zone, opt-outs | Deleted |
| `bell_webhooks` | Events and messages that wait for the app's endpoint | Deleted |
| `bell_events` | Events that wait for NATS, or were published | Deleted |
| `bell_outbox` | IDs of notifications and deliveries, and of errors the channel alone: a provider's words are in `deliveries` | Kept until done, then for `delivery.retention`; work without its notification does nothing |
| `bell_limits` | A digest of the address | Kept until the limit's window ends |
| `test_sends` | A digest of the address; a provider's error | Kept for `retention.notifications` |
| `closed_threads` | IDs of coffer's invocations, no user | Kept for `retention.notifications` |
| `bell_audit` | IDs of operators, and of the notification sent again; masked addresses; the operator's IP address, and the name of their MCP client | Kept for `retention.audit`: nothing in it can be changed |
| `apps`, `app_keys`, `channels`, `channel_versions` | IDs of the operators who made a key or saved a channel | Kept as long as the app, the key or the version is |
| `deleted_users` | The SHA-256 of the app and the user ID | Kept for good: it is what refuses them |
| NATS, the `BELL_EVENTS` stream | User ID, the title and body of inbox items | Kept for the stream's age, `events.max_age` when bell made it, 7 days by default: titles and bodies stay for up to that long after the deletion. bell cannot delete by user from it; set a shorter age if that is too long |
| The log | IDs; a provider's error may repeat an address | Kept as long as you keep logs |

Push tokens are ward's; bell reads them for each delivery and stores none. ward's event has the user's ID and no address, so what bell cannot tell to be about the user stays: a notification sent to their email address or number without their user ID, until `retention.notifications` ends, 30 days by default; their name in the data of a notification to somebody else, or in a template. So do backups of the database, for as long as you keep them.

**When ward deletes an app**, with `app.deleted`, bell asks ward whether the app is gone, and then deletes everything of it: first the app with its keys, channels and templates, so that from then on nothing is taken or sent for it, and then its notifications, deliveries, inboxes, preferences and waiting webhooks. What the table says is kept for a time is kept here too: `bell_audit`, which has it as `app.delete` by `ward`, `bell_outbox`, `bell_events`, `bell_limits`, `deleted_users` and the stream. The event comes over NATS, and to a webhook of ward's own configuration, whose secret goes in `ward.webhook.secrets`; the app's own webhook at ward cannot hear of it. An app whose templates word ward's mail for others (`ward.mail.app`) takes that along. bell may also have missed the event, as when it was down for longer than ward's stream keeps it, 7 days, or hears of none: every hour, each replica asks ward which of the apps it still has, and one that is missing for 24 checks in a row, about a day, goes in the same way. The first miss is logged as a warning with the app, and a restart starts the count again. While ward does not answer, nothing counts, and when most apps are missing, or the console's own app, nothing is removed and the log has an error each time: ward may then be the wrong one, or run on old data.

**Deletions that bell never heard of**, from before you turned either on or during an outage longer than ward keeps its events, leave what bell has. Find them with

```sh
bell user delete APP -config bell.toml                # says who would go, and what of them
bell user delete APP -yes -config bell.toml           # looks again, and deletes it for good
bell user delete APP ID... [-yes] -config bell.toml   # only these; the flags come after the IDs
```

It can run while bell does. It asks ward about every user and machine that bell has something of, but those it has already handled, and does what the event would have done. bell, till, coffer and mast share [the rules](https://github.com/luminyra/ward/tree/main/sdk#users-deleted-unheard):

- It needs the app's ward key, set in the console, and `ward.address`, and ends with an error without them. ward must confirm that the key is of this app.
- It asks ward's HTTP side beside `auth.jwks_url`, when that ends with `/.well-known/jwks.json`, else at `auth.issuer`.
- Deleted is only whom ward says it does not have. Whoever it gives no clear answer about is left alone, a disabled user is still there, and an ID that ward does not make is skipped. When ward knows nobody of the app, or 20 answers are unclear, nothing is deleted.
- When the newest of bell's users are missing at ward, it lists them and stops, unless their IDs are named: that is what a ward looks like that was restored from a backup, and whoever registered after it is not deleted. **Do not use `-yes` after such a restore**, nor with an address that is not production's ward, before you compared the lines, which say when each ID was made.
- An ID of which bell has no record is skipped, and not marked as deleted.

It ends with 0 when all was listed or deleted, 1 when somebody was left unsettled or it stopped, and 2 for a mistake in the arguments or the configuration. It does not know the user's addresses: notifications to a bare email address or number, which name no user, are deleted when `retention.notifications` ends, 30 days by default.

## Events

| Type | When |
|---|---|
| `inbox.created` | An item was added to an inbox, with the unread count |
| `inbox.updated` | What an item asks for was settled: its `outcome`, new words and `closeTime` |
| `inbox.read` | Items were marked read, with the unread count |
| `delivery.finished` | A delivery reached its final state |
| `notification` | A notification for the app's webhook channel (webhook only) |

With `events.enabled`, bell publishes them to NATS JetStream on `bell.events.<app>.<type>` in the `BELL_EVENTS` stream, which it creates, staged with the change in the same transaction. Each message carries the headers `Bell-Event-Type`, `Bell-App-Id` and `Bell-User-Id` besides dove's `Dove-Id`, the event's ID, and `Dove-Key`, the app and the user. An app's webhook takes the types picked in its channel's settings, such as `delivery.finished, inbox.*`. The types are in [`github.com/luminyra/bell/event`](event).

## Without NATS

NATS carries events and nothing that a notification needs, so bell starts and serves without it, and `/readyz` and its place in Consul do not depend on it. It connects once NATS is there, creates its stream, subscribes again, and publishes what waited in the outbox, in each user's order and within half a minute. Events of ward, till, coffer, lark and murmur wait in their streams, for as long as those keep them.

The log says `not connected to NATS yet`, `connected to NATS`, `disconnected from NATS` and `reconnected to NATS`, and `messaging.client.connected` (in Prometheus `messaging_client_connected{messaging_system="nats"}`) is 1 or 0: alert on it. An address or credentials that are wrong look the same as an outage, with the reason in the log; `bell check` cannot tell.

## The console

[Deck](https://github.com/luminyra/deck) includes bell's console in English and Simplified Chinese. Set `BELL_SERVER` in Deck to bell's HTTP service root.

| Page | What it shows and does |
|---|---|
| Overview | Deliveries sent, failed, pending and not sent by channel in the last 24 hours, 7 or 30 days, and what failed most |
| Notifications | Search by recipient (a whole user ID or address), template, state, channel and date; each notification's deliveries, attempts, errors and fallbacks; sending a failed or throttled delivery again |
| Templates | The app's templates and those that come with bell; an editor per locale and channel with a live preview and sample data; a test to an address; version history, differences, publishing and rollback |
| Preferences | What a user chose, to read only |
| Channels | A card for each channel: whether it is on, its success rate in the last 7 days, its last error, and a test. Its page has the settings with what each means, and the versions to go back to |
| App settings | The app's language, categories, limits, ward key and backend keys, and turning it off |
| Audit log | Who changed what, and when |

Use [Deck's ward app](https://github.com/luminyra/deck#the-app-at-ward) for `console.app`, grant operators the roles below in that app and turn on the API.

```toml
[console]
app = "01J9ZQ4M3V6B7N8P9R0S1T2U3W"            # Deck's ward app
admin_roles = ["bell.admin"]                  # the default
viewer_roles = ["bell.viewer"]                # the default
cors_origins = ["https://console.example.com"]
```

- **Who may do what.** Operators sign in with OpenID Connect (code and PKCE), and the browser calls `AdminService` with ward's access token of `console.app`. bell checks the token and its roles in that app at each call. A viewer may read; every call that changes something, a channel or a key above all, or sends a test, needs an admin role. Neither an app's keys nor its users' tokens work here, nor does an operator's token anywhere else in bell. An operator sees all of bell's apps, and may add one. Whoever signs in, with or without a role, sees [their own to-dos](#the-app-of-the-console). Without `console.app` there is no such API.
- **What is masked.** A viewer sees addresses as `a***@example.com`, in providers' errors too, and no values of a notification's data. An admin sees them, except the values of required categories, such as sign-in codes, and of categories no longer configured. A backend with a key reads the data of what it sent, but not [ward's codes](#texts-for-ward). User IDs and the names of group robots are not masked. Secrets are shown to nobody.
- **Sending again** plans a new delivery on the same channel, with the address and preferences that the user has now, and marks it `resendOf`. A delivery is sent again once, however often it is asked for; the new one can be sent again if it fails. It is refused for a notification that expired, or a user who cannot be reached or has opted out meanwhile.
- **A test** sends the saved draft, or a version, to one address by email, SMS or a chat channel. It counts towards `limits`, keeps to the allowed countries, is sent at most once per request, and leaves no notification.
- **The audit log** records each change with the operator's ward user ID, or the app whose admin key made it, in the same transaction, in a table whose rows cannot be updated ([wake](https://github.com/luminyra/wake)). A change of settings names the fields that changed, never their values. It holds no message content, and addresses only masked. Events are kept for `retention.audit`.

### For an AI

With `console.app` set, `/console/mcp` on `http.addr` serves the same operations as tools over MCP (Streamable HTTP), one for each method of `AdminService`, such as `list_apps` and `resend_delivery`. Deck's [MCP endpoint](https://github.com/luminyra/deck#mcp-operate-deck-from-an-ai) reaches it there; an MCP client of your own can too.

- **It is the operator's own access.** It takes the same token of `console.app`, and a tool call goes through the API above in the operator's name. Roles, masking, revisions and the audit log are the same. Whoever signs in may list the tools.
- **Nothing is asked twice.** A tool that deletes is marked destructive, and takes effect at once.
- **The audit log** has such a change with `mcp` and the client's name as the `user_agent` in `bell_audit`.

## Control plane and data plane

One process does two jobs:

| | Data plane | Control plane |
|---|---|---|
| What | `NotificationService`, `InboxService`, the relay that plans and delivers, the events of ward, till, coffer, lark and murmur, provider callbacks | `AdminService` under `/v1/admin/`, and `TemplateService` |
| Callers | Backends, users, other services | Operators; an app's admin key for its templates |
| Settings | Reads a copy in memory | Writes them to the database |

What goes wrong in the control plane does not stop sending:

- **Each replica sends with a copy of the settings in memory.** Once a second it reads one number that every change raises, and reads the settings only when that moved. The replica that made a change reads them at once.
- **When the settings cannot be read**, the copy stays in use, the log says so once, and bell looks again a second later.
- **When one channel or app is broken**, such as one whose secrets no longer open or whose row cannot be read after a change by hand, it alone goes on with the last settings that worked. The others are updated as ever, and the console and the log say why.
- **When it is broken as bell starts**, there are none from before, and only it stops. The deliveries of such a channel wait without counting an attempt, until the notification expires or, without an `expireTime`, for a day; then they are tried `delivery.max_attempts` times and fail. An app whose settings cannot be read takes no notifications meanwhile, with `BELL_APP_UNUSABLE` (HTTP 503), as its limits are not known. A save in the console repairs either.
- **Mistakes are refused** when they are saved, and `AdminService` takes a few calls at a time, so that it cannot use up the database connections.

bell is one process on purpose. Sending needs the database anyway, for the outbox and the inbox, so a second process would not keep it running through an outage; operators' calls are few and need no scaling; and another process means another identity and deployment. Split them when the console's API has to live in a network of its own, or when one bell is to manage several that cannot share a database. To keep the control plane away from clients, do not route `/v1/admin/` at the gateway that they use, or leave `console.app` empty in the replicas that serve them.

## Secrets

The secrets of channels and the apps' ward keys are in the database, sealed with AES-256-GCM by [seal/safe](https://github.com/luminyra/seal) and bound to where they belong: the app, the channel, the version, and the settings beside them. They open in no other row, and not when somebody who can write to the database, but has not the key, puts the address of a server of theirs beside them. After such a change enter them again. Of `bk_` keys bell keeps only the SHA-256. No API, log, error or audit event has them.

The key that seals them is in bell's configuration, not in the database:

```toml
[secrets]
key_file = "/run/secrets/bell-key"   # or key = "…": 32 bytes in base64, from bell keygen
key_id = "1"
```

- **Keep a copy of it**, apart from the database's backups: together they open every secret. Without it, channels and ward keys must be entered again; nothing else is lost.
- **To replace it**, make a new one with `bell keygen`, set it as `key` with another `key_id`, move the old one to `previous = { "1" = "…" }`, and restart every replica. At its start bell seals everything with the new key. A replica that still ran with the old key may have saved something meanwhile, so once all have the new one, restart one more time: when its log says `every stored secret is sealed with the current key`, the old one can go. Links and codes of [ward's mail](#mail-for-ward) that wait are not sealed again: keep the old key until they have expired, a day at most.

## API

gRPC on `grpc.addr` and HTTP/JSON on `http.addr`, from [api/proto/bell/v1](api/proto/bell/v1) and [api/proto/bell/admin/v1](api/proto/bell/admin/v1):

| Service | Methods | Callers |
|---|---|---|
| `NotificationService` | `Send`, `GetNotification` | Backends, with a `bk_` key |
| `TemplateService` | `CreateTemplate`, `UpdateTemplate`, `GetTemplate`, `ListTemplates`, `PreviewTemplate`, `PublishTemplate`, `RollbackTemplate`, `ListTemplateVersions`, `GetTemplateVersion` | An app's admin keys |
| `InboxService` | `ListInbox`, `GetUnreadCount`, `MarkRead`, `MarkAllRead`, `GetPreferences`, `UpdatePreferences` | Users with ward tokens or quay's identity; backends with a key and `Bell-User-Id` |
| `bell.admin.v1.AdminService` | What [the console](#the-console) does, under `/v1/admin/`, and [as MCP tools](#for-an-ai) at `/console/mcp` | Operators with ward tokens of `console.app` and a role |

Errors carry the domain `bell.luminyra.dev` and a reason: `BELL_INVALID_ARGUMENT`, `BELL_NOT_FOUND`, `BELL_UNKNOWN_TEMPLATE`, `BELL_TEMPLATE_EXISTS`, `BELL_TEMPLATE_CHANGED`, `BELL_NOT_RESENDABLE`, `BELL_FORBIDDEN`, `BELL_USER_DELETED`, `BELL_UNKNOWN_APP`, `BELL_APP_UNUSABLE`, `BELL_UNAUTHENTICATED`. Those of `AdminService` alone are `BELL_APP_EXISTS`, `BELL_APP_IN_USE`, `BELL_UNKNOWN_CHANNEL`, `BELL_UNKNOWN_KEY`, `BELL_SETTINGS_CHANGED`, `BELL_INTERNAL_ADDRESS`, `BELL_WARD_UNAVAILABLE` and `BELL_BUSY`.

## Go SDK

```go
import bell "github.com/luminyra/bell/sdk/go"

client, err := bell.Dial(bell.ClientConfig{Address: "bell.internal:9090", Key: os.Getenv("BELL_KEY")})
n, duplicate, err := client.Send(ctx, bell.Message{
	UserID: userID, Template: "order.shipped",
	Data: map[string]string{"order": order.ID}, IdempotencyKey: "order-shipped:" + order.ID,
})
unread, err := client.UnreadCount(ctx, userID)

handler, err := bell.Webhook{Secrets: []string{secret}, Events: bell.Events{
	DeliveryFinished: func(ctx context.Context, m event.Message[event.DeliveryData]) error { … },
}}.Handler()
```

See [sdk](sdk/go).

## Configuration

The configuration has what bell needs to start: the database, its listeners, ward, NATS and the key of its secrets. Apps, channels, limits and templates are in the database alone. Every setting is in [deploy/bell.toml](deploy/bell.toml) and can be set with a `BELL_` variable; `bell -h` lists them. With `BELL_CONSUL_KEY`, the configuration comes from Consul. Changes take effect on restart.

| Section | What it sets |
|---|---|
| `secrets` | [The key](#secrets) that seals secrets in the database: `key` or `key_file`, `key_id`, `previous` |
| `channels` | `allow_networks`: the internal networks that channels may reach |
| `auth` | ward's `issuer`, `jwks_url`, and quay's `gateway_secrets` |
| `console` | The API of [the console](#the-console), off until `app` names its ward app: `admin_roles`, `viewer_roles`, `cors_origins` |
| `till` | Notices of till's events: `enabled`, till's `stream` and `subject_prefix`, the consumer `group`, `events`, `concurrency` |
| `lark`, `murmur` | [Reports](#reports-from-lark-and-murmur): `enabled`, `roles`, `url`, the service's `stream` and `subject_prefix`, the consumer `group`, `concurrency` |
| `coffer` | [Notices of coffer's approvals](#approval-notices-from-coffer): `enabled`, coffer's `stream` and `subject_prefix`, the consumer `group`, `concurrency`, `check_every` |
| `ward` | ward's gRPC `address` (`host:port`, or `disc:///ward` with `discovery`), its `timeout`, `texts` for its `sms.url`, `mail` for its `mail.bell.url` (`secrets`, `app`, `alert`), and `events` and `webhook` for [the users it deletes](#when-ward-deletes-a-user) |
| `database`, `nats`, `events` | Storage and events |
| `delivery`, `webhooks`, `retention` | Relays, retries and cleanup; `retention` has `notifications`, `ward_mail`, `read_inbox` and `audit` |
| `reports` | How often, how far back and how many SMS delivery reports are polled |
| `http`, `grpc`, `internal`, `log`, `telemetry` | Listeners and observability through [obs](https://github.com/luminyra/obs) |
| `discovery` | Registers bell's gRPC `address` in Consul while it is ready, and resolves `ward.address = "disc:///ward"`, through [disc](https://github.com/luminyra/disc) |
| `identity` | bell's identity among the platform's services ([seal/workload](https://github.com/luminyra/seal/tree/main/workload)): both listeners serve mutual TLS as `spiffe://<trust_domain>/bell` and learn the calling service from its certificate or a service token; bell calls ward, and reads ward's keys, with its certificate, adding a service token with `tokens.client_secret` |

`bell check -config bell.toml` validates the configuration. `bell user delete` [catches up with deletions](#when-ward-deletes-a-user) that bell never heard of. `bell keygen` prints a key for `[secrets]`.

**From a configuration file with `[[apps]]`**, `[templates]` and `limits`, which bell no longer accepts, move them into the database once:

```sh
bell import old.toml -config bell.toml        # Says what it would move, and changes nothing
bell import old.toml -yes -config bell.toml   # Moves it, all or nothing
```

It moves apps, keys, which go on working, channels, limits, categories, and the templates with their locale files (`-templates DIR` when they are not where the old file says), as version 1 of each app's own. It refuses to run when the database has any app, and for templates with plural forms, which the database has none of.

Calls to ward carry the trace of the request, get `ward.timeout` as their deadline, retry idempotent methods that ward reports unavailable, and stop for a while when ward keeps failing; `resil.*` metrics record the retries and the breaker.

## Limitations

- Aliyun's and Tencent Cloud's delivery reports are polled, not pushed, so a text can stay `sent` for up to `reports.every` after it arrives; one still unreported after `reports.window` stays `sent`.
- A notification to a user of an app without a ward key gets only the inbox and webhook channels, unless it names an address.
- WeCom, DingTalk and Feishu reach only the people and groups that a notification names: ward has no IDs of theirs. Chat messages are plain text, without cards or Markdown, and stay `sent`: bell does not ask whether they were read.
- WeCom, DingTalk for messages to people, and Feishu's group robots take no ID that drops a repeated message, so one whose answer was lost may arrive twice.
- A burst far over a group robot's rate limit fails in part: a message is tried again only `delivery.max_attempts` times.
- WeChat sends template messages only to followers of the account, with templates approved for it. Subscription messages (订阅通知) and mini programs are not supported.
- Templates in the database cannot be deleted, only withdrawn with a rollback to version 0; and they have no plural forms, which the built-in ones have.
- Operators have their role for all of bell's apps, not for some of them. A role that ward takes away holds until the access token expires.
- A test whose process stops while the provider is asked, or whose provider times out or drops the connection, stays `TEST_STATE_UNKNOWN`: bell does not send it again, and cannot say whether it arrived. `error` says how the call ended, when bell knows.
- In a viewer's view of a provider's error, bell masks the recipient's addresses and whatever else looks like an email address or an international phone number; a name that a provider adds stays.
- The console's counts read the deliveries themselves, so they go back no further than `retention.notifications`.
- With `[identity]`, bell's listeners ask for a client certificate, which a browser has not: the console then needs a gateway in front of `/v1/admin/` that passes the `Authorization` header on.
- Quiet hours delay a delivery when it is planned; changing them later does not move it.

## Development

bell needs Go 1.27 and builds against the other Luminyra modules through the workspace's `go.work`, which the Makefile finds by itself.

```sh
make check        # Formatting, module, vet, go fix and caskvet checks; race tests with coverage
make integration  # Integration and end-to-end tests against a disposable PostgreSQL
make lint         # golangci-lint with .golangci.yml
make generate     # Regenerate the API bindings with buf
make run          # Run bell with deploy/bell.local.toml, or CONFIG=<file>
make image        # The bell:dev image, built from the workspace root
```

The use cases in `internal/application/notifications`, those of apps and channels in `internal/application/settings`, those of the templates in `internal/application/catalog`, and the console's own in `internal/application/console`, are [writ](https://github.com/luminyra/writ) commands and queries, one command per file, traced by otelwrit and logged by `writ.Log`. Each command runs in one transaction in which `writsql.CommitTo` hands its domain events to three sinks: an outbox for the work of the relay (`bell.plan`, `bell.deliver`) in `bell_outbox`, an outbox for the events above in `bell_events`, staged without writ's headers, and hail's queue for an app's webhook endpoint. The relay's jobs call ward and the providers outside any transaction, then run the command that records the outcome.

The provider tests check channel fields, secret flags and destinations against a local contract. To check the live form definitions from a sibling Deck checkout, run the following in bell.

```sh
BELL_CONSOLE_FORMS="$PWD/../deck/modules/bell/src/lib/channel-settings.json" go test ./internal/adapter/providers -run TestConsoleForms
```

The end-to-end tests run bell in process against PostgreSQL, an embedded NATS server and a fake ward, with fake mail, SMS and push providers. A backend uses the SDK, users call HTTP with ward tokens, ward posts its texts, and the app's webhook is the SDK's receiver.

## License

[MIT](LICENSE)
