# Changelog

All notable changes to this project are documented in this file. The format
is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this
project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- console: `/console/mcp` serves the console's API as MCP tools, for an AI that works as the operator who signed it in: every method of `AdminService`, with the operator's own token, roles and audit log. The audit log names the MCP client. It is on where the console is.

### Dependencies

- Requires `dock v0.3.2-0.20270102174245-3353e4b0f7b3` and `dock/prototools v0.0.0-20270102154130-1453c1c01ab1`.

## [0.15.2] - 2027-01-01

Released as `v0.15.2`.

### Fixed

- console: The preview of a built-in template that an app has not made its own is what bell sends. It no longer reports missing texts for an app whose default locale is neither `en` nor `zh-CN`.
- console: A test whose provider timed out or dropped the connection ends as `TEST_STATE_UNKNOWN`, with how the call ended in `error`, instead of as failed: it may have been sent. Asking again with the same request ID still sends nothing.

## [sdk/typescript 0.1.1] - 2026-12-31

Released as `sdk/typescript/v0.1.1`.

### Added

- clients: The TypeScript client is on npm: `npm install @luminyra/bell`.

## [0.15.1] - 2026-12-31

Released as `v0.15.1`.

### Security

- The one-time codes that ward has bell text (`ward.sms.code`) are shown to nobody. `GetNotification`, and the answer to a repeated `SendNotification`, leave the data of such a notification out; a provider's error no longer quotes the code; and the code is deleted once it expired. Failed texts can be sent again as before.
- `ward.sms.code` goes to no `webhook` or `inbox` channel, whatever a template of the app says: such a delivery is skipped as `not_allowed`.

### Dependencies

- Requires `tick v0.4.2`.

## [sdk/kotlin 0.2.0] - 2026-12-31

Released as `sdk/kotlin/v0.2.0`.

### Added

- clients: The Kotlin client is a Kotlin Multiplatform library for the JVM, Android and iOS.

### Changed

- clients: **Breaking** in Kotlin: `httpClient` is a Ktor `HttpClient` instead of an `OkHttpClient`, network failures are `kotlinx.io.IOException` (still `java.io.IOException` on the JVM and Android), and Android needs API 26.

## [0.15.0] - 2026-12-31

Released as `v0.15.0`.

### Dependencies

- Require `bell/sdk v0.6.0`, `coffer/sdk v0.4.0`, `dove v0.7.0`, `till/sdk v0.10.0`, `ward/api v0.11.1`, `ward/sdk v0.15.0`.

### Added

- An app that ward deleted without bell hearing of it goes too, once ward left it out of its answers for a day of hourly checks. Nothing is removed while ward does not answer, or when most apps are missing.

### Changed

- clients: A request takes at most 30 seconds, in Swift 30 seconds without data, plus the wait of a long poll. TypeScript waited without a limit; set `timeoutMs` for another one.

### Fixed

- The key of an app at ward may have spaces around it, as when it is pasted, and the name of a key must be valid UTF-8.
- clients: A response with an enum value newer than the client no longer fails in Swift or loses the value in Kotlin. Swift has `.unknown(String)`, so a `switch` needs a `default`. Kotlin enums are value classes with the same constants, whose `name` is what the server sent: `entries` and `valueOf` are gone, and a `when` needs an `else`.
- clients: Kotlin refuses an enrollment key with a service prefix, such as `berth_enroll_`, as TypeScript and Swift do.

## [sdk 0.6.0] - 2026-12-31

Released as `sdk/v0.6.0`.

### Added

- sdk: `sdk/admin` calls bell's operator API from a trusted backend, with the operator's Ward access token on each call through `AsOperator`.

## [0.14.2] - 2026-12-30

Released as `v0.14.2`.

### Fixed

- Check key ownership and read access in a single Ward lookup. Share operator authentication, admin concurrency limits, CORS and Consul configuration.

## [0.14.1, api 0.3.1, sdk 0.5.1] - 2026-12-29

Released as `v0.14.1`, `api/v0.3.1`, `sdk/v0.5.1`.

### Dependencies

