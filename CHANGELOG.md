# Changelog

All notable changes to this project are documented in this file. The format
is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this
project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.1.0] - 2026-12-15

Released as `v0.1.0`, with `api/v0.1.0` and `sdk/v0.1.0`.

### Added

- The notification service: `Send` with idempotency keys, delivery records and `GetNotification`.
- Email through dove/smtp, SMS through Aliyun, Tencent Cloud and Twilio clients of bell's own, push through beam with devices from ward, an in-app inbox, and webhooks through hail.
- Templates per category and locale with glot, preferences with opt-outs, quiet hours and time zones, channel fallbacks, and rate limits through resil.
- A transactional outbox with retries, and NATS JetStream and webhook events.
- ward's `sms.url` endpoint for its codes and notices.
- The `api` module with the protobuf API and event types, and the `sdk` module, package `bell`.
