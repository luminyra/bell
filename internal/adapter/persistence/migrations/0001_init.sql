-- bell's schema. Until 1.0 this file changes in place: drop and recreate the
-- database on upgrade.

-- What backends asked to send. user_id, email, phone and chats are the
-- recipient as the request named it, chats a JSON object of {id} or {group}
-- by chat channel; channels are those it asked for, empty for the
-- template's. channels is comma-separated.
CREATE TABLE notifications (
	id              TEXT        PRIMARY KEY,
	app_id          TEXT        NOT NULL,
	user_id         TEXT        NOT NULL DEFAULT '',
	email           TEXT        NOT NULL DEFAULT '',
	phone           TEXT        NOT NULL DEFAULT '',
	chats           JSONB       NOT NULL DEFAULT '{}',
	template        TEXT        NOT NULL,
	category        TEXT        NOT NULL,
	data            JSONB       NOT NULL DEFAULT '{}',
	channels        TEXT        NOT NULL DEFAULT '',
	locale          TEXT        NOT NULL DEFAULT '',
	idempotency_key TEXT        NULL,
	state           TEXT        NOT NULL,
	created_at      TIMESTAMPTZ NOT NULL,
	expires_at      TIMESTAMPTZ NULL
);

CREATE UNIQUE INDEX notifications_idempotency ON notifications (app_id, idempotency_key) WHERE idempotency_key IS NOT NULL;

CREATE INDEX notifications_created ON notifications (created_at);

-- A notification on one channel. version guards each update: the relay, a
-- provider's report and a webhook's outcome may race to end a delivery.
CREATE TABLE deliveries (
	id              TEXT        PRIMARY KEY,
	notification_id TEXT        NOT NULL REFERENCES notifications (id) ON DELETE CASCADE,
	channel         TEXT        NOT NULL,
	state           TEXT        NOT NULL,
	address         TEXT        NOT NULL DEFAULT '',
	reason          TEXT        NOT NULL DEFAULT '',
	error           TEXT        NOT NULL DEFAULT '',
	attempts        INTEGER     NOT NULL DEFAULT 0,
	provider_id     TEXT        NOT NULL DEFAULT '',
	fallback_of     TEXT        NOT NULL DEFAULT '',
	created_at      TIMESTAMPTZ NOT NULL,
	updated_at      TIMESTAMPTZ NOT NULL,
	deliver_at      TIMESTAMPTZ NULL,
	version         BIGINT      NOT NULL DEFAULT 1
);

CREATE INDEX deliveries_notification ON deliveries (notification_id, created_at, id);
-- Texts that wait for the provider's delivery report.
CREATE INDEX deliveries_reports ON deliveries (provider_id) WHERE channel = 'sms' AND state = 'sent';

-- Users' inboxes. An item's ID is that of its delivery.
CREATE TABLE inbox_items (
	id              TEXT        PRIMARY KEY,
	app_id          TEXT        NOT NULL,
	user_id         TEXT        NOT NULL,
	notification_id TEXT        NOT NULL,
	template        TEXT        NOT NULL,
	category        TEXT        NOT NULL,
	title           TEXT        NOT NULL,
	body            TEXT        NOT NULL DEFAULT '',
	data            JSONB       NOT NULL DEFAULT '{}',
	created_at      TIMESTAMPTZ NOT NULL,
	read_at         TIMESTAMPTZ NULL
);

CREATE INDEX inbox_items_user ON inbox_items (app_id, user_id, created_at DESC, id DESC);

CREATE INDEX inbox_items_unread ON inbox_items (app_id, user_id, created_at) WHERE read_at IS NULL;

CREATE INDEX inbox_items_read ON inbox_items (read_at) WHERE read_at IS NOT NULL;

-- Users' preferences. opt_outs is a JSON array of {category, channel}.
CREATE TABLE preferences (
	app_id      TEXT        NOT NULL,
	user_id     TEXT        NOT NULL,
	locale      TEXT        NOT NULL DEFAULT '',
	time_zone   TEXT        NOT NULL DEFAULT '',
	quiet_start TEXT        NOT NULL DEFAULT '',
	quiet_end   TEXT        NOT NULL DEFAULT '',
	opt_outs    JSONB       NOT NULL DEFAULT '[]',
	updated_at  TIMESTAMPTZ NOT NULL,
	PRIMARY KEY (app_id, user_id)
);

