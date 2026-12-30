package bell

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/luminyra/bell/internal/adapter/live"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/domain/notify"
	cofferport "github.com/luminyra/bell/internal/port/coffer"
	"github.com/luminyra/bell/internal/port/reports"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/oteltick"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/resil"
	"github.com/luminyra/tick"
	"github.com/luminyra/wake"
)

// jobs are what bell does every so often, on each replica.
type jobs struct{ *tick.Scheduler }

// todo names the template that words an inbox item of t once it is settled.
func todo(t notify.Thread, o notify.Outcome) string {
	switch source := t.Source(); source {
	case reports.Lark, reports.Murmur:
		return reports.Todo(source, o)
	}
	return cofferport.Todo(o)
}

func newJobs(c *ioc.Container) jobs {
	cfg, service, ins := c.Need[Config](), c.Need[*notifications.Service](), c.Need[*telemetry.Instruments]()
	audit, counters := c.Need[*wake.Recorder](), c.Need[*resil.SQLCounterStore]()
	s := &tick.Scheduler{Observe: oteltick.Observe(ins, nil), Logger: c.Need[*slog.Logger]()}
	s.Add(oteltick.Job(ins, tick.Job{
		Name: "bell.housekeeping", Schedule: interval(cfg.Retention.Every),
		Run: func(ctx context.Context) error {
			if _, err := service.Housekeep(ctx, notifications.Keep{Notifications: cfg.Retention.Notifications, WardMail: cfg.Retention.WardMail, ReadInbox: cfg.Retention.ReadInbox}); err != nil {
				return err
			}
			if _, err := audit.Retain(ctx, func(string) time.Duration { return cfg.Retention.Audit }); err != nil {
				return err
			}
			_, err := counters.DeleteExpired(ctx)
			return err
		},
	}))
	// Also when coffer, lark or murmur is no longer read: what was asked stays in
	// inboxes.
	s.Add(oteltick.Job(ins, tick.Job{
		Name: "bell.approvals", Schedule: interval(cfg.Coffer.CheckEvery),
		Run: func(ctx context.Context) error { return service.SweepThreads(ctx, todo) },
	}))
	use := c.Need[*live.Settings]()
	s.Add(oteltick.Job(ins, tick.Job{
		Name: "bell.sms-reports", Schedule: interval(cfg.Reports.Every),
		Run: func(ctx context.Context) error {
			var errs []error
			for app, p := range use.Pollers() {
				if _, err := service.PollSMS(ctx, app, p, cfg.Reports.Window, cfg.Reports.Batch); err != nil {
					errs = append(errs, fmt.Errorf("app %s: %w", app, err))
				}
			}
			return errors.Join(errs...)
		},
	}))
	s.Add(oteltick.Job(ins, tick.Job{
		Name: "bell.deleted-apps", Schedule: interval(cmp.Or(c.Need[Options]().AppSweep, time.Hour)), Run: newSweep(c).Run,
	}))
	return jobs{s}
}

// run runs the jobs until ctx ends, which cancels those at work: they go on
// at the next start, and the relay needs the rest of the shutdown's time.
func (j jobs) run(ctx context.Context) error {
	if err := j.Start(ctx); err != nil {
		return err
	}
	<-ctx.Done()
	return j.Close()
}

// interval runs a job every so often from the start on. Unlike tick.Every, it
// does not run at the same instant on every replica, where they would all ask
// an SMS provider about the same texts.
type interval time.Duration

// Next implements tick.Schedule.
func (d interval) Next(after time.Time) time.Time { return after.Add(time.Duration(d)) }
