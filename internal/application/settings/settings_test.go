package settings

import (
	"testing"
	"time"
)

// What a change answers with is what PostgreSQL then keeps, which has microseconds.
func TestNow(t *testing.T) {
	s := &Service{Now: func() time.Time { return time.Date(2026, 1, 2, 11, 4, 5, 123_456_789, time.FixedZone("", 8*3600)) }}
	if got, want := s.now(), time.Date(2026, 1, 2, 3, 4, 5, 123_456_000, time.UTC); got != want {
		t.Errorf("%v, want %v", got, want)
	}
}
