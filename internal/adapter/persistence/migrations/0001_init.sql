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
	-- The version of the template in the database; 0 is the configuration's.
	template_version INTEGER    NOT NULL DEFAULT 0,
	category        TEXT        NOT NULL,
	data            JSONB       NOT NULL DEFAULT '{}',
	channels        TEXT        NOT NULL DEFAULT '',
	locale          TEXT        NOT NULL DEFAULT '',
	idempotency_key TEXT        NULL,
	state           TEXT        NOT NULL,
	created_at      TIMESTAMPTZ NOT NULL,
	expires_at      TIMESTAMPTZ NULL,
	-- What it asks for, when that is settled at some time, and when that round
	-- of asking began.
	thread          TEXT        NOT NULL DEFAULT '',
	thread_at       TIMESTAMPTZ NULL,
	-- Whose credential managers alone may see it; empty for no such limit.
	organization_id TEXT        NOT NULL DEFAULT ''
);

CREATE UNIQUE INDEX notifications_idempotency ON notifications (app_id, idempotency_key) WHERE idempotency_key IS NOT NULL;

CREATE INDEX notifications_created ON notifications (created_at);
-- The console lists notifications, of an app or a recipient.
CREATE INDEX notifications_app ON notifications (app_id, created_at, id);
CREATE INDEX notifications_user ON notifications (user_id) WHERE user_id <> '';
CREATE INDEX notifications_email ON notifications (lower(email)) WHERE email <> '';
CREATE INDEX notifications_phone ON notifications (phone) WHERE phone <> '';
CREATE INDEX notifications_thread ON notifications (app_id, thread) WHERE thread <> '';
-- Those that wait for a decision, of people who may stop being allowed to.
CREATE INDEX notifications_restricted ON notifications (expires_at) WHERE organization_id <> '';

-- Up to when each thread was closed: a notification of an earlier round that
-- comes late is not sent. Kept as long as notifications are.
CREATE TABLE closed_threads (
	app_id    TEXT        NOT NULL,
	thread    TEXT        NOT NULL,
	through   TIMESTAMPTZ NOT NULL,
	closed_at TIMESTAMPTZ NOT NULL,
	PRIMARY KEY (app_id, thread)
);

CREATE INDEX closed_threads_closed ON closed_threads (closed_at);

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
	-- The failed delivery that an operator had sent again as this one.
	resend_of       TEXT        NOT NULL DEFAULT '',
	created_at      TIMESTAMPTZ NOT NULL,
	updated_at      TIMESTAMPTZ NOT NULL,
	deliver_at      TIMESTAMPTZ NULL,
	version         BIGINT      NOT NULL DEFAULT 1
);

CREATE INDEX deliveries_notification ON deliveries (notification_id, created_at, id);
-- Texts that wait for the provider's delivery report.
CREATE INDEX deliveries_reports ON deliveries (provider_id) WHERE channel = 'sms' AND state = 'sent';
CREATE INDEX deliveries_waiting ON deliveries (updated_at, id) WHERE channel = 'sms' AND state = 'sent';
-- A delivery is sent again once.
CREATE UNIQUE INDEX deliveries_resend ON deliveries (resend_of) WHERE resend_of <> '';
-- The console counts deliveries by time and finds them by address.
CREATE INDEX deliveries_created ON deliveries (created_at);
CREATE INDEX deliveries_address ON deliveries (lower(address)) WHERE address <> '';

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
	read_at         TIMESTAMPTZ NULL,
	-- Until when it asks for something, when that was settled, and how.
	expires_at      TIMESTAMPTZ NULL,
	closed_at       TIMESTAMPTZ NULL,
	outcome         TEXT        NOT NULL DEFAULT ''
);

CREATE INDEX inbox_items_notification ON inbox_items (notification_id);

CREATE INDEX inbox_items_user ON inbox_items (app_id, user_id, created_at DESC, id DESC);

CREATE INDEX inbox_items_unread ON inbox_items (app_id, user_id, created_at) WHERE read_at IS NULL;

CREATE INDEX inbox_items_read ON inbox_items (read_at) WHERE read_at IS NOT NULL;

-- What still asks for something, by when it stops.
CREATE INDEX inbox_items_open ON inbox_items (expires_at) WHERE expires_at IS NOT NULL AND closed_at IS NULL;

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

-- The users that ward deleted, for good, so that nothing is made for them
-- again. digest is the SHA-256 of the app and the user ID, in hex, which
-- tells of nobody who does not know the ID already.
CREATE TABLE deleted_users (
	digest     TEXT        PRIMARY KEY,
	deleted_at TIMESTAMPTZ NOT NULL
);

-- An app's templates, which come before those of the configuration once a
-- version is live. content is the draft, at revision; live is the published
-- version in use, 0 for none, and latest the last one published.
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

-- The published versions of the templates, which never change. revision is
-- that of the draft each was published from.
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

-- Templates that operators sent as a test, each request once. digest is the
-- SHA-256 of what was asked; state is pending until the outcome is known.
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

-- wake: the audit log of what operators and admin keys changed.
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
