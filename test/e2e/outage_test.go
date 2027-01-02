//go:build integration

package e2e

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/luminyra/bell/event"
	"github.com/luminyra/bell/internal/adapter/ward/wardtest"
	bellsdk "github.com/luminyra/bell/sdk/go"
	wardevent "github.com/luminyra/ward/event"
	"github.com/nats-io/nats.go/jetstream"
)

// internal returns the status and the body of a page of the internal
// listener.
func (e *env) internal(path string) (int, string) {
	e.t.Helper()
	req, err := http.NewRequestWithContext(e.t.Context(), http.MethodGet, "http://"+e.addrs["internal"].String()+path, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// connected waits for the gauge of the NATS connection to be value, with
// bell ready all the while.
func (e *env) connected(value string) {
	e.t.Helper()
	eventually(e.t, "messaging_client_connected "+value, func() bool {
		if code, body := e.internal("/readyz"); code != http.StatusOK {
			e.t.Fatalf("not ready: %d %s", code, body)
		}
		_, metrics := e.internal("/metrics")
		return slices.ContainsFunc(strings.Split(metrics, "\n"), func(line string) bool {
			return strings.HasPrefix(line, "messaging_client_connected{") && strings.HasSuffix(line, " "+value)
		})
	})
}

// TestNATSOutages starts bell without NATS, brings NATS up, stops it and
// starts it again: bell is ready and serves throughout, and what happened
// meanwhile is told once there is a connection.
func TestNATSOutages(t *testing.T) {
	t.Parallel()
	nats := newNATS(t)
	e := startOn(t, nats, `[ward.events]
enabled = true

[coffer]
enabled = true
`)
	ctx := t.Context()
	send := func(user, order string) {
		t.Helper()
		n, _, err := e.client.Send(ctx, bellsdk.Message{UserID: user, Template: "order.shipped", Data: map[string]string{"order": order}})
		if err != nil {
			t.Fatal(err)
		}
		e.settled(n.GetId())
	}
	e.user("alice", wardtest.User{}, "tok-alice")
	e.user("bob", wardtest.User{}, "tok-bob")

	// Without NATS.
	// It listens a moment before it is ready; from then on it has to stay so.
	eventually(t, "bell to be ready", func() bool { code, _ := e.internal("/readyz"); return code == http.StatusOK })
	e.connected("0")
	send("alice", "A-1")
	eventually(t, "the missing connection in the log", func() bool { return strings.Contains(e.log.String(), "not connected to NATS yet") })

	// NATS comes, with ward's stream: bell makes its own, publishes what
	// waited and hears of deletions.
	nats.start(t)
	js, err := jetstream.New(e.nc)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "ward's stream", func() bool {
		_, err := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{Name: "WARD_EVENTS", Subjects: []string{"ward.events.>"}})
		return err == nil
	})
	e.connected("1")
	created := func(want ...string) {
		t.Helper()
		var got []string
		eventually(t, "the inbox events "+strings.Join(want, ", "), func() bool {
			got = nil
			c, err := js.OrderedConsumer(ctx, "BELL_EVENTS", jetstream.OrderedConsumerConfig{FilterSubjects: []string{event.Subject("", appID, event.InboxCreated)}})
			if err != nil {
				return false
			}
			batch, err := c.FetchNoWait(100)
			if err != nil {
				return false
			}
			for m := range batch.Messages() {
				x, err := event.Decode[event.InboxItemData]("", m.Data())
				if err != nil {
					t.Fatal(err)
				}
				got = append(got, x.Data.Data["order"])
			}
			return len(got) >= len(want)
		})
		if !slices.Equal(got, want) {
			t.Errorf("inbox events %v, want %v", got, want)
		}
	}
	created("A-1")
	e.publishWard(js, "del_1", wardevent.UserDeleted, wardevent.UserData{AppID: appID, UserID: "bob", User: wardevent.User{UserID: "bob"}})
	e.deleted("bob")

	// NATS goes: nobody notices, and the log says so.
	nats.stop()
	e.connected("0")
	send("alice", "A-2")
	eventually(t, "the lost connection in the log", func() bool { return strings.Contains(e.log.String(), "disconnected from NATS") })

	nats.start(t)
	e.connected("1")
	created("A-1", "A-2")
	eventually(t, "ward's stream", func() bool { _, err := js.Stream(ctx, "WARD_EVENTS"); return err == nil })
	e.publishWard(js, "del_2", wardevent.UserDeleted, wardevent.UserData{AppID: appID, UserID: "alice", User: wardevent.User{UserID: "alice"}})
	e.deleted("alice")

	// bell stops in good time without it, which the harness checks.
	nats.stop()
	e.connected("0")
}
