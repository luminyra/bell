package event_test

import (
	"errors"
	"testing"

	"github.com/luminyra/bell/api/event"
)

func TestSubjects(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{event.Subject("", "shop", event.InboxCreated), "bell.events.shop.inbox.created"},
		{event.Subject("x", "shop", event.InboxRead), "x.shop.inbox.read"},
		{event.Subjects("", ""), "bell.events.>"},
		{event.Subjects("x", "shop"), "x.shop.>"},
	} {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
	if len(event.Types) != 4 {
		t.Error(event.Types)
	}
}

func TestDecode(t *testing.T) {
	body := []byte(`{"type":"delivery.finished","data":{"deliveryId":"d1","state":"failed"}}`)
	typ, err := event.TypeOf(body)
	if err != nil || typ != event.DeliveryFinished {
		t.Fatal(typ, err)
	}
	m, err := event.Decode[event.DeliveryData]("e1", body)
	if err != nil || m.ID != "e1" || m.Data.DeliveryID != "d1" || m.Data.State != "failed" {
		t.Fatal(m, err)
	}
	if _, err := event.TypeOf([]byte("{")); !errors.Is(err, event.ErrMalformed) {
		t.Error(err)
	}
	if _, err := event.Decode[event.DeliveryData]("e", []byte(`{"data":[]}`)); !errors.Is(err, event.ErrMalformed) {
		t.Error(err)
	}
}