-- The following tables belong to libraries and are their Schema() verbatim.

-- dove/outbox: notifications to plan and deliveries to make.
CREATE TABLE IF NOT EXISTS bell_outbox_lanes (lane INTEGER PRIMARY KEY, owner VARCHAR(64) NULL, expires BIGINT NOT NULL DEFAULT 0);

CREATE TABLE IF NOT EXISTS bell_outbox (seq BIGSERIAL PRIMARY KEY, lane INTEGER NOT NULL, key_hash CHAR(64) NOT NULL DEFAULT '', envelope BYTEA NOT NULL, sent BIGINT NULL, attempts INTEGER NOT NULL DEFAULT 0, retry_at BIGINT NOT NULL DEFAULT 0, last_error TEXT NULL, dead BIGINT NULL);

CREATE INDEX IF NOT EXISTS bell_outbox_unsent ON bell_outbox(lane,seq) WHERE sent IS NULL AND dead IS NULL;

CREATE INDEX IF NOT EXISTS bell_outbox_sent ON bell_outbox(sent);

CREATE TABLE IF NOT EXISTS bell_outbox_dedup (claim_key CHAR(64) PRIMARY KEY, owner VARCHAR(64) NOT NULL, done INTEGER NOT NULL, expires BIGINT NOT NULL);

-- dove/outbox: inbox events for NATS JetStream, with events.enabled.
CREATE TABLE IF NOT EXISTS bell_events_lanes (lane INTEGER PRIMARY KEY, owner VARCHAR(64) NULL, expires BIGINT NOT NULL DEFAULT 0);

CREATE TABLE IF NOT EXISTS bell_events (seq BIGSERIAL PRIMARY KEY, lane INTEGER NOT NULL, key_hash CHAR(64) NOT NULL DEFAULT '', envelope BYTEA NOT NULL, sent BIGINT NULL, attempts INTEGER NOT NULL DEFAULT 0, retry_at BIGINT NOT NULL DEFAULT 0, last_error TEXT NULL, dead BIGINT NULL);

CREATE INDEX IF NOT EXISTS bell_events_unsent ON bell_events(lane,seq) WHERE sent IS NULL AND dead IS NULL;

CREATE INDEX IF NOT EXISTS bell_events_sent ON bell_events(sent);

CREATE TABLE IF NOT EXISTS bell_events_dedup (claim_key CHAR(64) PRIMARY KEY, owner VARCHAR(64) NOT NULL, done INTEGER NOT NULL, expires BIGINT NOT NULL);

-- hail: webhooks of the webhook channel.
CREATE TABLE IF NOT EXISTS bell_webhooks (
	seq        BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	id         TEXT        NOT NULL,
	tenant     TEXT        NOT NULL,
	order_key  TEXT        NULL,
	event_type TEXT        NOT NULL DEFAULT '',
	headers    JSONB       NOT NULL DEFAULT '{}',
	payload    BYTEA       NOT NULL,
	created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
	attempts   INTEGER     NOT NULL DEFAULT 0,
	due_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
	last_error TEXT        NULL,
	-- A failed dead-letter write, retried without sending the event again.
	dead_letter_pending BOOLEAN NOT NULL DEFAULT false
);

CREATE INDEX IF NOT EXISTS bell_webhooks_due ON bell_webhooks (tenant, due_at, seq);

CREATE INDEX IF NOT EXISTS bell_webhooks_key ON bell_webhooks (tenant, order_key, seq);

CREATE TABLE IF NOT EXISTS bell_webhooks_leases (
	tenant     TEXT        PRIMARY KEY,
	owner      TEXT        NOT NULL,
	expires_at TIMESTAMPTZ NOT NULL,
	strikes    INTEGER     NOT NULL DEFAULT 0
);

-- resil: the counters of the rate limits.
CREATE TABLE IF NOT EXISTS bell_limits (
	counter_key TEXT PRIMARY KEY,
	total BIGINT NOT NULL,
	expires_ms BIGINT NOT NULL
);
