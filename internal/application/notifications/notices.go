package notifications

import (
	"cmp"
	"context"
	"slices"

	"github.com/luminyra/bell/internal/application/operators"
	"github.com/luminyra/bell/internal/domain/notify"
)

// Notices are the ways besides the inbox by which an operator is told of what
// waits for them. The inbox is not among them: what waits can be left unsaid
// elsewhere, but not be hidden.
type Notices struct{ Email, Push bool }

// noticesOf reads p, in which nothing is turned off at first.
func noticesOf(p notify.Preferences) Notices {
	return Notices{Email: !p.OptedOut(operators.Category, notify.Email), Push: !p.OptedOut(operators.Category, notify.Push)}
}

// SetNotices changes the notices of an operator, and leaves the rest of their
// preferences. One that ward deleted is notify.ErrUserDeleted.
type SetNotices struct {
	User
	Notices Notices
}

type setNotices struct{ s *Service }

func (h setNotices) Handle(ctx context.Context, c SetNotices) (Notices, error) {
	if deleted, err := h.s.Store.UserDeleted(ctx, c.App, c.ID); err != nil || deleted {
		return Notices{}, cmp.Or(err, notify.ErrUserDeleted)
	}
	p, err := h.s.Store.Preferences(ctx, c.App, c.ID)
	if err != nil {
		return Notices{}, err
	}
	p.OptOuts = slices.DeleteFunc(slices.Clone(p.OptOuts), func(o notify.OptOut) bool { return o.Category == operators.Category })
	for channel, on := range map[notify.Channel]bool{notify.Email: c.Notices.Email, notify.Push: c.Notices.Push} {
		if !on {
			p.OptOuts = append(p.OptOuts, notify.OptOut{Category: operators.Category, Channel: channel})
		}
	}
	p = p.Normalize()
	if err := p.Validate(); err != nil {
		return Notices{}, err
	}
	return noticesOf(p), h.s.Store.SavePreferences(ctx, c.App, c.ID, p)
}

// Notices returns by which ways an operator is told.
func (s *Service) Notices(ctx context.Context, u User) (Notices, error) {
	p, err := s.Preferences(ctx, u)
	return noticesOf(p), err
}

// SetNotices changes them.
func (s *Service) SetNotices(ctx context.Context, u User, n Notices) (Notices, error) {
	return s.useCases().setNotices.Handle(ctx, SetNotices{User: u, Notices: n})
}
