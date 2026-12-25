package console

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/operators"
	"github.com/luminyra/bell/internal/application/settings"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/conf/stored"
	"github.com/luminyra/errs"
	"github.com/luminyra/wake"
)

// GetOverview counts the deliveries of the last Hours, 24 when that is 0, of
// App unless it is empty.
type GetOverview struct {
	App   string
	Hours int
}

// Validate checks how far it goes back.
func (q GetOverview) Validate() error {
	if q.Hours < 0 || q.Hours > MaxHours {
		return notify.Invalid("hours", "An overview covers from 1 to 720 hours.")
	}
	return nil
}

func (s *Service) overview(ctx context.Context, q GetOverview) (Overview, error) {
	if q.App != "" {
		if err := s.serves(ctx, q.App); err != nil {
			return Overview{}, err
		}
	}
	if q.Hours == 0 {
		q.Hours = 24
	}
	out := Overview{Since: s.now().Add(-time.Duration(q.Hours) * time.Hour)}
	var err error
	if out.Channels, err = s.Store.Stats(ctx, q.App, out.Since); err != nil {
		return Overview{}, err
	}
	if out.Failures, err = s.Store.Failures(ctx, q.App, out.Since, failures); err != nil {
		return Overview{}, err
	}
	out.Accepted, out.Unplanned, err = s.Store.Unplanned(ctx, q.App, out.Since)
	return out, err
}

// Overview counts the deliveries of the last hours, of app unless it is
// empty.
func (s *Service) Overview(ctx context.Context, app string, hours int) (Overview, error) {
	return s.useCases().overview.Handle(ctx, GetOverview{App: app, Hours: hours})
}

// ListChannels reads the channels of App.
type ListChannels struct{ App string }

func (s *Service) channels(ctx context.Context, q ListChannels) ([]ChannelStatus, error) {
	app, err := s.Settings.App(ctx, q.App)
	if err != nil {
		return nil, err
	}
	if app.Problem != nil && s.Live != nil {
		now, _ := s.Live.InUse(app.ID)
		app.Limits = now.Limits
	}
	configured, err := s.Settings.Channels(ctx, app.ID)
	if err != nil {
		return nil, err
	}
	stats, err := s.Store.Stats(ctx, app.ID, s.now().Add(-Recent))
	if err != nil {
		return nil, err
	}
	out := make([]ChannelStatus, 0, len(notify.Channels))
	for _, c := range notify.Channels {
		// The app of the operators has no others to set up. One that the
		// database has all the same is shown, to be deleted.
		barred := app.ID == s.Settings.ConsoleApp && !operators.Uses(c)
		if barred && !slices.ContainsFunc(configured, func(have settings.Configured) bool { return have.Channel.Channel == c }) {
			continue
		}
		x := ChannelStatus{Channel: c, Stats: stats[c]}
		for _, l := range app.Limits {
			if l.Channel == c {
				x.Limits = append(x.Limits, l)
			}
		}
		for _, have := range configured {
			if have.Channel.Channel != c {
				continue
			}
			x.Setup, x.Version, x.UpdateTime = Disabled, have.Live, have.UpdateTime
			if have.Enabled {
				x.Setup = On
			}
			x.Summary = s.Settings.Providers.Describe(have.Version)
			var problem error
			if x.InUse, problem = s.Problem(have); problem != nil {
				x.Problem = Problem(problem)
			}
			if barred {
				x.Problem = "Operators sign in to this app, so bell does not use this channel. Delete it."
			}
		}
		out = append(out, x)
	}
	return out, nil
}

// Problem says why the live version of a channel is not in use, or could not
// be, and which one is in its place, 0 for none.
func (s *Service) Problem(c settings.Configured) (inUse int, err error) {
	if s.Live != nil {
		inUse, err = s.Live.Problem(c.App, c.Channel.Channel)
	}
	if err == nil {
		err = c.Version.Problem // which this replica is about to find.
	}
	return inUse, err
}

// Problem returns what an operator is told of why settings cannot be used.
func Problem(err error) string {
	if errors.Is(err, stored.ErrSealed) {
		return "The stored secrets cannot be opened. Either the keys of [secrets] in bell's configuration lack the one that sealed them, or somebody changed the settings beside them in the database. Enter the secrets again."
	}
	if errors.Is(err, settings.ErrUnreadable) {
		return "The stored settings cannot be read. Somebody may have changed them in the database, or a later version of bell. The log says more. Save them anew."
	}
	if public, ok := errs.Public.Outer(err); ok {
		return public
	}
	return err.Error()
}

// Channels lists every channel of app, with how it did lately.
func (s *Service) Channels(ctx context.Context, app string) ([]ChannelStatus, error) {
	return s.useCases().channels.Handle(ctx, ListChannels{App: app})
}

// Validate checks the size of the page and the lengths of the filters.
func (q Search) Validate() error {
	switch {
	case q.Limit < 0 || q.Limit > MaxPageSize:
		return notify.Invalid("page_size", "The page size must be from 0 to 100.")
	case len(q.Recipient) > 320:
		return notify.Invalid("recipient", "The recipient is too long.")
	case !q.Since.IsZero() && !q.Until.IsZero() && !q.Since.Before(q.Until):
		return notify.Invalid("until", "The end must be after the start.")
	}
	return nil
}

func (s *Service) search(ctx context.Context, q Search) (Page, error) {
	if q.App != "" {
		if err := s.serves(ctx, q.App); err != nil {
			return Page{}, err
		}
	}
	size := q.Limit
	if size == 0 {
		size = DefaultPageSize
	}
	q.Limit = size + 1
	list, err := s.Store.Search(ctx, q)
	if err != nil || len(list) <= size {
		return Page{Notifications: list}, err
	}
	last := list[size-1]
	return Page{Notifications: list[:size], Next: notifications.Cursor{Time: last.CreateTime, ID: last.ID}}, nil
}

// Search lists notifications, the newest first.
func (s *Service) Search(ctx context.Context, q Search) (Page, error) {
	return s.useCases().search.Handle(ctx, q)
}

// AuditEvents lists who changed what, the newest first.
func (s *Service) AuditEvents(ctx context.Context, q wake.Query) (wake.Page, error) {
	return s.useCases().events.Handle(ctx, q)
}
