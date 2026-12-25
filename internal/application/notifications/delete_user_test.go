//go:build integration

package notifications_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/writ"
)

// during runs do in the middle of a delivery: when a limit is asked, before
// anything is sent, or while a mail is on its way.
type during struct {
	senders
	limit, mail func()
}

func (d during) Allow(context.Context, string, notify.Channel, string) bool {
	if d.limit != nil {
		d.limit()
	}
	return true
}

func (d during) Email(context.Context, string, string, templates.Content, string) error {
	if d.mail != nil {
		d.mail()
	}
	return d.err
}

// contactHook runs do while ward is asked about a user.
type contactHook struct{ do func() }

func (contactHook) WeChatOpenID(context.Context, string, string, string) (string, error) {
	return "", nil
}

func (contactHook) ManagesCredentials(context.Context, string, string, string) (bool, error) {
	return true, nil
}

func (h contactHook) Contact(context.Context, string, string) (notifications.Contact, error) {
	h.do()
	return notifications.Contact{Found: true, Email: "u@example.com"}, nil
}

func (s *staged) none(t *testing.T) {
	t.Helper()
	if msgs := s.take(); len(msgs) > 0 {
		t.Errorf("still staged: %+v", msgs)
	}
}

// A user who is deleted while a notification for them is planned or sent
// leaves nothing behind, and what was at work stops without an error that
// would have it tried again.
func TestDeletedWhileAtWork(t *testing.T) {
	ctx := t.Context()
	user := notifications.DeletedUser{App: "a", ID: "u", Time: time.Now().Add(time.Hour)}
	mail := notifications.Draft{Recipient: notify.Recipient{UserID: "u"}, Template: "t", Channels: []notify.Channel{notify.Email}}
	gone := func(t *testing.T, s *notifications.Service, id string) {
		t.Helper()
		if _, err := s.Get(ctx, "a", id); !errors.Is(err, notify.ErrNotFound) {
			t.Errorf("the notification: %v", err)
		}
		if _, _, err := s.Send(ctx, "a", mail); !errors.Is(err, notify.ErrUserDeleted) {
			t.Errorf("a new one: %v", err)
		}
	}
	for name, failure := range map[string]error{"sent": nil, "failed": errors.New("try later"), "refused": notifications.ErrRefused} {
		t.Run(name, func(t *testing.T) {
			s, st := setup(t)
			s.Senders = during{senders: senders{failure}, mail: func() {
				if err := s.DeleteUser(ctx, user); err != nil {
					t.Error(err)
				}
			}}
			n, _, err := s.Send(ctx, "a", mail)
			if err != nil {
				t.Fatal(err)
			}
			run(t, s, st)
			gone(t, s, n.ID)
			st.none(t)
		})
	}
	t.Run("planned", func(t *testing.T) {
		s, st := setup(t)
		s.Directory = contactHook{func() {
			if err := s.DeleteUser(ctx, user); err != nil {
				t.Error(err)
			}
		}}
		n, _, err := s.Send(ctx, "a", mail)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Plan(ctx, string(st.take()[0].Payload)); !errors.Is(err, writ.ErrConflict) {
			t.Errorf("planning: %v", err)
		}
		if err := s.Plan(ctx, n.ID); err != nil { // as the relay does next.
			t.Error(err)
		}
		if err := s.GiveUp(ctx, notifications.TopicPlan, n.ID, "x"); err != nil {
			t.Error(err)
		}
		gone(t, s, n.ID)
		st.none(t)
	})
	t.Run("put in the inbox", func(t *testing.T) {
		s, st := setup(t)
		s.Limits = during{limit: func() {
			if err := s.DeleteUser(ctx, user); err != nil {
				t.Error(err)
			}
		}}
		n, _, err := s.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{UserID: "u"}, Template: "i", Data: map[string]string{"x": "X"}})
		if err != nil {
			t.Fatal(err)
		}
		run(t, s, st)
		gone(t, s, n.ID)
		if p, err := s.Inbox(ctx, notifications.User{App: "a", ID: "u"}, 0, notifications.Cursor{}, false); err != nil || len(p.Items) != 0 {
			t.Errorf("the inbox: %+v %v", p, err)
		}
	})
}

