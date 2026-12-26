//go:build integration

package outbound_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/luminyra/bell/event"
	"github.com/luminyra/bell/internal/adapter/outbound"
	"github.com/luminyra/bell/internal/adapter/persistence"
	"github.com/luminyra/bell/internal/adapter/persistence/migrations"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/cask"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/dove"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/hail"
)

type directory struct{}

func (directory) ManagesCredentials(context.Context, string, string, string) (bool, error) {
	return true, nil
}

func (directory) HoldsRole(context.Context, string, string, []string) (bool, error) { return true, nil }

func (directory) WeChatOpenID(context.Context, string, string, string) (string, error) {
	return "", nil
}

func (directory) Contact(context.Context, string, string) (notifications.Contact, error) {
	return notifications.Contact{Found: true}, nil
}

type senders struct{}

func (senders) Email(context.Context, string, string, templates.Content, string) (string, error) {
	return "", nil
}
func (senders) Chat(context.Context, string, notify.Channel, notifications.ChatMessage) (string, error) {
	return "", nil
}
func (senders) SMS(context.Context, string, notifications.SMSMessage) (string, error) { return "", nil }
func (senders) Push(context.Context, string, string, templates.Content, notify.Notification) error {
	return nil
}
func (senders) Webhook(context.Context, string, hail.Event) error { return nil }

// envelope is a staged message as dove/outbox stores it.
type envelope struct {
	ID, Topic, Key string
	Payload        []byte
	Headers        map[string]string
	Time           time.Time
	DeliverAt      time.Time
}

