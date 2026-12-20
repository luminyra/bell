package till

import (
	"testing"
	"time"
)

// A notice that bell cannot accept, as while its database is down, is
// tried again for hours before the event is dropped.
func TestConsumerRetriesForHours(t *testing.T) {
	cfg := consumerConfig(Config{}, nil)
	var total time.Duration
	for attempt := 1; attempt < cfg.MaxAttempts; attempt++ {
		total += cfg.Backoff.Backoff(attempt)
	}
	if cfg.Concurrency != 4 || total < 4*time.Hour {
		t.Errorf("concurrency %d, retries for %v", cfg.Concurrency, total)
	}
}
