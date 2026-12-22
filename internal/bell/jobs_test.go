package bell

import (
	"context"
	"log/slog"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/luminyra/tick"
)

// Jobs run at intervals from the start of the replica, whatever the clock
// says, and the end of the service cancels the one at work.
func TestJobs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(17 * time.Second)
		start := time.Now()
		var ran []time.Duration
		j := jobs{&tick.Scheduler{Logger: slog.New(slog.DiscardHandler)}}
		j.Add(tick.Job{Name: "poll", Schedule: interval(time.Minute), Run: func(ctx context.Context) error {
			ran = append(ran, time.Since(start))
			if len(ran) < 3 {
				return nil
			}
			<-ctx.Done()
			return ctx.Err()
		}})
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- j.run(ctx) }()
		time.Sleep(3*time.Minute + time.Second)
		stopped := time.Now()
		cancel()
		if err := <-done; err != nil || time.Since(stopped) != 0 {
			t.Errorf("stopped in %v: %v", time.Since(stopped), err)
		}
		if !slices.Equal(ran, []time.Duration{time.Minute, 2 * time.Minute, 3 * time.Minute}) {
			t.Errorf("ran at %v", ran)
		}
	})
}
