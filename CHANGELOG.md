# Changelog

All notable changes to this project are documented in this file. The format
is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this
project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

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
