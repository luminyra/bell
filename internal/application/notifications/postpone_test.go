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
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/dove"
)

var errDown = fmt.Errorf("%w: connection refused", notifications.ErrUnanswered)

// devices are push services that need ward to find a user's devices.
type devices struct {
	senders
	asked *int
	err   *error
}

func (d devices) Push(context.Context, string, string, templates.Content, notify.Notification) error {
	*d.asked++
	return *d.err
}

// once lets each recipient pass a single time.
type once map[string]bool

func (o once) Allow(_ context.Context, app string, c notify.Channel, to string) bool {
	key := app + string(c) + to
	passed := o[key]
	o[key] = true
	return !passed
}

// While ward does not answer, the jobs of a notification that expires are
// staged anew and end without an error, which the relay would count.
func TestWardDoesNotAnswer(t *testing.T) {
	ctx, at := t.Context(), time.Now().Truncate(time.Millisecond)
	// again runs the only job, which must put itself off, and returns it anew.
	again := func(t *testing.T, s *notifications.Service, st *staged, m dove.Message) dove.Message {
		t.Helper()
		job := s.Plan
		if m.Topic == notifications.TopicDeliver {
			job = s.Deliver
		}
		if err := job(ctx, string(m.Payload)); err != nil {
			t.Fatalf("counted as an attempt: %v", err)
		}
		msgs := st.take()
		if len(msgs) != 1 || msgs[0].Topic != m.Topic || string(msgs[0].Payload) != string(m.Payload) || msgs[0].Key != m.Key {
			t.Fatalf("not staged anew: %+v", msgs)
		}
		if wait := msgs[0].DeliverAt.Sub(s.Now()); wait <= 0 || wait > time.Minute {
			t.Errorf("again after %v", wait)
		}
		return msgs[0]
	}
	t.Run("until it does", func(t *testing.T) {
		s, st := setup(t)
		now := at
		s.Now = func() time.Time { return now }
		id := asked(t, s, at, "u")[0]
		m := st.take()[0]
		s.Directory = directory{t: t, err: errDown}
		for range 20 { // more than delivery.max_attempts
			now = now.Add(time.Minute)
			m = again(t, s, st, m)
		}
		s.Directory = directory{t: t}
		if err := s.Plan(ctx, id); err != nil {
			t.Fatal(err)
		}
		m = st.take()[0]
		s.Directory = directory{t: t, err: errDown}
		for range 20 {
			now = now.Add(time.Minute)
			m = again(t, s, st, m)
		}
		if n, err := s.Get(ctx, "a", id); err != nil || n.Deliveries[0].State != notify.Pending || n.Deliveries[0].Attempts != 0 || n.Deliveries[0].Error == "" {
			t.Errorf("waiting: %+v %v", n.Deliveries, err)
		}
		s.Directory = directory{t: t}
		if err := s.Deliver(ctx, string(m.Payload)); err != nil {
			t.Fatal(err)
		}
		if got := outcomes(t, s, "u"); !slices.Equal(got, []string{"Do X "}) {
			t.Errorf("inbox: %q", got)
		}
	})
	t.Run("until it expires", func(t *testing.T) {
		s, st := setup(t)
		now := at
		s.Now = func() time.Time { return now }
		planned, waits := asked(t, s, at, "u")[0], asked(t, s, at, "v")[0]
		st.take()
		if err := s.Plan(ctx, planned); err != nil {
			t.Fatal(err)
		}
		m := st.take()[0]
		s.Directory = directory{t: t, err: errDown}
		now = at.Add(time.Hour - time.Second)
		m = again(t, s, st, m)
		if !m.DeliverAt.Equal(at.Add(time.Hour)) {
			t.Errorf("again at %v, expires %v", m.DeliverAt, at.Add(time.Hour))
		}
		now = m.DeliverAt
		if err := s.Deliver(ctx, string(m.Payload)); err != nil {
			t.Fatal(err)
		}
		if got := states(t, s, planned); !slices.Equal(got, []string{"inbox expired expired"}) {
			t.Errorf("deliveries: %v", got)
		}
		// Its plan counts from now on, and the relay gives it up.
		if err := s.Plan(ctx, waits); !errors.Is(err, notifications.ErrUnanswered) || len(st.take()) != 0 {
			t.Errorf("planning after it expired: %v", err)
		}
	})
	t.Run("nothing to wait for", func(t *testing.T) {
		s, st := setup(t)
		s.Now = func() time.Time { return at }
		if _, _, err := s.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{UserID: "u"}, Template: "i", Data: map[string]string{"x": "X"}}); err != nil {
			t.Fatal(err)
		}
		m := st.take()[0]
		s.Directory = directory{t: t, err: errDown}
		if err := s.Plan(ctx, string(m.Payload)); !errors.Is(err, notifications.ErrUnanswered) {
			t.Errorf("without an end: %v", err)
		}
		// An answer that is an error is one.
		id := asked(t, s, at, "u")[0]
		st.take()
		s.Directory = directory{t: t, err: errors.New("denied")}
		if err := s.Plan(ctx, id); err == nil || len(st.take()) != 0 {
			t.Errorf("an error of ward's: %v", err)
		}
	})
	t.Run("a push", func(t *testing.T) {
		s, st := setup(t)
		s.Now = func() time.Time { return at }
		s.Apps = notifications.AppMap{"a": {Push: true}}
		s.Limits = once{}
		var tries int
		err := errDown
		s.Senders = devices{asked: &tries, err: &err}
		n, _, sendErr := s.Send(ctx, "a", notifications.Draft{
			Recipient: notify.Recipient{UserID: "u"}, Template: "p", ExpireTime: at.Add(time.Hour),
		})
		if sendErr != nil {
			t.Fatal(sendErr)
		}
		st.take()
		if err := s.Plan(ctx, n.ID); err != nil {
			t.Fatal(err)
		}
		m := st.take()[0]
		for range 10 {
			m = again(t, s, st, m)
		}
		err = nil
		if err := s.Deliver(ctx, string(m.Payload)); err != nil {
			t.Fatal(err)
		}
		if got := states(t, s, n.ID); !slices.Equal(got, []string{"push sent "}) || tries != 11 {
			t.Errorf("after %d tries: %v", tries, got)
		}
	})
}

