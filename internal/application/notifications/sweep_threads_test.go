//go:build integration

package notifications_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/domain/notify"
)

// asked sends a request for a decision to users of the inbox, which only the
// credential managers of org may see.
func asked(t *testing.T, s *notifications.Service, at time.Time, users ...string) []string {
	t.Helper()
	var ids []string
	for _, u := range users {
		n, _, err := s.Send(t.Context(), "a", notifications.Draft{
			Recipient: notify.Recipient{UserID: u}, Template: "i", Data: map[string]string{"x": "X"},
			Thread: notify.Thread{Key: "k", Time: at}, Organization: "org", ExpireTime: at.Add(time.Hour),
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, n.ID)
	}
	return ids
}

var errStuck = errors.New("stuck")

// stuck is a store that cannot close some threads.
type stuck struct {
	notifications.Store
	thread func(key string) bool
}

func (s stuck) CloseThread(ctx context.Context, app string, t notify.Thread, user string, at time.Time) ([]notify.Notification, []notify.InboxItem, error) {
	if s.thread(t.Key) {
		return nil, nil, errStuck
	}
	return s.Store.CloseThread(ctx, app, t, user, at)
}

func outcomes(t *testing.T, s *notifications.Service, user string) []string {
	t.Helper()
	p, err := s.Inbox(t.Context(), notifications.User{App: "a", ID: user}, 0, notifications.Cursor{}, false)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, it := range p.Items {
		if it.CloseTime.IsZero() != (it.Outcome == "") {
			t.Errorf("half closed: %+v", it)
		}
		out = append(out, it.Title+" "+string(it.Outcome))
	}
	return out
}

// sweeping is words for any round.
func sweeping(_ notify.Thread, o notify.Outcome) string { return words(o) }

func TestSweepThreads(t *testing.T) {
	ctx, at := t.Context(), time.Now()
	want := func(t *testing.T, s *notifications.Service, user string, items ...string) {
		t.Helper()
		if got := outcomes(t, s, user); !slices.Equal(got, items) {
			t.Errorf("inbox of %s: %q, want %q", user, got, items)
		}
	}
	t.Run("overdue", func(t *testing.T) {
		s, st := setup(t)
		asked(t, s, at, "u", "v")
		run(t, s, st)
		if err := s.SweepThreads(ctx, sweeping); err != nil {
			t.Fatal(err)
		}
		want(t, s, "u", "Do X ")
		// The event that it expired never comes.
		s.Now = func() time.Time { return at.Add(2 * time.Hour) }
		for range 2 {
			if err := s.SweepThreads(ctx, sweeping); err != nil {
				t.Fatal(err)
			}
		}
		want(t, s, "u", "Done X expired")
		want(t, s, "v", "Done X expired")
		if got := st.names(); slices.Index(got, notify.EventInboxItemClosed) != len(got)-2 {
			t.Errorf("events: %v", got)
		}
		// It had been approved in time, which NATS held back.
		if err := s.CloseThread(ctx, notifications.CloseThread{App: "a", Thread: notify.Thread{Key: "k", Time: at}, Outcome: notify.Approved, Words: words}); err != nil {
			t.Fatal(err)
		}
		want(t, s, "u", "Done X approved")
	})
	t.Run("some cannot be closed", func(t *testing.T) {
		s, st := setup(t)
		const batch = 100 // sweepBatch
		for i := range batch + 2 {
			if _, _, err := s.Send(ctx, "a", notifications.Draft{
				Recipient: notify.Recipient{UserID: "u"}, Template: "i", Data: map[string]string{"x": "X"},
				Thread: notify.Thread{Key: fmt.Sprintf("k%03d", i), Time: at}, ExpireTime: at.Add(time.Hour),
			}); err != nil {
				t.Fatal(err)
			}
		}
		run(t, s, st)
		s.Now = func() time.Time { return at.Add(2 * time.Hour) }
		store := s.Store
		// More than a batch of them, and all but the last.
		s.Store = stuck{store, func(thread string) bool { return thread != fmt.Sprintf("k%03d", batch+1) }}
		if err := s.SweepThreads(ctx, sweeping); !errors.Is(err, errStuck) {
			t.Errorf("error: %v", err)
		}
		if got := outcomes(t, s, "u"); got[0] != "Done X expired" || slices.Contains(got[1:], "Done X expired") {
			t.Errorf("inbox: %q", got)
		}
		s.Store = store
		if err := s.SweepThreads(ctx, sweeping); err != nil {
			t.Fatal(err)
		}
		if got := outcomes(t, s, "u"); slices.Contains(got, "Do X ") {
			t.Errorf("inbox: %q", got)
		}
	})
	t.Run("one may no longer decide", func(t *testing.T) {
		s, st := setup(t)
		asked(t, s, at, "u", "v")
		run(t, s, st)
		s.Directory = directory{t: t, left: []string{"u"}, err: errors.New("ward is down")}
		if err := s.SweepThreads(ctx, sweeping); err == nil {
			t.Error("no error")
		}
		want(t, s, "u", "Do X ")
		s.Directory = directory{t: t, left: []string{"u"}}
		if err := s.SweepThreads(ctx, sweeping); err != nil {
			t.Fatal(err)
		}
		want(t, s, "u", "Done X withdrawn")
		want(t, s, "v", "Do X ")
		// The others still decide, which changes nothing for who left.
		if err := s.CloseThread(ctx, notifications.CloseThread{App: "a", Thread: notify.Thread{Key: "k", Time: at}, Outcome: notify.Denied, Words: words}); err != nil {
			t.Fatal(err)
		}
		want(t, s, "u", "Done X withdrawn")
		want(t, s, "v", "Done X denied")
	})
	t.Run("before it is delivered", func(t *testing.T) {
		s, st := setup(t)
		ids := asked(t, s, at, "u", "v")
		planned := st.take()
		for _, m := range planned {
			if err := s.Plan(ctx, string(m.Payload)); err != nil {
				t.Fatal(err)
			}
		}
		deliveries := st.take()
		s.Directory = directory{t: t, err: errors.New("ward is down")}
		if err := s.Deliver(ctx, string(deliveries[0].Payload)); err == nil {
			t.Error("delivered without asking ward")
		}
		s.Directory = directory{t: t, left: []string{"u"}}
		for _, m := range deliveries {
			if err := s.Deliver(ctx, string(m.Payload)); err != nil {
				t.Fatal(err)
			}
		}
		if got := states(t, s, ids[0]); !slices.Equal(got, []string{"inbox skipped not_allowed"}) {
			t.Errorf("deliveries: %v", got)
		}
		want(t, s, "u")
		want(t, s, "v", "Do X ")
	})
}

// The outbox keeps an error for a while after the delivery is deleted, so it
// is not given what a provider said, which the delivery has.
func TestErrorsOfProvidersStayWithTheDelivery(t *testing.T) {
	ctx := t.Context()
	s, st := setup(t)
	later := errors.New("later u@example.com")
	s.Senders = senders{later}
	n, _, err := s.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{UserID: "u"}, Template: "t", Channels: []notify.Channel{notify.Email}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Plan(ctx, string(st.take()[0].Payload)); err != nil {
		t.Fatal(err)
	}
	id := string(st.take()[0].Payload)
	err = s.Deliver(ctx, id)
	if !errors.Is(err, later) || strings.Contains(err.Error(), "u@example.com") {
		t.Fatalf("to the relay: %v", err)
	}
	if err := s.GiveUp(ctx, notifications.TopicDeliver, id, err.Error()); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, "a", n.ID)
	if err != nil || got.Deliveries[0].State != notify.Failed || got.Deliveries[0].Error != later.Error() {
		t.Errorf("given up: %+v %v", got.Deliveries, err)
	}
}