// Of notifications to a bare address, those are the user's that went to one
// they had verified, up to the deletion: whoever has the address next is
// someone else.
func TestDeletedAddresses(t *testing.T) {
	s, _ := setup(t)
	ctx := t.Context()
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clock := at
	s.Now = func() time.Time { return clock }
	send := func(app string, r notify.Recipient) string {
		t.Helper()
		n, _, err := s.Send(ctx, app, notifications.Draft{Recipient: r, Template: "s", Channels: []notify.Channel{notify.Email}})
		if err != nil {
			t.Fatal(err)
		}
		return n.ID
	}
	s.Apps["b"] = s.Apps["a"]
	mine := []string{send("a", notify.Recipient{Email: "U@example.com"}), send("a", notify.Recipient{Phone: "+15550001111"}), send("a", notify.Recipient{UserID: "u"})}
	other := []string{
		send("a", notify.Recipient{Email: "x@example.com"}), send("b", notify.Recipient{Email: "u@example.com"}),
		send("a", notify.Recipient{UserID: "v", Email: "u@example.com"}), send("b", notify.Recipient{UserID: "u"}),
	}
	clock = at.Add(time.Minute)
	other = append(other, send("a", notify.Recipient{Email: "u@example.com"}))
	u := notifications.DeletedUser{App: "a", ID: "u", Email: "u@example.com", Phone: "+15550001111", Time: at.Add(time.Second)}
	for range 2 { // the event may come again.
		if err := s.DeleteUser(ctx, u); err != nil {
			t.Fatal(err)
		}
		for _, id := range mine {
			if _, err := s.Find(ctx, id); !errors.Is(err, notify.ErrNotFound) {
				t.Errorf("%s is left: %v", id, err)
			}
		}
		for i, id := range other {
			if _, err := s.Find(ctx, id); err != nil {
				t.Errorf("another's %d: %v", i, err)
			}
		}
	}
	// Without an address, notifications to none are nobody's.
	if err := s.DeleteUser(ctx, notifications.DeletedUser{App: "a", ID: "w", Time: clock}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Find(ctx, other[0]); err != nil {
		t.Error(err)
	}
	if err := s.DeleteUser(ctx, notifications.DeletedUser{App: "unknown", ID: "u"}); err != nil {
		t.Errorf("an app that bell does not serve: %v", err)
	}
	if err := s.DeleteUser(ctx, notifications.DeletedUser{App: "a"}); !errors.Is(err, notify.ErrInvalid) {
		t.Errorf("nobody: %v", err)
	}
}

// Whatever is written for a user while they are deleted is either deleted
// with them or refused.
func TestDeletedAmongWrites(t *testing.T) {
	s, st := setup(t)
	ctx := t.Context()
	u := notifications.User{App: "a", ID: "u"}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range 8 {
		wg.Go(func() {
			<-start
			for j := range 10 {
				d := notifications.Draft{Recipient: notify.Recipient{UserID: "u"}, Template: "i", Data: map[string]string{"x": "X"}, IdempotencyKey: fmt.Sprint(i, j)}
				n, _, err := s.Send(ctx, "a", d)
				if errors.Is(err, notify.ErrUserDeleted) {
					continue
				}
				if err != nil {
					t.Error(err)
					return
				}
				// What the relay would do; it tries a conflict again.
				_ = s.Plan(ctx, n.ID)
				if n, err := s.Find(ctx, n.ID); err == nil {
					for _, x := range n.Deliveries {
						_ = s.Deliver(ctx, x.ID())
					}
				}
				if _, err := s.SetPreferences(ctx, u, notify.Preferences{Locale: "en"}); err != nil && !errors.Is(err, notify.ErrUserDeleted) {
					t.Error(err)
				}
			}
		})
	}
	close(start)
	time.Sleep(20 * time.Millisecond)
	for err := errors.New("not yet"); err != nil; { // a deadlock has the event come again.
		if err = s.DeleteUser(ctx, notifications.DeletedUser{App: "a", ID: "u", Time: time.Now()}); err != nil {
			t.Log(err)
		}
	}
	wg.Wait()
	st.take()
	if p, err := s.Inbox(ctx, u, 0, notifications.Cursor{}, false); err != nil || len(p.Items) != 0 {
		t.Errorf("the inbox: %d %v", len(p.Items), err)
	}
	if p, err := s.Preferences(ctx, u); err != nil || p.Locale != "" {
		t.Errorf("preferences: %+v %v", p, err)
	}
	for i := range 8 {
		for j := range 10 {
			if _, err := s.Store.ByIdempotencyKey(ctx, "a", fmt.Sprint(i, j)); !errors.Is(err, notify.ErrNotFound) {
				t.Fatalf("notification %d %d is left: %v", i, j, err)
			}
		}
	}
}

func words(o notify.Outcome) string {
	if o == notify.Superseded {
		return "missing"
	}
	return "done"
}

// A round of a thread that is settled closes what was asked for in it, in
// whichever order things come.
func TestCloseThread(t *testing.T) {
	ctx := t.Context()
	u, at := notifications.User{App: "a", ID: "u"}, time.Now()
	ask := func(at time.Time) notifications.Draft {
		return notifications.Draft{
			Recipient: notify.Recipient{UserID: "u"}, Template: "i", Data: map[string]string{"x": "X"},
			Thread: notify.Thread{Key: "k", Time: at}, ExpireTime: time.Now().Add(time.Hour),
		}
	}
	item := func(t *testing.T, s *notifications.Service, i int) notify.InboxItem {
		t.Helper()
		p, err := s.Inbox(ctx, u, 0, notifications.Cursor{}, false)
		if err != nil || len(p.Items) <= i {
			t.Fatalf("inbox: %+v %v", p, err)
		}
		return p.Items[i]
	}
	closing := func(at time.Time, o notify.Outcome) notifications.CloseThread {
		return notifications.CloseThread{App: "a", Thread: notify.Thread{Key: "k", Time: at}, Outcome: o, Words: words}
	}

	t.Run("an open item", func(t *testing.T) {
		s, st := setup(t)
		for _, at := range []time.Time{at, at.Add(time.Second)} {
			if _, _, err := s.Send(ctx, "a", ask(at)); err != nil {
				t.Fatal(err)
			}
			run(t, s, st)
		}
		if it := item(t, s, 0); it.Title != "Do X" || !it.CloseTime.IsZero() || it.ExpireTime.IsZero() {
			t.Errorf("open: %+v", it)
		}
		if err := s.CloseThread(ctx, closing(at.Add(time.Second), notify.Approved)); err != nil {
			t.Fatal(err)
		}
		it := item(t, s, 0)
		if it.Title != "Done X" || it.Outcome != notify.Approved || it.CloseTime.IsZero() || !it.ReadTime.IsZero() {
			t.Errorf("closed: %+v", it)
		}
		// The one of the round before is superseded, in its old words since
		// there are none for that.
		if it := item(t, s, 1); it.Title != "Do X" || it.Outcome != notify.Superseded || it.CloseTime.IsZero() {
			t.Errorf("superseded: %+v", it)
		}
		if got := st.names(); !slices.Equal(got[len(got)-2:], []string{notify.EventInboxItemClosed, notify.EventInboxItemClosed}) {
			t.Errorf("events: %v", got)
		}
		// An approval may be taken back; nothing else changes any more.
		for _, x := range []struct{ outcome, want notify.Outcome }{
			{notify.Lapsed, notify.Approved}, {notify.Canceled, notify.Approved}, {notify.Denied, notify.Denied}, {notify.Approved, notify.Denied},
		} {
			if err := s.CloseThread(ctx, closing(at.Add(time.Second), x.outcome)); err != nil {
				t.Fatal(err)
			}
			if it := item(t, s, 0); it.Outcome != x.want {
				t.Errorf("then %s: %+v", x.outcome, it)
			}
		}
		// A notification of a round that is over comes too late; the next
		// round is open.
		if _, _, err := s.Send(ctx, "a", ask(at.Add(time.Second))); !errors.Is(err, notify.ErrThreadClosed) {
			t.Errorf("late: %v", err)
		}
		if _, _, err := s.Send(ctx, "a", ask(at.Add(2*time.Second))); err != nil {
			t.Error(err)
		}
	})
	t.Run("before it is delivered", func(t *testing.T) {
		s, st := setup(t)
		n, _, err := s.Send(ctx, "a", ask(at))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.CloseThread(ctx, closing(at, notify.Denied)); err != nil {
			t.Fatal(err)
		}
		run(t, s, st)
		if got := states(t, s, n.ID); !slices.Equal(got, []string{"inbox expired expired"}) {
			t.Errorf("deliveries: %v", got)
		}
	})
	t.Run("while it is delivered", func(t *testing.T) {
		s, st := setup(t)
		s.Limits = during{limit: func() {
			if err := s.CloseThread(ctx, closing(at, notify.Denied)); err != nil {
				t.Error(err)
			}
		}}
		n, _, err := s.Send(ctx, "a", ask(at))
		if err != nil {
			t.Fatal(err)
		}
		run(t, s, st)
		if got := states(t, s, n.ID); !slices.Equal(got, []string{"inbox expired expired"}) {
			t.Errorf("deliveries: %v", got)
		}
		if p, err := s.Inbox(ctx, u, 0, notifications.Cursor{}, false); err != nil || len(p.Items) != 0 {
			t.Errorf("the inbox: %+v %v", p, err)
		}
	})
	t.Run("marks are forgotten", func(t *testing.T) {
		s, _ := setup(t)
		if err := s.CloseThread(ctx, closing(at, notify.Denied)); err != nil {
			t.Fatal(err)
		}
		s.Now = func() time.Time { return time.Now().Add(2 * time.Hour) }
		if n, err := s.Housekeep(ctx, time.Hour, time.Hour); err != nil || n != 1 {
			t.Errorf("housekeeping: %d %v", n, err)
		}
		if err := s.CloseThread(ctx, notifications.CloseThread{App: "a"}); !errors.Is(err, notify.ErrInvalid) {
			t.Errorf("no thread: %v", err)
		}
	})
}
