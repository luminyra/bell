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

func TestDeletions(t *testing.T) {
	at := time.Date(2026, 5, 1, 8, 0, 0, 0, time.UTC)
	e := &eraser{}
	handle := func(typ event.Type, data any) error {
		t.Helper()
		body, err := json.Marshal(event.Message[any]{Type: typ, Timestamp: at, Data: data})
		if err != nil {
			t.Fatal(err)
		}
		return ward.Deletions(e).Handle(t.Context(), "evt", body)
	}
	user := event.UserData{AppID: "shop", UserID: "u", User: event.User{UserID: "u", Email: "u@example.com", EmailVerified: true, Phone: "+15550001111"}}
	machine := event.MachineData{AppID: "shop", UserID: "machine_1"}
	for typ, data := range map[event.Type]any{
		event.UserCreated: user, event.UserUpdated: user, event.MachineCreated: machine, event.MachineUpdated: machine, event.SessionEnded: event.SessionData{},
	} {
		if err := handle(typ, data); err != nil || len(e.got) != 0 {
			t.Errorf("%s: %+v %v", typ, e.got, err)
		}
	}
	if err := errors.Join(handle(event.UserDeleted, user), handle(event.MachineDeleted, machine)); err != nil {
		t.Fatal(err)
	}
	// The phone number was never verified: it may be someone else's.
	want := []notifications.DeletedUser{{App: "shop", ID: "u", Email: "u@example.com", Time: at}, {App: "shop", ID: "machine_1", Time: at}}
	if !slices.Equal(e.got, want) {
		t.Errorf("deleted: %+v", e.got)
	}
	// Nor may the address be theirs: someone else's notifications would go.
	user.User.EmailVerified, user.User.PhoneVerified = false, true
	if err := handle(event.UserDeleted, user); err != nil || e.got[2] != (notifications.DeletedUser{App: "shop", ID: "u", Phone: "+15550001111", Time: at}) {
		t.Errorf("deleted: %+v %v", e.got[2], err)
	}
	e.err = errors.New("the database is away")
	if err := handle(event.UserDeleted, user); !errors.Is(err, e.err) {
		t.Errorf("a failure: %v", err)
	}
}