// What a source asks of the holders of a role waits for them without end, also
// after what else is that old was deleted, and until they lose the role.
func TestAsksOfReviewers(t *testing.T) {
	ctx, at := t.Context(), time.Now()
	s, st := setup(t)
	s.Reviewers = map[string][]string{"lark": {"reviewer"}}
	round := notify.Thread{Key: "lark:1", Time: time.Unix(0, 0)}
	send := func(user string, thread notify.Thread) {
		t.Helper()
		if _, _, err := s.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{UserID: user}, Template: "i", Data: map[string]string{"x": "X"}, Thread: thread}); err != nil {
			t.Fatal(err)
		}
	}
	for _, u := range []string{"u", "v", "w"} {
		send(u, round)
	}
	send("u", notify.Thread{})
	run(t, s, st)
	want := func(user string, items ...string) {
		t.Helper()
		if got := outcomes(t, s, user); !slices.Equal(got, items) {
			t.Errorf("inbox of %s: %q, want %q", user, got, items)
		}
	}
	for _, u := range []string{"u", "v", "w"} {
		if _, err := s.MarkAllRead(ctx, notifications.User{App: "a", ID: u}, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	s.Now = func() time.Time { return at.Add(1000 * time.Hour) }
	if n, err := s.Housekeep(ctx, notifications.Keep{Notifications: time.Hour, WardMail: time.Hour, ReadInbox: time.Hour}); err != nil || n != 2 {
		t.Errorf("deleted %d: %v", n, err)
	}
	want("u", "Do X ")

	// Ward does not answer, then says that v lost the role.
	s.Directory = directory{t: t, left: []string{"v"}, err: notifications.ErrUnanswered}
	if err := s.SweepThreads(ctx, sweeping); err == nil {
		t.Error("no error without ward")
	}
	want("v", "Do X ")
	s.Directory = directory{t: t, left: []string{"v"}}
	if err := s.SweepThreads(ctx, sweeping); err != nil {
		t.Fatal(err)
	}
	want("u", "Do X ")
	want("v", "Done X withdrawn")

	// It is settled, once for all, and what comes late is refused. Now it goes
	// like anything else.
	if err := s.CloseThread(ctx, notifications.CloseThread{App: "a", Thread: round, Outcome: notify.Dismissed, Words: words}); err != nil {
		t.Fatal(err)
	}
	want("u", "Done X dismissed")
	want("w", "Done X dismissed")
	if _, _, err := s.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{UserID: "x"}, Template: "i", Data: map[string]string{"x": "X"}, Thread: round}); !errors.Is(err, notify.ErrThreadClosed) {
		t.Errorf("late: %v", err)
	}
	if n, err := s.Housekeep(ctx, notifications.Keep{Notifications: time.Hour, WardMail: time.Hour, ReadInbox: time.Hour}); err != nil || n == 0 {
		t.Errorf("deleted %d: %v", n, err)
	}
	want("u")
}

