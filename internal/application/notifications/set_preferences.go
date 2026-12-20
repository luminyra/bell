package notifications

import (
	"context"

	"github.com/luminyra/bell/internal/domain/notify"
)

// SetPreferences replaces the user's preferences with Preferences,
// normalized, and returns them.
type SetPreferences struct {
	User
	Preferences notify.Preferences
}

// Validate checks the preferences.
func (c SetPreferences) Validate() error { return c.Preferences.Validate() }

type setPreferences struct{ s *Service }

func (h setPreferences) Handle(ctx context.Context, c SetPreferences) (notify.Preferences, error) {
	p := c.Preferences.Normalize()
	return p, h.s.Store.SavePreferences(ctx, c.App, c.ID, p)
}

// SetPreferences replaces the user's preferences.
func (s *Service) SetPreferences(ctx context.Context, u User, p notify.Preferences) (notify.Preferences, error) {
	return s.useCases().setPreferences.Handle(ctx, SetPreferences{User: u, Preferences: p})
}
