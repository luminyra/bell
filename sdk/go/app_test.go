package bell_test

import (
	"context"
	"errors"
	"testing"

	"github.com/luminyra/bell/event"
	bell "github.com/luminyra/bell/sdk/go"
	"github.com/luminyra/dove"
	"github.com/luminyra/resil"
)

// A receiver that names its app is told of that app's events alone, and a
// consumer gives up on another's.
func TestEventsOfOneApp(t *testing.T) {
	told := 0
	e := bell.Events{InboxCreated: func(context.Context, event.Message[event.InboxItemData]) error { told++; return nil }}
	for _, c := range []struct {
		app, body string
		ok        bool
	}{
		{"shop", `{"type":"inbox.created","data":{"appId":"shop"}}`, true},
		{"", `{"type":"inbox.created","data":{"appId":"shop"}}`, true},
		{"blog", `{"type":"inbox.created","data":{"appId":"shop"}}`, false},
		{"shop", `{"type":"inbox.created","data":{}}`, false},
	} {
		told, e.AppID = 0, c.app
		err := e.Handle(t.Context(), "e1", []byte(c.body))
		if (err == nil) != c.ok || (told == 1) != c.ok || err != nil && !errors.Is(err, event.ErrMalformed) {
			t.Errorf("app %q, %s: told %d times, %v", c.app, c.body, told, err)
		}
	}
	e.AppID = "blog"
	if err := e.Dove()(t.Context(), dove.Message{ID: "e1", Payload: []byte(`{"type":"inbox.created","data":{"appId":"shop"}}`)}); !resil.IsStop(err) {
		t.Errorf("another app's event is tried again: %v", err)
	}
}