// One who loses the role before a delivery gets nothing, and one that ward does
// not answer about waits.
func TestDeliverToReviewers(t *testing.T) {
	s, st := setup(t)
	s.Reviewers = map[string][]string{"lark": {"reviewer"}}
	n, _, err := s.Send(t.Context(), "a", notifications.Draft{Recipient: notify.Recipient{UserID: "u"}, Template: "i", Data: map[string]string{"x": "X"}, Thread: notify.Thread{Key: "lark:1", Time: time.Unix(0, 0)}})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range st.take() {
		if err := s.Plan(t.Context(), string(m.Payload)); err != nil {
			t.Fatal(err)
		}
	}
	state := func() string {
		t.Helper()
		got, err := s.Get(t.Context(), "a", n.ID)
		if err != nil || len(got.Deliveries) != 1 {
			t.Fatalf("%+v %v", got, err)
		}
		return string(got.Deliveries[0].State) + " " + got.Deliveries[0].Reason
	}
	jobs := st.take()
	s.Directory = directory{t: t, err: notifications.ErrUnanswered}
	for _, m := range jobs {
		if err := s.Deliver(t.Context(), string(m.Payload)); err != nil {
			t.Errorf("not put off: %v", err)
		}
	}
	if got := state(); !strings.HasPrefix(got, "pending") {
		t.Errorf("without ward: %s", got)
	}
	s.Directory = directory{t: t, left: []string{"u"}}
	for _, m := range st.take() {
		if err := s.Deliver(t.Context(), string(m.Payload)); err != nil {
			t.Fatal(err)
		}
	}
	if got := state(); got != "skipped not_allowed" {
		t.Errorf("without the role: %s", got)
	}
}

// What asks a reviewer for something waits for a key that ward takes for longer
// than anything else waits, and is delivered then.
func TestReviewersWaitForAKey(t *testing.T) {
	s, st := setup(t)
	now := time.Now().Truncate(time.Millisecond)
	s.Now = func() time.Time { return now }
	s.Reviewers = map[string][]string{"lark": {"reviewer"}}
	send := func(thread string) string {
		t.Helper()
		n, _, err := s.Send(t.Context(), "a", notifications.Draft{Recipient: notify.Recipient{UserID: "u"}, Template: "i", Data: map[string]string{"x": "X"}, Thread: notify.Thread{Key: thread, Time: time.Unix(0, 0)}})
		if err != nil {
			t.Fatal(err)
		}
		return n.ID
	}
	id := send("lark:1")
	refused := directory{t: t, err: fmt.Errorf("%w: revoked", notifications.ErrWardKey)}
	job := st.take()
	for _, run := range []func(context.Context, string) error{s.Plan, s.Deliver} {
		s.Directory = refused
		for range 5 {
			now = now.Add(10 * notifications.MaxWait)
			if err := run(t.Context(), string(job[0].Payload)); err != nil {
				t.Fatalf("counted as an attempt: %v", err)
			}
			if job = st.take(); len(job) != 1 {
				t.Fatalf("%d jobs", len(job))
			}
		}
		s.Directory = directory{t: t}
		if err := run(t.Context(), string(job[0].Payload)); err != nil {
			t.Fatal(err)
		}
		job = st.take()
	}
	if got := states(t, s, id); !slices.Equal(got, []string{"inbox delivered "}) {
		t.Errorf("states: %v", got)
	}
	// Anything else that does not expire fails as before.
	send("other")
	now = now.Add(time.Second)
	s.Directory = refused
	plan := st.take()
	now = now.Add(notifications.MaxWait + time.Second)
	if err := s.Plan(t.Context(), string(plan[len(plan)-1].Payload)); !errors.Is(err, notifications.ErrWardKey) {
		t.Errorf("another waits too: %v", err)
	}
}
