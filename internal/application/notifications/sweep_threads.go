package notifications

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/luminyra/bell/internal/domain/notify"
)

// Ask is a round of asking for something, of one user when User is set.
type Ask struct {
	App          string
	Thread       notify.Thread
	Organization string
	User         string
}

// sweepBatch bounds the rounds that are looked up at once.
const sweepBatch = 100

// SweepThreads closes what no event closes: the rounds whose time is over,
// as Lapsed, and, for those who no longer manage the credentials of the
// organization that a round is about, their part of it, as Withdrawn. words
// names the templates of the outcomes, as CloseThread.Words does. What fails
// does not keep it from the rest, and is tried again the next time.
func (s *Service) SweepThreads(ctx context.Context, words func(notify.Outcome) string) error {
	return errors.Join(s.closeOverdue(ctx, words), s.closeWithdrawn(ctx, words))
}

func (s *Service) closeOverdue(ctx context.Context, words func(notify.Outcome) string) error {
	var after Ask
	var errs []error
	for {
		overdue, err := s.Store.OverdueThreads(ctx, s.now(), after, sweepBatch)
		if err != nil {
			return errors.Join(append(errs, err)...)
		}
		for _, a := range overdue {
			if err := s.CloseThread(ctx, CloseThread{App: a.App, Thread: a.Thread, Outcome: notify.Lapsed, Words: words}); err != nil {
				errs = append(errs, fmt.Errorf("close an expired thread: %w", err))
			}
		}
		if len(overdue) < sweepBatch {
			return errors.Join(errs...)
		}
		after = overdue[len(overdue)-1]
	}
}

func (s *Service) closeWithdrawn(ctx context.Context, words func(notify.Outcome) string) error {
	asks, err := s.Store.RestrictedAsks(ctx, s.now())
	if err != nil {
		return err
	}
	type person struct{ app, organization, user string }
	var errs []error
	manages := map[person]bool{}
	for _, a := range asks {
		p := person{a.App, a.Organization, a.User}
		may, known := manages[p]
		if !known {
			if may, err = s.Directory.ManagesCredentials(ctx, a.App, a.Organization, a.User); err != nil {
				errs = append(errs, fmt.Errorf("who may still decide: %w", err))
				may = true // until ward says otherwise; each delivery asks again.
			}
			manages[p] = may
		}
		if may {
			continue
		}
		if err := s.CloseThread(ctx, CloseThread{App: a.App, Thread: a.Thread, User: a.User, Outcome: notify.Withdrawn, Words: words}); err != nil {
			errs = append(errs, fmt.Errorf("close a thread for one user: %w", err))
			continue
		}
		s.logger().InfoContext(ctx, "closed what a user may no longer decide", slog.String("app", a.App), slog.String("organization", a.Organization))
	}
	return errors.Join(errs...)
}