// unusable are senders whose channel's settings cannot be used.
type unusable struct{ senders }

func (unusable) Push(context.Context, string, string, templates.Content, notify.Notification) error {
	return notifications.ErrUnusable
}

// What cannot be sent, as the settings of its channel or app cannot be used,
// waits for a day without an attempt, and only then counts them.
func TestUnusableSettings(t *testing.T) {
	ctx, at := t.Context(), time.Now().Truncate(time.Millisecond)
	s, st := setup(t)
	now := at
	s.Now = func() time.Time { return now }
	good := notifications.AppMap{"a": {Push: true}}
	s.Apps = good
	n, _, err := s.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{UserID: "u"}, Template: "p"})
	if err != nil {
		t.Fatal(err)
	}
	st.take()
	next := func(job func(context.Context, string) error, id string) string {
		t.Helper()
		if err := job(ctx, id); err != nil {
			t.Fatalf("counted as an attempt: %v", err)
		}
		msgs := st.take()
		if len(msgs) != 1 {
			t.Fatalf("%d jobs", len(msgs))
		}
		return string(msgs[0].Payload)
	}
	s.Apps = notifications.AppMap{"a": {Push: true, Unusable: true}}
	if _, _, err := s.Send(ctx, "a", notifications.Draft{Recipient: notify.Recipient{UserID: "u"}, Template: "p"}); !errors.Is(err, notify.ErrAppUnusable) {
		t.Errorf("taken: %v", err)
	}
	for range 20 {
		next(s.Plan, n.ID)
	}
	s.Apps = good
	id := next(s.Plan, n.ID)
	s.Apps = notifications.AppMap{"a": {Push: true, Unusable: true}}
	next(s.Deliver, id)
	s.Apps, s.Senders = good, unusable{}
	for range 20 {
		now = now.Add(time.Hour)
		next(s.Deliver, id)
	}
	if got, err := s.Get(ctx, "a", n.ID); err != nil || got.Deliveries[0].State != notify.Pending || got.Deliveries[0].Attempts > 1 || !strings.Contains(got.Deliveries[0].Error, "settings") {
		t.Errorf("waiting: %+v %v", got.Deliveries, err)
	}
	now = at.Add(notifications.MaxWait + time.Second)
	if err := s.Deliver(ctx, id); !errors.Is(err, notifications.ErrUnusable) || len(st.take()) != 0 {
		t.Errorf("after a day: %v", err)
	}
	if got, err := s.Get(ctx, "a", n.ID); err != nil || got.Deliveries[0].Attempts != 2 {
		t.Errorf("after a day: %+v %v", got.Deliveries, err)
	}
	s.Senders = senders{}
}
