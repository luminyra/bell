package notifications

import (
	"context"
	"slices"

	"github.com/luminyra/bell/internal/application/audit"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/errs"
)

// ResendDelivery sends the failed or throttled delivery ID again: it plans
// a new one on the same channel, as the recipient's address and preferences
// are now. One that cannot be sent again, or whose recipient cannot be
// reached on the channel any more, is notify.ErrNotResendable. A delivery
// is sent again once; repeating returns the notification as it is.
type ResendDelivery struct {
	ID string

	// who is the recipient, looked up before the transaction.
	who recipient
}

// Resent is a notification with the delivery NewID, which sends another
// again.
type Resent struct {
	Notification notify.Notification
	NewID        string
	// Duplicate says that it had been sent again before.
	Duplicate bool
}

// Validate checks that there is a delivery.
func (c ResendDelivery) Validate() error {
	if c.ID == "" {
		return notify.Invalid("id", "Name a delivery.")
	}
	return nil
}

type resendDelivery struct{ s *Service }

func (h resendDelivery) Handle(ctx context.Context, c ResendDelivery) (Resent, error) {
	s := h.s
	n, old, err := s.withDelivery(ctx, c.ID)
	if err != nil {
		return Resent{}, err
	}
	if again, ok := resentAs(n, old); ok {
		return again, nil
	}
	if n.Confidential() {
		return Resent{}, unresendable("bell deletes a sign-in link or code once its mail ends; have ward send a new one")
	}
	if !old.Resendable(n, s.now()) {
		return Resent{}, notify.ErrNotResendable
	}
	t, ok, err := s.template(ctx, n)
	if err != nil {
		return Resent{}, err
	}
	if !ok {
		return Resent{}, unresendable("its template is no longer configured")
	}
	d := s.plan(n, t, c.who, old.Channel, s.now())
	if d.State != notify.Pending {
		return Resent{}, unresendable("its recipient cannot be reached on this channel now: " + d.Reason)
	}
	d.ResendOf, d.FallbackOf = old.ID(), old.FallbackOf
	d.Plan()
	added, err := s.Store.AddResend(ctx, d)
	if err != nil {
		return Resent{}, err
	}
	if n, err = s.Store.Notification(ctx, n.ID); err != nil {
		return Resent{}, err
	}
	if !added {
		again, _ := resentAs(n, old)
		return again, nil
	}
	return Resent{Notification: n, NewID: d.ID()}, audit.Record(ctx, s.Audit, n.App, audit.ResendDelivery, audit.Notification, n.ID,
		map[string]any{"channel": string(d.Channel), "delivery": old.ID(), "new_delivery": d.ID()})
}

// withDelivery returns the notification of a delivery with that delivery.
func (s *Service) withDelivery(ctx context.Context, id string) (notify.Notification, notify.Delivery, error) {
	d, err := s.Store.Delivery(ctx, id)
	if err != nil {
		return notify.Notification{}, d, err
	}
	n, err := s.Store.Notification(ctx, d.NotificationID)
	return n, d, err
}

// resentAs returns the outcome of sending old, a delivery of n, again when
// that was done before.
func resentAs(n notify.Notification, old notify.Delivery) (Resent, bool) {
	i := slices.IndexFunc(n.Deliveries, func(d notify.Delivery) bool { return d.ResendOf == old.ID() })
	if i < 0 {
		return Resent{}, false
	}
	return Resent{Notification: n, NewID: n.Deliveries[i].ID(), Duplicate: true}, true
}

func unresendable(why string) error {
	return errs.Wrap(notify.ErrNotResendable, why, errs.Public.Attr("The delivery cannot be sent again: "+why+"."))
}

// Resend sends the failed delivery id again.
func (s *Service) Resend(ctx context.Context, id string) (Resent, error) {
	c := ResendDelivery{ID: id}
	if err := c.Validate(); err != nil {
		return Resent{}, err
	}
	n, old, err := s.withDelivery(ctx, id)
	if err != nil {
		return Resent{}, err
	}
	// No call to ward for what the command will refuse or has done.
	if old.Resendable(n, s.now()) {
		t, ok, err := s.template(ctx, n)
		if err != nil {
			return Resent{}, err
		}
		if ok {
			if c.who, err = s.lookUp(ctx, n, t); err != nil {
				return Resent{}, err
			}
		}
	}
	return s.useCases().resend.Handle(ctx, c)
}
