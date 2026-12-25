package notifications

import (
	"context"
	"errors"
	"time"

	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/writ"
)

// Why a delivery that was put off still waits.
const (
	waitsForWard     = "ward did not answer; bell asks again until the notification expires"
	waitsForKey      = "ward refuses the app's key, or it cannot be used; bell tries again once the console has another"
	waitsForSettings = "the settings of the app or the channel cannot be used; bell tries again once they are repaired"
)

// MaxWait is how long the job of a notification that does not expire waits for
// settings that can be used, or, if it asks for something, for ward, before its
// attempts count. What asks one of the Reviewers for something waits on: nobody
// else will tell them.
const MaxWait = 24 * time.Hour

// withoutEnd is longer than anything waits.
const withoutEnd = 100 * 365 * 24 * time.Hour

// Postpone puts off a job of the relay that ward gave no answer for, or whose
// settings cannot be used: the
// planning of Notification, or with Delivery the making of that one. It
// stages the job anew for later, so that the relay does not count this one as
// an attempt that failed. A delivery that changed since it was loaded is a
// writ.ErrConflict.
type Postpone struct {
	Notification notify.Notification
	Delivery     *notify.Delivery
	// Until is when it has waited long enough: when the notification expires,
	// or MaxWait has passed.
	Until time.Time
	// Reason is kept with the delivery.
	Reason string
}

// Validate checks that the wait ends.
func (c Postpone) Validate() error {
	if c.Notification.ID == "" || c.Until.IsZero() {
		return notify.Invalid("notification", "Name a notification, and until when its job may wait.")
	}
	return nil
}

type postpone struct{ s *Service }

func (h postpone) Handle(ctx context.Context, c Postpone) (struct{}, error) {
	now := h.s.now()
	job := &Postponed{Name: EventPostponed, Aggregate: c.Notification.ID, At: now, Topic: TopicPlan}
	since := due(c.Notification, c.Delivery)
	if d := c.Delivery; d != nil {
		job.Aggregate, job.Topic = d.ID(), TopicDeliver
		d.Retry(c.Reason, now)
		if err := h.s.Store.SaveDelivery(ctx, d); err != nil {
			return struct{}{}, err
		}
	}
	// Half as long again as it has waited, within bounds, and not beyond the
	// end of its wait.
	wait := min(max(now.Sub(since)/2, 2*time.Second), time.Minute)
	if job.Until = now.Add(wait); job.Until.After(c.Until) {
		job.Until = c.Until
	}
	writ.Raise(ctx, job)
	return struct{}{}, nil
}

// EventPostponed is the name of [Postponed].
const EventPostponed = "job.postponed"

// Postponed tells that the job of Topic, a notification to plan or a delivery
// to make, waits until Until.
type Postponed struct {
	writ.EventMeta
	Topic string
	Until time.Time
}

// due returns when the job of n, or of its delivery d, was first to be done.
func due(n notify.Notification, d *notify.Delivery) time.Time {
	switch {
	case d == nil:
		return n.CreateTime
	case d.DeliverTime.After(d.CreateTime):
		return d.DeliverTime
	}
	return d.CreateTime
}

// waitEnd returns until when the job of n, or of its delivery d, that ended
// with err may wait: for ward's answer until n expires, and for settings that
// can be used up to MaxWait, too, as for one that asks for something. One that
// asks the Reviewers waits for either without end. It is zero for any other
// error.
func (s *Service) waitEnd(n notify.Notification, d *notify.Delivery, err error) time.Time {
	ward, settings := errors.Is(err, ErrUnanswered) || errors.Is(err, ErrWardKey), errors.Is(err, ErrUnusable)
	switch {
	case !ward && !settings:
		return time.Time{}
	case !n.ExpireTime.IsZero():
		return n.ExpireTime
	case len(s.Reviewers[n.Thread.Source()]) > 0:
		return due(n, d).Add(withoutEnd)
	case !settings && n.Thread.Key == "":
		return time.Time{}
	}
	return due(n, d).Add(MaxWait)
}

// waits reports whether the job that ended with err is one to put off.
func (s *Service) waits(n notify.Notification, d *notify.Delivery, err error) bool {
	return s.waitEnd(n, d, err).After(s.now())
}

// putOff postpones the job of n that ended with err when only ward's answer
// is missing, or settings that can be used, and returns err otherwise.
func (s *Service) putOff(ctx context.Context, n notify.Notification, d *notify.Delivery, err error) error {
	if !s.waits(n, d, err) || ctx.Err() != nil {
		return err
	}
	reason := waitsForWard
	switch {
	case errors.Is(err, ErrUnusable):
		reason = waitsForSettings
	case errors.Is(err, ErrWardKey):
		reason = waitsForKey
	}
	_, err = s.useCases().postpone.Handle(ctx, Postpone{Notification: n, Delivery: d, Until: s.waitEnd(n, d, err), Reason: reason})
	return err
}