func staged(t *testing.T, db *cask.DB, table string) []envelope {
	t.Helper()
	raw, err := db.List[[]byte](t.Context(), "SELECT envelope FROM "+table+" ORDER BY seq", cask.Args{})
	if err != nil {
		t.Fatal(err)
	}
	out := make([]envelope, len(raw))
	for i, b := range raw {
		if err := json.Unmarshal(b, &out[i]); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

type fixture struct {
	db          *cask.DB
	service     *notifications.Service
	work, event *outbox.Outbox
}

func setup(t *testing.T, events bool) fixture {
	t.Helper()
	db := casktest.Open(t, "BELL_TEST_DATABASE_URL", migrations.FS)
	work, err := outbox.New(db.Pool(), outbox.Config{Table: "bell_outbox", Dialect: outbox.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	box, err := outbox.New(db.Pool(), outbox.Config{Table: "bell_events", Dialect: outbox.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	queue, err := hail.NewQueue(db.Pool(), hail.QueueConfig{Table: "bell_webhooks", TxOf: db.TxOf})
	if err != nil {
		t.Fatal(err)
	}
	set, err := templates.Load(templates.Options{
		Categories: []templates.Category{{Name: "c"}},
		Templates:  []templates.Template{{Name: "i", Category: "c", Channels: []notify.Channel{notify.Inbox}}},
	}, fstest.MapFS{"en.toml": {Data: []byte("i = { inbox = { title = \"Hi\", body = \"There\" } }")}})
	if err != nil {
		t.Fatal(err)
	}
	e := &outbound.Events{Queue: queue, Accepts: func(app string, t event.Type) bool { return t == event.InboxCreated }}
	var eventBox *outbox.Outbox
	if events {
		eventBox = box
	}
	return fixture{db: db, work: work, event: box, service: &notifications.Service{
		Store: persistence.New(db), Directory: directory{}, Senders: senders{}, Templates: set,
		Apps: notifications.AppMap{"a": {}}, Commit: e.Commit(db, work, eventBox),
	}}
}

// TestCommitContract runs a notification through the commands on the real
// outboxes and checks every message they stage, as the relays read them.
func TestCommitContract(t *testing.T) {
	f := setup(t, true)
	ctx := t.Context()
	n, _, err := f.service.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{UserID: "u"}, Template: "i"})
	if err != nil {
		t.Fatal(err)
	}
	work := staged(t, f.db, "bell_outbox")
	if len(work) != 1 || work[0].Topic != notifications.TopicPlan || work[0].Key != n.ID || string(work[0].Payload) != n.ID || work[0].ID == "" {
		t.Fatalf("plan: %+v", work)
	}
	if err := f.service.Plan(ctx, n.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := f.service.Get(ctx, "a", n.ID)
	id := got.Deliveries[0].ID()
	work = staged(t, f.db, "bell_outbox")
	if len(work) != 2 || work[1].Topic != notifications.TopicDeliver || work[1].Key != id || string(work[1].Payload) != id || !work[1].DeliverAt.IsZero() {
		t.Fatalf("deliver: %+v", work)
	}
	if err := f.service.Deliver(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.MarkAllRead(ctx, notifications.User{App: "a", ID: "u"}, time.Time{}); err != nil {
		t.Fatal(err)
	}

	events := staged(t, f.db, "bell_events")
	var types []string
	for _, m := range events {
		var msg event.Message[json.RawMessage]
		if err := json.Unmarshal(m.Payload, &msg); err != nil {
			t.Fatal(err)
		}
		types = append(types, string(msg.Type))
		h := m.Headers
		if len(h) != 4 {
			t.Errorf("event %s has headers beyond bell's: %v", msg.Type, h)
		}
		if m.Topic != event.Subject("", "a", msg.Type) || m.Key != "a\x00u" || m.ID == "" || !m.Time.Equal(msg.Timestamp) ||
			h[dove.HeaderContentType] != "application/json" || h[event.HeaderType] != string(msg.Type) || h[event.HeaderApp] != "a" || h[event.HeaderUser] != "u" {
			t.Errorf("event %s: %+v", msg.Type, m)
		}
		switch msg.Type {
		case event.InboxCreated:
			var d event.InboxItemData
			_ = json.Unmarshal(msg.Data, &d)
			if d.ItemID != id || d.NotificationID != n.ID || d.Title != "Hi" || d.Body != "There" || d.UnreadCount != 1 || d.UserID != "u" || d.AppID != "a" {
				t.Errorf("inbox.created: %+v", d)
			}
			// The endpoint takes it: queued with the same ID and body.
			hook, err := f.db.Get[struct {
				ID      string `db:"id"`
				Type    string `db:"event_type"`
				Payload []byte `db:"payload"`
			}](ctx, "SELECT id, event_type, payload FROM bell_webhooks", cask.Args{})
			if err != nil || hook.ID != m.ID || hook.Type != string(event.InboxCreated) || string(hook.Payload) != string(m.Payload) {
				t.Errorf("webhook: %+v %v", hook, err)
			}
		case event.DeliveryFinished:
			var d event.DeliveryData
			_ = json.Unmarshal(msg.Data, &d)
			if d.DeliveryID != id || d.State != "delivered" || d.Channel != "inbox" || d.Attempts != 1 || !d.FinishTime.Equal(msg.Timestamp) {
				t.Errorf("delivery.finished: %+v", d)
			}
		case event.InboxRead:
			var d event.InboxReadData
			_ = json.Unmarshal(msg.Data, &d)
			if !d.All || d.UnreadCount != 0 || len(d.ItemIDs) != 0 {
				t.Errorf("inbox.read: %+v", d)
			}
		}
	}
	if !slices.Equal(types, []string{"inbox.created", "delivery.finished", "inbox.read"}) {
		t.Errorf("events: %v", types)
	}
	// Only the webhook the endpoint takes was queued.
	if n, err := f.db.Get[int64](ctx, "SELECT count(*) FROM bell_webhooks", cask.Args{}); err != nil || n != 1 {
		t.Errorf("webhooks: %d %v", n, err)
	}
}

// TestCommitWithoutEvents stages bell's work but no events when the events
// outbox is off, and still queues webhooks.
func TestCommitWithoutEvents(t *testing.T) {
	f := setup(t, false)
	ctx := t.Context()
	n, _, err := f.service.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{UserID: "u"}, Template: "i"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.service.Plan(ctx, n.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := f.service.Get(ctx, "a", n.ID)
	if err := f.service.Deliver(ctx, got.Deliveries[0].ID()); err != nil {
		t.Fatal(err)
	}
	if len(staged(t, f.db, "bell_outbox")) != 2 || len(staged(t, f.db, "bell_events")) != 0 {
		t.Error("staged events without an events outbox")
	}
	if n, err := f.db.Get[int64](ctx, "SELECT count(*) FROM bell_webhooks", cask.Args{}); err != nil || n != 1 {
		t.Errorf("webhooks: %d %v", n, err)
	}
	// A refused command stages nothing.
	if _, _, err := f.service.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{UserID: "u"}, Template: "none"}); err == nil {
		t.Fatal("sent an unknown template")
	}
	if len(staged(t, f.db, "bell_outbox")) != 2 {
		t.Error("a refused command staged its plan")
	}
}

// TestSchema checks that the migration holds the outboxes' schema verbatim.
func TestSchema(t *testing.T) {
	f := setup(t, true)
	sql, err := migrations.FS.ReadFile("0001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, box := range []*outbox.Outbox{f.work, f.event} {
		for _, stmt := range box.Schema() {
			if !strings.Contains(string(sql), stmt) {
				t.Errorf("0001_init.sql lacks %s", stmt)
			}
		}
	}
}
