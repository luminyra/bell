package notifications

import (
	"context"
	"errors"
	"time"

	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/writ"
)

// waitsForWard says why a delivery that was put off still waits.
const waitsForWard = "ward did not answer; bell asks again until the notification expires"

// Postpone puts off a job of the relay that ward gave no answer for: the
// planning of Notification, or with Delivery the making of that one. It
// stages the job anew for later, so that the relay does not count this one as
// an attempt that failed. A delivery that changed since it was loaded is a
// writ.ErrConflict.
type Postpone struct {
	Notification notify.Notification
	Delivery     *notify.Delivery
}

// Validate checks that the notification expires: else its job would be put
// off for good.
func (c Postpone) Validate() error {
	if c.Notification.ID == "" || c.Notification.ExpireTime.IsZero() {
		return notify.Invalid("notification", "Name a notification that expires.")
	}
	return nil
}

type postpone struct{ s *Service }

func (h postpone) Handle(ctx context.Context, c Postpone) (struct{}, error) {
	now := h.s.now()
	job := &Postponed{Name: EventPostponed, Aggregate: c.Notification.ID, At: now, Topic: TopicPlan}
	since := c.Notification.CreateTime
	if d := c.Delivery; d != nil {
		job.Aggregate, job.Topic = d.ID(), TopicDeliver
		if since = d.CreateTime; d.DeliverTime.After(since) {
			since = d.DeliverTime
		}
		d.Retry(waitsForWard, now)
		if err := h.s.Store.SaveDelivery(ctx, d); err != nil {
			return struct{}{}, err
		}
	}
	// Half as long again as it has waited, within bounds, and not beyond the
	// time when it ends as expired.
	wait := min(max(now.Sub(since)/2, 2*time.Second), time.Minute)
	if job.Until = now.Add(wait); job.Until.After(c.Notification.ExpireTime) {
		job.Until = c.Notification.ExpireTime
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

// putOff postpones the job of n that ended with err when only ward's answer
// is missing and n expires later, and returns err otherwise.
func (s *Service) putOff(ctx context.Context, n notify.Notification, d *notify.Delivery, err error) error {
	if !errors.Is(err, ErrUnanswered) || n.ExpireTime.IsZero() || n.Expired(s.now()) || ctx.Err() != nil {
		return err
	}
	_, err = s.useCases().postpone.Handle(ctx, Postpone{Notification: n, Delivery: d})
	return err
}