- [`bell`](https://github.com/luminyra/bell/compare/v0.14.0...v0.14.1) updates its Go module dependencies, including `obs/otelcask v0.1.6`, `trans v0.8.1`, `trans/rest v0.7.1`, `veto v0.4.1`.
- [`api`](https://github.com/luminyra/bell/compare/api/v0.3.0...api/v0.3.1) updates its Go module dependencies, including `trans/rest v0.7.1`.
- [`sdk`](https://github.com/luminyra/bell/compare/sdk/v0.5.0...sdk/v0.5.1) updates its Go module dependencies, including `resil v0.8.1`, `trans/rpc v0.8.1`.

## [0.14.0] - 2026-12-28

Released as `v0.14.0`.

### Added

- **When ward deletes an app, bell deletes everything of it**: its keys, channels and templates at once, and then its notifications, inboxes and preferences. It hears of it over NATS with `ward.events`, or by a webhook of ward's configuration, and needs a ward that sends `app.deleted`. There is nothing to configure and no database change; apps deleted before are not found by it.

### Changed

- The standalone `web/` directory has been removed. Use the [bell management pages in Deck](https://github.com/luminyra/deck/tree/main/modules/bell).

## [0.13.0] - 2026-12-27

Released as `v0.13.0`.

### Changed

- Web console: the settings of an app are called App settings, and stand in the order that every console has: its status, what the service does for it, its webhook, the keys for its backends, its key at ward, and deleting it. An app is set up rather than added, as it is made at ward.
- Web console: a notification, a template and a channel open in a dialog over the list, each with an address of its own. The list keeps its filters and its place. What was typed there and not saved is asked about before it is lost.

## [0.12.0] - 2026-12-27

Released as `v0.12.0`.

### Added

- **Reports from lark and murmur**, with `[lark]` and `[murmur]` (off by default): the users of `console.app` who hold `lark.admin` or `murmur.admin` are told of messages, posts and comments that users report, by email, push and the inbox, in the `reports` category. Each may turn off the email and the push for themselves under *To-dos*, or by `AdminService.GetMyNotices` and `SetMyNotices`, but not the to-do. A notice has the app, the kind of report, its ID and a link, and nothing else. The to-do has no deadline and closes once the report is settled, with the outcome `dismissed`, `upheld` or `canceled`.
- The console has *To-dos*, what waits for the operator who signed in, by `AdminService.ListMyInbox` and `MarkMyInboxRead`. Both need no role in bell.
- bell takes ward's keys that only read, `rk_…`, which are enough for it. This and the reports need a ward with `GET /v1/access/key` and `GET /v1/access/users`: replace ward first.
- Apps and their channels are set up in the console, while bell runs: email, the three SMS providers, push, WeCom, DingTalk, Feishu, WeChat, webhooks and the inbox. A save is checked, in use on every replica within about a second, and one of the last 10 versions can be made live again. A channel can be turned off, deleted and tested with a real message. An app's default language, categories, limits, ward key and backend keys are on its settings page; a new key is shown once. Every change is in the audit log, by the names of the fields.
- The secrets of channels and the apps' ward keys are sealed in the database with the key of `[secrets]`, which `bell keygen` makes. They can be replaced but not read back, and a secret must be entered again when the server that it is sent to changes, in the console or by a write to the database, beside which it does not open. A new key seals everything again at the start.
- Each replica sends with a copy of the settings in memory. While they cannot be read, or when those of one channel or app cannot be used, the ones from before stay in use, the others are updated, and the console says why. Without any from before, what goes through that channel or app waits for up to a day, and nothing else does.
- `bell import OLD.toml [-yes]` moves the apps, keys, channels, limits and templates of an earlier configuration file into the database, once.
- The console has a page for each channel, a page for the settings of an app, and "Add app". Channels show their success rate and last error.
- `AdminService` has the methods for apps, keys and channels, and the reasons `BELL_APP_EXISTS`, `BELL_APP_IN_USE`, `BELL_UNKNOWN_CHANNEL`, `BELL_UNKNOWN_KEY`, `BELL_SETTINGS_CHANGED`, `BELL_INTERNAL_ADDRESS`, `BELL_WARD_UNAVAILABLE` and `BELL_BUSY`. `Send` may answer `BELL_APP_UNUSABLE` (503).
- `Events.AppID` of the SDK: a receiver that serves one app names it, and events of any other are logged and dropped.
- bell deletes what it has of a user or a machine that ward deletes: notifications with their deliveries, inbox items, preferences, and events and webhooks that wait. Whatever comes for them later is refused with `BELL_USER_DELETED`. Turn on `[ward.events]`, over NATS JetStream, or `[ward.webhook]`, on the internal listener; without either bell warns at startup. It needs a ward whose events are on their app's subject, `ward.events.<app>.<type>`. A notification to an address alone names no user and is deleted when `retention.notifications` ends, 30 days by default. The README lists all that bell stores of a user and what becomes of it.
- The console names an app, and shows its icon, as [ward](https://github.com/luminyra/ward) does. It reads them from the browser, at ward's public `/oauth2/apps`, and keeps them for a minute; while ward is out of reach, or is one without icons, its letters stand there. Notifications name it as ward does, too. The console's `Content-Security-Policy` needs ward's origin in `img-src`, beside `connect-src`; the nginx image does that by itself.
- `bell user delete APP [ID...] [-yes]` finds the users and machines whom ward deleted without bell hearing of it, and with `-yes` deletes what bell has of them. It needs the app's `secret_key`.
- Notices of coffer's approvals, with `[coffer]` (off by default): to those who may approve, whom bell asks ward for with the app's `secret_key`, once more before each delivery, and of the outcome to the person whose agent asked. In English and Simplified Chinese, by email, push and the inbox, in the category `approvals`.
- Inbox items have `expireTime`, `closeTime` and `outcome`. What asks for an approval changes its words once that is settled, and the event `inbox.updated` says so; the sdk receives it with `InboxUpdated`. Every `coffer.check_every`, a minute by default, bell also closes requests whose time is over and no event said so, and those of people who may no longer decide.
- While ward does not answer, a notification with an `expireTime`, such as a notice of an approval, waits until it expires in place of failing after `delivery.max_attempts`.
- The reason `not_allowed` of a skipped delivery: its recipient lost the right to see it.
- The metric `messaging.client.connected`, whether bell is connected to NATS.
- The console's `config.json` takes a `look_domain`, such as `example.com`: the language, the scheme and the theme color picked in one console below it are then those of all, and so are the first two when picked on the login page of a ward with the same `look_domain`. Without it nothing changes. An older console ignores it.
- The overview of the web console draws how notifications go, from the event through the template and the channel to the result, with what goes wrong marked, and a press leads to the notifications. It has the success rate, what waits, how the figures went over the range, and why deliveries failed.
- The console says where email has no channel, on the overview and the channel's page, with the steps to set it up.
- A notification has a timeline, from which a failed delivery is sent again. Preferences show the quiet hours on a day, with the time it is for the user, and every category by channel. The notifications are a press away from those that failed or wait.
- The console can be embedded in [deck](https://github.com/luminyra/deck), one console for all services: `web/` is a package that exports its pages, a card for deck's first page, and what bell sent one user last and what they chose. By itself it works as before.
- `ward.mail` receives the mail of a ward whose `mail.transport` is `bell`, on the internal listener, and sends it through the email of one app, which is set up in the console. Links and codes are sealed with the key of `[secrets]`, appear in no log, event or API, are deleted when the mail ends, and cannot be sent again. The built-in templates `ward.mail.link`, `ward.mail.code` and `ward.mail.notice` carry them; names with `ward.mail.` can be neither sent by backends nor used for templates.
- `ward.mail.alert` logs an error when ward hands over more mail within a window than expected. The mail is sent all the same.
- `retention.ward_mail`, a week by default: how long the records of ward's mail are kept.
- A sent mail's `providerId` is the Message-ID that the mail server gave it, when its answer names one.

### Changed

- bell serves `console.app`, once it is added in the console, so that operators can be told of what waits for them. What kept it from that holds in another way: the app gets no keys of bell's, those that it has are not taken, its ward key must be one that only reads, and `InboxService` refuses its tokens. `App.operators` marks it. No database change is needed.
- **Security:** bell sends nothing for `console.app` but the notices of reports. All else is refused by default, wherever it comes from: ward's texts, notices of till and coffer, and any source that is not on the list of package `operators`. The app has no channels but the inbox, email and push, and no templates of its own; what the database has of others is not used, and the console shows such a channel with the advice to delete it. An admin of bell could otherwise have set up an SMS channel of their own for it and read the sign-in codes of the platform's administrators. **Operators can therefore not sign in by a text message that ward sends through bell.** No database or configuration change is needed.
- While ward refuses an app's key, such as one that was revoked, what waits for operators waits without end in place of failing after about eight hours, and a request to coffer until it expires. `App.ward_key_refused` and the console say so.
- A user whom ward has disabled holds no role and manages no credentials: what waits for them closes as `withdrawn`, and nothing more of it is sent.
- What asks for something without a deadline is kept past `retention` until it is settled.
- **Breaking**, for a database of a bell from between 2026-12-26 02:30 and this change: `channel_versions` has a new column `revision`, and what was sealed no longer opens. Make the database anew and import again.
- **Breaking:** `0001_init.sql` changes in place. To upgrade from v0.11.0 (checksum `89e5b082…`), stop bell, back up the database and the configuration, and run both SQL blocks below in order. Complete both before importing settings or starting bell. To go back, restore both backups.

  **1. Add notification threads, inbox expiry and deleted users.** This block ends at the intermediate checksum `c41eb61e…`.

  ```sql
  BEGIN;
  ALTER TABLE notifications ADD COLUMN thread TEXT NOT NULL DEFAULT '', ADD COLUMN thread_at TIMESTAMPTZ NULL,
      ADD COLUMN organization_id TEXT NOT NULL DEFAULT '';
  CREATE INDEX notifications_thread ON notifications (app_id, thread) WHERE thread <> '';
  CREATE INDEX notifications_restricted ON notifications (expires_at) WHERE organization_id <> '';

  ALTER TABLE inbox_items ADD COLUMN expires_at TIMESTAMPTZ NULL, ADD COLUMN closed_at TIMESTAMPTZ NULL, ADD COLUMN outcome TEXT NOT NULL DEFAULT '';
  CREATE INDEX inbox_items_notification ON inbox_items (notification_id);
  CREATE INDEX inbox_items_open ON inbox_items (expires_at) WHERE expires_at IS NOT NULL AND closed_at IS NULL;

  CREATE TABLE closed_threads (
      app_id    TEXT        NOT NULL,
      thread    TEXT        NOT NULL,
      through   TIMESTAMPTZ NOT NULL,
      closed_at TIMESTAMPTZ NOT NULL,
      PRIMARY KEY (app_id, thread)
  );
  CREATE INDEX closed_threads_closed ON closed_threads (closed_at);

  CREATE TABLE deleted_users (
      digest     TEXT        PRIMARY KEY,
      deleted_at TIMESTAMPTZ NOT NULL
  );

  UPDATE cask_migrations SET checksum = 'c41eb61e602b461ea56a45cce215e4356a74f06046bf92dba605f00bc4d30796' WHERE version = 1;
  COMMIT;
  ```

  **2. Add the app and channel settings and the template locale.** Start here only if step 1 is complete and the settings tables are still absent. The release checksum is `a136c16d…`.

  ```sql
  BEGIN;
  CREATE TABLE apps (
      app_id        TEXT        PRIMARY KEY,
      enabled       BOOLEAN     NOT NULL DEFAULT true,
      settings      JSONB       NOT NULL DEFAULT '{}',
      ward_key      TEXT        NOT NULL DEFAULT '',
      ward_key_hint TEXT        NOT NULL DEFAULT '',
      revision      BIGINT      NOT NULL DEFAULT 1,
      created_at    TIMESTAMPTZ NOT NULL,
      updated_at    TIMESTAMPTZ NOT NULL
  );

  CREATE TABLE app_keys (
      id         TEXT        PRIMARY KEY,
      app_id     TEXT        NOT NULL REFERENCES apps (app_id) ON DELETE CASCADE,
      name       TEXT        NOT NULL,
      digest     TEXT        NOT NULL UNIQUE,
      hint       TEXT        NOT NULL,
      admin      BOOLEAN     NOT NULL DEFAULT false,
      created_at TIMESTAMPTZ NOT NULL,
      created_by TEXT        NOT NULL DEFAULT ''
  );

  CREATE INDEX app_keys_app ON app_keys (app_id, created_at, id);

  CREATE TABLE channels (
      app_id     TEXT        NOT NULL REFERENCES apps (app_id) ON DELETE CASCADE,
      channel    TEXT        NOT NULL,
      enabled    BOOLEAN     NOT NULL,
      live       INTEGER     NOT NULL,
      latest     INTEGER     NOT NULL,
      revision   BIGINT      NOT NULL DEFAULT 1,
      created_at TIMESTAMPTZ NOT NULL,
      updated_at TIMESTAMPTZ NOT NULL,
      PRIMARY KEY (app_id, channel)
  );

  CREATE TABLE channel_versions (
      app_id     TEXT        NOT NULL,
      channel    TEXT        NOT NULL,
      version    INTEGER     NOT NULL,
      settings   JSONB       NOT NULL DEFAULT '{}',
      secrets    TEXT        NOT NULL DEFAULT '',
      hints      JSONB       NOT NULL DEFAULT '{}',
      revision   BIGINT      NOT NULL,
      created_at TIMESTAMPTZ NOT NULL,
      created_by TEXT        NOT NULL DEFAULT '',
      PRIMARY KEY (app_id, channel, version),
      FOREIGN KEY (app_id, channel) REFERENCES channels (app_id, channel) ON DELETE CASCADE
  );

  CREATE TABLE settings_revision (
      id       BOOLEAN PRIMARY KEY DEFAULT true CHECK (id),
      revision BIGINT  NOT NULL
  );

  INSERT INTO settings_revision (revision) VALUES (1);

  ALTER TABLE template_versions ADD COLUMN locale TEXT NOT NULL DEFAULT 'en';

  UPDATE cask_migrations SET checksum = 'a136c16d6c98a6abfcebb30dc262f3251772983948a0818950f6af72e382c625' WHERE version = 1;
  COMMIT;
  ```

  **After step 2**, move the apps and templates into the database. Replace ward first so bell can read app names from `/oauth2/apps` and set up apps. Keep the old configuration as `old.toml`. In `bell.toml`, remove `[[apps]]`, `[templates]`, `limits` and `webhooks.allow_private_networks`, and add the required `[secrets]`. Run `bell import old.toml -config bell.toml` to preview the import, then repeat with `-yes`.

- **Breaking:** channels connect only to public addresses, email, SMS, push and chat too, not webhooks alone. List the network of a mail server of your own in `channels.allow_networks`. The `endpoint` of an SMS provider must be https, as that of a chat platform.
- **Breaking:** templates of an app's own are in the database alone. Those that came from the configuration are imported as version 1. The ones that come with bell stay in the program; `ListConfiguredTemplates` is `ListBuiltinTemplates` now, at `/v1/admin/builtinTemplates`.
- A template version keeps the default language that its app had when it was published.
- A webhook has one signing secret and one before it, in place of a list.
- `AdminService` takes a few calls at a time, so that the console cannot use up the database connections that sending needs.
- bell no longer needs NATS to start or to be ready. While NATS is away it stays in Consul and serves, and events wait in the outbox; it catches up by itself. A wrong address or wrong credentials no longer stop the start: the log and `messaging.client.connected` say so.
- `approvals` is a built-in category now, as `billing` is; one of that name in the configuration takes its place.
- The keys of the chat platforms' rate limits in `bell_limits` are digests, too.
- **Breaking:** `[till]` reads the events of a till with the shared event body, `{"type","timestamp","data"}` with `data.appId`. Replace till and bell together, once till's stream holds nothing that waits for bell: bell cannot read events with the old body. It logs a warning at each try, for about eight hours, and then drops them with an error in the log. The durable consumer is the same. bell's own events stay as they were.
- The errors of the outbox `bell_outbox`, and those that the relay logs, name the channel alone. What a provider said, which may repeat an address, is in the delivery.
- An app ID may have a dot, `*` or `>` with events on: the app is one token of the subject, with such a byte as `%XX`.
- Errors in the console say what to do, in the language of the page; the exact words of bell or a provider are kept beneath, and what did not load can be read again in place.
- The edges of fields and buttons in the web console are lighter and alike, and darken when pointed at or when the system asks for more contrast; a field, its label and the button beside it line up. Days are picked from the calendar that all consoles share, which works from the keyboard.
- The language, the theme color and the scheme are three buttons in the console's top bar. The user menu no longer has them, and on a phone it shows the picture alone.
- The web console is pink until another color is picked, so that one sees which console it is. The crumbs stand in the top bar. The filters over notifications and the audit log are laid out as in the other consoles.
- In the web console the filters over a list are one line, the list of templates begins with how many are live, not used or miss a channel, and a template has the same head as other pages of one thing.

### Fixed

- Turning an app on or adding one while ward is out of reach no longer locks out the users of every app until it is back: bell keeps the keys of ward that it has. It checks tokens, app IDs and ward keys with `ward/sdk/apps` now, as lark, crate and murmur do. A user of an app that is off is in the log at info, with the app.
- The log has what a caller got wrong at `INFO` and no longer at `ERROR`: something that is not there, a request that is invalid, one that conflicts with another's change, or one over a limit. The traces do not mark it as an error either. `ERROR` is left for what fails in bell or in what it depends on, so that an alert on it means something.
- The console says so when an address names an app, a channel, a template or a notification that is not there, or a channel that the app cannot have, such as SMS for `console.app`, with a link to the others. It showed a placeholder without end, or only an error.
- The console takes over a language and a scheme from its address only when they come with the answer to its own sign-in.
- What the console says about a sign-in at ward that failed is in the language of the page.
- After a restart of PostgreSQL the first requests no longer fail with an internal error: bell does not use a pooled connection that the server has closed, with the driver of `cask/postgres`, and begins a transaction again when its connection is lost meanwhile.
- A message that a provider took is recorded as sent whatever ID the provider names: one that is too long or not printable ASCII is left out. An answer of a server that is not UTF-8 or has control characters no longer keeps a failure from being recorded.

### Security

- An error about the configuration no longer quotes a value that is malformed or lacks its quotation marks, which may be a secret, and one about `nats.url` does not quote the address, which may hold a password.
- **Breaking:** `telemetry.otlp_endpoint` must be `host:port` or a gRPC target such as `dns:///collector:4317`; one with `http://`, `https://` or a password is refused at the start, without quoting it. A `nats.url` needs a scheme or a port, as in `nats://nats` or `nats:4222`: a password in its place was looked up as the name of a server, and the log told it.
- `bell check` finds a malformed `nats.url`, such as a host name alone, and so does the start, before it connects to anything. Until now only the attempt to connect did.

## [sdk 0.5.0] - 2026-12-27

Released as `sdk/v0.5.0`.

### Added

- sdk: `InboxUpdated`, for an inbox item whose matter was settled.
- sdk: `Events.AppID`: a receiver that serves one app names it, and events of any other are logged and dropped.

### Changed

- sdk: requires api v0.3.0, event v0.2.0 and dove/envelope v0.2.0.

## [event 0.2.0, api 0.3.0] - 2026-12-27

Released as `event/v0.2.0`, `api/v0.3.0`.

### Added

- event: `InboxUpdated`, and `expireTime`, `closeTime` and `outcome` of an inbox item.
- api: `bell.admin.v1.AdminService` sets up apps, their keys and channels, lists the built-in templates, and has the to-dos and notices of the operator who asks.

### Changed

- event: requires dove/envelope v0.2.0.

### Removed

- **Breaking:** api: `AdminService.ListConfiguredTemplates` and `ConfiguredTemplate`.

## [0.11.0] - 2026-12-23

Released as `v0.11.0`. The schema is unchanged. Deploy the console again.

### Changed

- The console has a new look, shared with ward's: white cards on a cool page, in place of tickets on paper. The overview shows, in place of a large drawing, the figures in a line, what went wrong, by channel and reason, and how each channel did. The sign-in at ward keeps the language and the scheme picked here, and brings back what is picked there.
- The console's shell, tables, forms and dialogs come from `@luminyra/console`, the package Luminyra's consoles share, in place of its own copies. Pages, fields and permissions are the same.
- Dates follow the browser's region, as in the other consoles.
- Requires resil v0.8.1, whose `SharedLimiter` no longer races when a new key arrives as a window ends.

### Fixed

- A list that could not be read says why in place of its rows, and no longer also says that it is empty.
- In the user menu, the arrow keys reach the theme colors.
- A detail page has its heading while it loads.
- A quick second click on the button of a dialog or a form no longer sends it twice.
- The word that marks the default language of a template has enough contrast.

## [0.10.0] - 2026-12-23

Released as `v0.10.0`.

### Added

- Chat channels: `wecom`, `dingtalk` and `feishu` send text messages to a person, by the ID that the recipient names, or to a group through a robot in the app's configuration, signed where the platform signs; `wechat` sends the template messages of a WeChat Official Account to an openid, named or known to ward. They are configured in `apps[].wecom`, `apps[].dingtalk`, `apps[].feishu` and `apps[].wechat`, off until `enabled = true`, and take part in fallbacks, preferences, quiet hours and `limits` as push does. The platforms' own rate limits are kept across replicas.
- Templates have a `wechat` setting that names the Official Account's template, its keywords and the page it opens.
- An app's templates can be kept in the database, besides those of the configuration: created, edited, previewed with sample data, published as numbered versions and rolled back through the new `TemplateService`, with one of the app's `admin_keys` (none by default, which refuses it). A live version takes the place of the configuration's template of the same name for that app, on every replica from the next `Send`. A notification keeps the version it was accepted with, its `template_version`.
- A web console in [web](web), a static site deployed apart from bell: deliveries by channel, notifications with their attempts and errors, sending a failed delivery again, an editor of the templates in the database with previews, tests, versions and rollbacks, users' preferences, how each channel is set up, and the audit log. In English and Simplified Chinese.
- `bell.admin.v1.AdminService`, the API of the console under `/v1/admin/`, served only when `console.app` names the ward app that operators sign in to. `console.viewer_roles` may read, with addresses masked; `console.admin_roles` may make changes. `console.cors_origins` are the origins that the console is served from.
- An audit log of what operators, and callers with an app's admin key, change, written in the transaction of the change and kept for `retention.audit` (a year by default).
- `apps[].name`, what the console calls an app.
- New error reasons `BELL_TEMPLATE_EXISTS`, `BELL_TEMPLATE_CHANGED` and `BELL_NOT_RESENDABLE`.

### Changed

- The logs of ward's texts name `source=ward` and the webhook's `id`, which was `webhook_id`. A malformed text is logged as `webhook dropped` at the error level, and one that could not be stored as `webhook failed`. The answers to ward are the same.
- Housekeeping and the polls of SMS reports run on `tick`: they have spans and metrics, `bell.housekeeping` and `bell.sms-reports`, and a panic in one no longer ends bell. A failure is logged as `scheduled job failed` at the error level, where it was `old records not deleted` or `sms reports not polled`, a warning.
- The logs of the consumer of till's events are dove's: `subscribed`, and its errors while the stream is missing.
- The amounts in the notices of till's events are written by `coin`. They read the same for every currency but UGX (see Fixed) and in every language, and a currency that Stripe does not list still has two decimals.
- The poll of SMS reports finds the texts that wait for one by an index of their own: 0.5 ms in place of 15 ms with 100,000 of them among 500,000 deliveries.

### Fixed

- The notices of till's events write amounts in Ugandan shillings a hundred times smaller, which is what was paid: Stripe counts [UGX in hundredths](https://docs.stripe.com/currencies#special-cases), and a payment of 5 UGX, an amount of 500, was written as `500` and is now `5.00`. Receipts, refunds and failed payments were affected; the amounts charged were right. Notifications already sent keep their text.
- Quiet hours hold on the nights on which the clocks change, computed by `dial`. In New York, 22:00 to 02:30 ended at 01:30 on the night that skips 02:00, and an end in the hour that is repeated in autumn was found in the first pass during the second, so that the notification went out at once. In zones that change at midnight, such as Havana's, quiet hours of the whole day after the change in spring were taken to have ended the day before. On all other days nothing changes, and neither do the hours that users have saved or the times that are accepted.
- `Send` with an idempotency key that was used before returns the first notification also when its template, or a channel or group robot that the call names, is gone since. It was refused.
- A text that a template and its data would make larger than 1 MiB is refused, not worded in memory.
- `bell check` reports an `auth.issuer` that ward's keys are read from and that is plain http on another machine without `auth.jwks.allow_http`. It passed, and bell then refused to start.

### Database

An existing database needs, once the old version has stopped and before the new one starts:

```sql
ALTER TABLE notifications ADD COLUMN chats JSONB NOT NULL DEFAULT '{}';
ALTER TABLE notifications ADD COLUMN template_version INTEGER NOT NULL DEFAULT 0;

CREATE TABLE templates (
	app_id     TEXT        NOT NULL,
	name       TEXT        NOT NULL,
	content    JSONB       NOT NULL,
	revision   BIGINT      NOT NULL,
	live       INTEGER     NOT NULL DEFAULT 0,
	latest     INTEGER     NOT NULL DEFAULT 0,
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL,
	PRIMARY KEY (app_id, name)
);

CREATE TABLE template_versions (
	app_id     TEXT        NOT NULL,
	name       TEXT        NOT NULL,
	version    INTEGER     NOT NULL,
	revision   BIGINT      NOT NULL,
	content    JSONB       NOT NULL,
	created_at TIMESTAMPTZ NOT NULL,
	PRIMARY KEY (app_id, name, version),
	UNIQUE (app_id, name, revision),
	FOREIGN KEY (app_id, name) REFERENCES templates (app_id, name)
);

ALTER TABLE deliveries ADD COLUMN resend_of TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX deliveries_resend ON deliveries (resend_of) WHERE resend_of <> '';
CREATE INDEX deliveries_waiting ON deliveries (updated_at, id) WHERE channel = 'sms' AND state = 'sent';
CREATE INDEX deliveries_created ON deliveries (created_at);
CREATE INDEX deliveries_address ON deliveries (lower(address)) WHERE address <> '';
CREATE INDEX notifications_app ON notifications (app_id, created_at, id);
CREATE INDEX notifications_user ON notifications (user_id) WHERE user_id <> '';
CREATE INDEX notifications_email ON notifications (lower(email)) WHERE email <> '';
CREATE INDEX notifications_phone ON notifications (phone) WHERE phone <> '';

CREATE TABLE test_sends (
	app_id      TEXT        NOT NULL,
	request_id  TEXT        NOT NULL,
	digest      TEXT        NOT NULL,
	state       TEXT        NOT NULL,
	error       TEXT        NOT NULL DEFAULT '',
	provider_id TEXT        NOT NULL DEFAULT '',
	created_at  TIMESTAMPTZ NOT NULL,
	PRIMARY KEY (app_id, request_id)
);
CREATE INDEX test_sends_created ON test_sends (created_at);

CREATE TABLE IF NOT EXISTS bell_audit (
	id uuid PRIMARY KEY,
	stream text NOT NULL,
	seq bigint NOT NULL DEFAULT 0,
	occurred_at timestamptz NOT NULL,
	recorded_at timestamptz NOT NULL,
	actor_kind text NOT NULL,
	actor_id text NOT NULL,
	on_behalf_of_kind text NOT NULL DEFAULT '',
	on_behalf_of_id text NOT NULL DEFAULT '',
	action text NOT NULL,
	resource_type text NOT NULL,
	resource_id text NOT NULL DEFAULT '',
	parent_type text NOT NULL DEFAULT '',
	parent_id text NOT NULL DEFAULT '',
	outcome text NOT NULL,
	reason text NOT NULL DEFAULT '',
	request_id text NOT NULL DEFAULT '',
	trace_id text NOT NULL DEFAULT '',
	client_ip text NOT NULL DEFAULT '',
	user_agent text NOT NULL DEFAULT '',
	attrs json NOT NULL DEFAULT '{}',
	prev_hash text NOT NULL DEFAULT '',
	hash text NOT NULL DEFAULT ''
);

CREATE UNIQUE INDEX IF NOT EXISTS bell_audit_chain ON bell_audit (stream, seq) WHERE seq > 0;

CREATE INDEX IF NOT EXISTS bell_audit_stream ON bell_audit (stream, occurred_at, id);

CREATE INDEX IF NOT EXISTS bell_audit_time ON bell_audit (occurred_at, id);

CREATE INDEX IF NOT EXISTS bell_audit_actor ON bell_audit (actor_id, occurred_at, id);

CREATE INDEX IF NOT EXISTS bell_audit_resource ON bell_audit (resource_type, resource_id, occurred_at, id);

CREATE INDEX IF NOT EXISTS bell_audit_request ON bell_audit (request_id) WHERE request_id <> '';

CREATE INDEX IF NOT EXISTS bell_audit_trace ON bell_audit (trace_id) WHERE trace_id <> '';

CREATE TABLE IF NOT EXISTS bell_audit_heads (
	stream text PRIMARY KEY,
	seq bigint NOT NULL,
	hash text NOT NULL,
	purged_seq bigint NOT NULL DEFAULT 0,
	purged_hash text NOT NULL DEFAULT ''
);

CREATE OR REPLACE FUNCTION bell_audit_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	RAISE EXCEPTION 'wake: % is append-only', TG_TABLE_NAME;
END
$$;

CREATE OR REPLACE TRIGGER bell_audit_append_only BEFORE UPDATE ON bell_audit
	FOR EACH ROW EXECUTE FUNCTION bell_audit_append_only();

-- 0001_init.sql changed in place; without its new checksum bell does not start.
UPDATE cask_migrations SET checksum = '89e5b0825e3455d071151f11e31ed02e3db6d7e260cd3eca231ed61afa5fbd89' WHERE version = 1;
```

## [sdk 0.4.0] - 2026-12-23

Released as `sdk/v0.4.0`.

### Added

- sdk: `Client.Templates`, and the chat channels and recipients of api v0.2.0.

### Changed

- sdk: `Webhook` answers 204 to a signed event that does not decode and logs `webhook dropped`; it answered 500, and bell sent the event again for a day. Its logs name `source=bell`, a function's failure as `webhook failed`, and at the debug level why a request did not verify.
- **Breaking:** sdk: the events are those of the module `github.com/luminyra/bell/event`; change the import path of handlers written with `bell/api/event`. The names are the same.

### Fixed

- sdk: a call whose context already carries an authorization, such as a user's ward token, sends the app's key in its place and acts for the user its arguments name. It sent both, which bell refuses. The caller's context is unchanged.

## [event 0.1.0, api 0.2.0] - 2026-12-23

Released as `event/v0.1.0`, `api/v0.2.0`.

### Added

- api: package `bell.admin.v1`, and `Delivery.resend_of`, which names the failed delivery that an operator had sent again.
- api, sdk: `TemplateService` and `Client.Templates`, and `Notification.template_version`.
- api, sdk: `Recipient` has `wecom_user_id`, `dingtalk_user_id`, `feishu_open_id`, `wechat_openid`, `wecom_group`, `dingtalk_group` and `feishu_group`, `Channel` has `CHANNEL_WECOM`, `CHANNEL_DINGTALK`, `CHANNEL_FEISHU` and `CHANNEL_WECHAT`, and `NotificationData` carries the recipient's.

### Changed

- event: the event types are a module of their own, [`github.com/luminyra/bell/event`](event), which needs neither gRPC nor protobuf. It replaces `github.com/luminyra/bell/api/event`, which is gone: change the import path, the names are the same. `event.Type`, `event.Message` and `event.ErrMalformed` are those of dove's envelope module, so errors now read `malformed event body` without `bell/event:`.

## [0.9.2] - 2026-12-22

Released as `v0.9.2`.

### Fixed

- bell subscribes again when till's stream or its consumer is deleted, instead of ending the process.

## [0.9.1] - 2026-12-22

Released as `v0.9.1`.

### Security

- Requires seal v0.9.2, which keeps service tokens on the origin they were sent to when a redirect leaves it.

### Changed

- The `http.server.*` metrics no longer carry `server.address` and `server.port`, which came from the client's `Host` header: update dashboards and alert rules that use them (obs/telemetry v0.9.0).

### Fixed

- A client's key that is not valid UTF-8 or holds a NUL no longer trips the shared rate limits' store breaker for everyone, and a call that gives up waiting no longer lets more than the burst through (resil v0.7.2).
- A NATS connection survives refused credentials, such as during a rotation, instead of closing for good. Consumers whose durable or stream was deleted stop with an error, which ends bell so that it subscribes again on restart, instead of idling unnoticed (dove/nats v0.7.3).
- A webhook failure whose text holds NUL or invalid UTF-8 is retried with backoff instead of every few seconds (hail v0.9.3).

## [sdk 0.3.3] - 2026-12-22

Released as `sdk/v0.3.3`.

### Changed

- sdk: requires hail v0.9.3 and resil v0.7.2.

## [0.9.0] - 2026-12-21

Released as `v0.9.0`.

### Changed

- **Breaking:** an app's webhook has an explicit switch, `apps[].webhook.enabled`, false by default. Add `enabled = true` to keep sending to an endpoint. One not enabled gets no notifications or events, the webhook channel is unavailable for its app, and its URL, secrets and events are not checked, so a half-filled or stale endpoint no longer blocks startup.

## [0.8.4] - 2026-12-21

Released as `v0.8.4`.

### Changed

- Dependencies are updated to their latest releases. Webhook secrets, `apps[].webhook.secrets` and `ward.texts.secrets`, must decode to at least 16 bytes (hail v0.9.1); bell refuses to start with a shorter one. NATS metrics carry `messaging.destination.template` instead of `messaging.destination.name` (obs/oteldove v0.3.0); update dashboards and alerts that filter on the old attribute.

### Fixed

- Updating a row with `updated` or `version` in the set is refused instead of corrupting optimistic locking (cask v0.7.0).
- Access tokens: a JWKS fetch that runs out of time reports the keys as unavailable (503), and a duplicate `kid` sets aside only that key (seal v0.9.1).
- Webhook deliveries retry a misconfigured endpoint again, as documented (hail v0.9.2).
- Consul configuration: at least one second passes between blocking queries, and a key over 1 MiB is rejected (conf/consul v0.5.2).
- A service component starts at most once (srv v0.8.2).

## [sdk 0.3.2] - 2026-12-21

Released as `sdk/v0.3.2`.

### Changed

- sdk requires api v0.1.2, disc v0.5.2, dove v0.5.2, hail v0.9.2, resil v0.7.1 and trans/rpc v0.7.1. With hail v0.9.1 and later, the webhook handler refuses a secret that decodes to fewer than 16 bytes (`hail.ErrSecretTooShort`) instead of verifying with it.

## [api 0.1.2] - 2026-12-21

Released as `api/v0.1.2`.

### Changed

- api requires trans/rest v0.6.1.

## [0.8.3] - 2026-12-20

Released as `v0.8.3`.

### Fixed

- A user ward has disabled no longer gets email or SMS at the verified addresses ward returns: every channel is skipped with `unknown_user`, except an address the notification names in `recipient`.
- SMS report polling no longer sticks on the oldest texts: each poll goes on from where the previous one stopped and wraps around, a text Aliyun or Twilio cannot answer for no longer ends the poll, and a report that cannot be recorded no longer drops the rest, which Tencent Cloud hands out only once. Tencent Cloud is pulled again while a pull comes back full, up to 1000 reports a poll.
- The fallback of a failed delivery looks the user up in ward before the transaction that records the outcome, not inside it, so a slow or failing ward no longer holds the transaction and its row locks open.
- till's events that bell cannot accept, as while its database is down, are retried with backoff for about eight hours (100 attempts, up to five minutes apart) instead of being dropped after about a minute.
- ward's `sms.code` without an `expireTime` is dropped instead of being texted with a huge negative number of minutes; a body of ward's texts that cannot be read is 400, not 413.
- The events publisher makes sure of the stream again after a publication finds none, as when it was deleted, and no longer holds a lock while it does.

### Changed

- Quiet hours cache each time zone instead of reading the zone database on every plan.
- Requires dove v0.5.2, dove/nats v0.7.2, dove/outbox v0.5.1, dove/smtp v0.3.2 and codec v0.6.0.

## [0.8.2] - 2026-12-20

Released as `v0.8.2`.

### Changed

- Requires writ v0.3.0 and writsql v0.3.0: the outbox mappers take the command's context. The integration tests commit through `writsql.CommitTo` over the store. bell's events and messages are unchanged.

## [0.8.1] - 2026-12-20

Released as `v0.8.1`.

### Changed

- Requires writ v0.2.0 and writsql v0.2.0. Commands commit through one `writsql.CommitTo` with three sinks: the work outbox, the events outbox with `writsql.WithoutHeaders`, and the hail webhook queue. The NATS relay no longer strips `writ-*` headers, since the events outbox no longer stages them. Subjects, keys, payloads and headers of bell's events are unchanged.

## [0.8.0] - 2026-12-20

Released as `v0.8.0`.

### Changed

- The use cases run on writ v0.1.0: each is a typed command or query, one command per file, traced by otelwrit (`writ.call.duration`, a span per use case) and logged by `writ.Log`. Commands stage their domain events with `writsql.Commit` in the command's transaction: bell's own work in `bell_outbox` and, with `events.enabled`, its events in `bell_events`, with the same subjects, keys, payloads and headers as before. The NATS relay leaves out the `writ-*` headers that writsql adds, so the events on NATS are unchanged.
- The relay's jobs call ward and the providers outside any transaction and record the outcome in a command of its own.

### Fixed

- A delivery carries a version (`deliveries.version`, in `0001_init.sql`): when the relay, a provider's report or a webhook's outcome race to end it, only the first is recorded and only one fallback is planned, instead of each planning its own. A report that loses the race is ignored. A notification is planned, or given up, only from `accepted`, so a plan the relay runs twice at once adds its deliveries once. As before 1.0, recreate the database on upgrade.

## [sdk 0.3.1, api 0.1.1] - 2026-12-19

Released as `sdk/v0.3.1`, `api/v0.1.1`.

### Changed

- sdk and api require the latest luminyra releases: disc v0.5.1, hail v0.8.1, resil v0.7.0, trans rpc v0.7.0, proto v0.3.4 and rest v0.6.0.

## [0.7.1] - 2026-12-19

Released as `v0.7.1`.

### Fixed

- `deploy/compose.yaml` mounts `deploy/templates` at `/etc/bell/templates`, which holds an `en.toml` for the quick start, and `make dev-check` runs `bell check` in the Compose image.

## [0.7.0] - 2026-12-18

Released as `v0.7.0`.

### Changed

- On startup, srv v0.8.1 validates `[lifecycle]` (`LIFECYCLE_*`): when `drain_delay` plus `withdraw_timeout` is not less than `shutdown_timeout` (30s by default), bell exits with a usage error instead of starting with a shutdown that cannot fit its budget. With `[discovery]` announcing and no `withdraw_timeout`, the announce timeout, or 5s, counts as `withdraw_timeout`.
- `bell version`, and the version bell reports, come from `srv.Version`: a binary built without a module version reports its VCS revision, with `+dirty` for a modified working tree, instead of `devel`.
- A panic in a lifecycle component, a dependency check or an ioc service is logged as `conc: task panicked: <value>` with its stack instead of `panic: <value>` (srv v0.8.1, ioc v0.3.1, conc v0.5.0).
- Built against the latest Luminyra libraries: beam v0.3.0 and hail v0.8.0 read `Retry-After` with resil v0.7.0, so a signed value such as `+5` is ignored and an explicit `0` or past date counts as given (FCM `QUOTA_EXCEEDED` no longer waits the one-minute minimum; hail marks the send as throttled); dove/outbox v0.4.2 leaves a `?` inside SQL literals alone; disc v0.5.1, disc/consul v0.5.1 and conf/consul v0.5.1 release their retry timers as soon as they stop. Requires srv v0.8.1, ioc v0.3.1, beam v0.3.0, hail v0.8.0, cask v0.6.0, resil v0.7.0, glot v0.1.1, obs/telemetry v0.8.0, obs/otelresil v0.3.0, obs/oteltrans v0.3.1 and trans/rpc v0.7.0; trans stays at v0.6.0 (with trans/rest v0.5.0 and trans/proto v0.3.3) until hail and obs/oteltrans are released for trans v0.7.0.
- api: requires trans/rest v0.6.0, trans/proto v0.3.4 and trans/rpc v0.7.0.
- sdk: requires hail v0.8.0, disc v0.5.1, resil v0.7.0 and trans/rpc v0.7.0.

## [0.6.1] - 2026-12-18

Released as `v0.6.1`.

### Changed

- Built against the latest Luminyra libraries: memo v0.8.0 logs a Loader panic no caller waits for instead of crashing, beam v0.2.1 keeps sending with a still-valid token when a refresh fails, and dove outbox v0.4.1 sanitizes dead-letter error headers.

## [0.6.0] - 2026-12-16

Released as `v0.6.0`.

### Added

- `[identity]`: both listeners serve mutual TLS with bell's seal/workload identity and learn the calling service, and bell calls ward and reads its keys with it, adding a service token when it has a secret. Requires seal v0.8.0, trans/rest v0.5.0, trans/rpc v0.6.0 and obs/oteltrans v0.3.0.

## [0.5.0] - 2026-12-16

Released as `v0.5.0`.

### Added

- `[till]` turns till's events into notices to its customers. bell consumes till's JetStream stream (`TILL_EVENTS` on `till.events.>`) with a durable consumer its replicas share, and sends receipts for `payment.succeeded` and paid invoices, `refund.succeeded`, `invoice.payment_failed`, `subscription.trial_ending` and `subscription.canceled` by email, push and the inbox, once per event.
- Built-in templates `till.payment.receipt`, `till.refund.succeeded`, `till.invoice.payment_failed`, `till.subscription.trial_ending` and `till.subscription.canceled`, in English and Simplified Chinese, in the new `billing` category that users may opt out of.

### Changed

- Requires till api/v0.3.0 and sdk/v0.5.0, obs oteldove/v0.2.1 and codec v0.5.0.

## [0.4.0] - 2026-12-16

Released as `v0.4.0`.

### Added

- `[discovery]` registers bell's gRPC address in Consul while it is ready and withdraws it before draining, and lets `ward.address` be `disc:///ward`.

### Changed

- Calls to ward go through `obs/oteltrans.Client`: they carry the trace, take `ward.timeout` as their deadline, retry idempotent methods and open a breaker while ward keeps failing.
- Requires ward sdk v0.7.0, disc consul/v0.5.0 and obs oteltrans/v0.2.0.

## [sdk 0.3.0] - 2026-12-16

Released as `sdk/v0.3.0`.

### Added

- sdk: `Connect` dials bell through `github.com/luminyra/trans/rpc` with its `ClientOptions`: a `disc:///bell` address with a discoverer, balanced round robin, and the interceptors and stats handlers of `obs/oteltrans.Client` for tracing, deadlines, retries and a breaker.

### Changed

- sdk: `Dial` goes through `Connect`, so it balances round robin over the addresses a target resolves to instead of picking the first.

## [0.3.0] - 2026-12-16

Released as `v0.3.0`.

- **Breaking:** the configuration file, and the Consul key, are TOML. `deploy/bell.yaml` is now `deploy/bell.toml`, `deploy/dev.sh` writes `bell.local.toml`, and the image runs `-config /etc/bell/bell.toml`. Sections become tables such as `[database]`; apps, categories, templates and limits are arrays of tables. Environment variables and flags are unchanged.
- **Breaking:** template texts are TOML (or JSON) files per locale, such as `en.toml` and `zh-CN.toml`; YAML locale files are no longer read.
- Requires sdk v0.2.0, ward/sdk v0.6.0, seal v0.7.0, conf v0.5.0, cask v0.5.0, beam v0.2.0, sl v0.7.0, srv v0.7.0, dove nats/v0.7.0, outbox/v0.4.0 and obs/telemetry v0.7.0.

## [sdk 0.2.0] - 2026-12-16

Released as `sdk/v0.2.0`.

- **Breaking:** `ClientConfig` carries `toml` tags instead of `yaml` tags, for configuration files in TOML.

## [0.2.0] - 2026-12-16

Released as `v0.2.0`; `api` and `sdk` are unchanged.

### Added

- SMS delivery reports: Aliyun, Tencent Cloud and Twilio are polled under `reports`, and Twilio's status callbacks are taken at `POST /hooks/sms/twilio/{app}` with their `X-Twilio-Signature` checked. A text becomes `delivered`, or `failed` with `undelivered`, emitting `delivery.finished` and starting the fallback.
- HTML email: a template's optional `email.html` part, with escaped data, is sent as `multipart/alternative` with the text, through dove/smtp v0.3.0.

### Fixed

- `apps[].email.security` now defaults to `starttls`, as it does elsewhere, and is validated.

## [0.1.0] - 2026-12-15

Released as `v0.1.0`, with `api/v0.1.0` and `sdk/v0.1.0`.

### Added

- The notification service: `Send` with idempotency keys, delivery records and `GetNotification`.
- Email through dove/smtp, SMS through Aliyun, Tencent Cloud and Twilio clients of bell's own, push through beam with devices from ward, an in-app inbox, and webhooks through hail.
- Templates per category and locale with glot, preferences with opt-outs, quiet hours and time zones, channel fallbacks, and rate limits through resil.
- A transactional outbox with retries, and NATS JetStream and webhook events.
- ward's `sms.url` endpoint for its codes and notices.
- The `api` module with the protobuf API and event types, and the `sdk` module, package `bell`.
