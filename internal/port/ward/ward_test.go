package ward_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/port/ward"
	"github.com/luminyra/ward/event"
)

type eraser struct {
	got []notifications.DeletedUser
	err error
}

func (e *eraser) DeleteUser(_ context.Context, u notifications.DeletedUser) error {
	e.got = append(e.got, u)
	return e.err
}

func (e *eraser) app(_ context.Context, m event.Message[event.AppData]) error {
	e.got = append(e.got, notifications.DeletedUser{App: m.Data.AppID})
	return e.err
}

func TestDeletions(t *testing.T) {
	at := time.Date(2026, 5, 1, 8, 0, 0, 0, time.UTC)
	e := &eraser{}
	handle := func(typ event.Type, data any) error {
		t.Helper()
		body, err := json.Marshal(event.Message[any]{Type: typ, Timestamp: at, Data: data})
		if err != nil {
			t.Fatal(err)
		}
		return ward.Deletions(e, e.app).Handle(t.Context(), "evt", body)
	}
	user := event.UserData{AppID: "shop", UserID: "u", User: event.User{UserID: "u"}}
	machine := event.MachineData{AppID: "shop", UserID: "machine_1"}
	for typ, data := range map[event.Type]any{
		event.UserCreated: user, event.UserUpdated: user, event.MachineCreated: machine, event.MachineUpdated: machine, event.SessionEnded: event.SessionData{},
	} {
		if err := handle(typ, data); err != nil || len(e.got) != 0 {
			t.Errorf("%s: %+v %v", typ, e.got, err)
		}
	}
	if err := errors.Join(handle(event.UserDeleted, user), handle(event.MachineDeleted, machine), handle(event.AppDeleted, event.AppData{AppID: "shop"})); err != nil {
		t.Fatal(err)
	}
	want := []notifications.DeletedUser{{App: "shop", ID: "u"}, {App: "shop", ID: "machine_1"}, {App: "shop"}}
	if !slices.Equal(e.got, want) {
		t.Errorf("deleted: %+v", e.got)
	}
	e.err = errors.New("the database is away")
	if err := handle(event.UserDeleted, user); !errors.Is(err, e.err) {
		t.Errorf("a failure: %v", err)
	}
}
