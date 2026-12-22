//go:build integration

package catalog_test

import (
	"context"
	"errors"
	"testing"

	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/wake"
)

type brokenLog struct{ err error }

func (l brokenLog) Record(_ context.Context, e wake.Event) (wake.Event, error) { return e, l.err }

// TestAuditAtomic checks that a change that cannot be recorded does not
// happen.
func TestAuditAtomic(t *testing.T) {
	s := replicas(t, 1)[0]
	ctx := t.Context()
	full := errors.New("the log is full")
	broken := func(name string, change func() error) {
		t.Helper()
		s.Audit = brokenLog{full}
		if err := change(); !errors.Is(err, full) {
			t.Errorf("%s: %v", name, err)
		}
		s.Audit = brokenLog{}
	}
	broken("create", func() error { _, err := s.Create(ctx, "a", "t", titled("one")); return err })
	if _, err := s.Get(ctx, "a", "t"); !errors.Is(err, notify.ErrUnknownTemplate) {
		t.Errorf("created: %v", err)
	}
	if _, err := s.Create(ctx, "a", "t", titled("one")); err != nil {
		t.Fatal(err)
	}
	broken("update", func() error { _, err := s.Update(ctx, "a", "t", 1, titled("two")); return err })
	broken("publish", func() error { _, err := s.Publish(ctx, "a", "t", 1); return err })
	if x, err := s.Get(ctx, "a", "t"); err != nil || x.Revision != 1 || x.Live != 0 || x.Latest != 0 {
		t.Errorf("changed: %+v %v", x, err)
	}
	if _, err := s.Publish(ctx, "a", "t", 1); err != nil {
		t.Fatal(err)
	}
	broken("roll back", func() error { _, err := s.Rollback(ctx, "a", "t", 0); return err })
	if x, err := s.Get(ctx, "a", "t"); err != nil || x.Live != 1 {
		t.Errorf("rolled back: %+v %v", x, err)
	}
}
