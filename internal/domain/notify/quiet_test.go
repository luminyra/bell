package notify_test

import (
	"testing"
	"time"

	"github.com/luminyra/bell/internal/domain/notify"
)

// quiet returns the preferences with quiet hours from start to end in zone.
func quiet(zone, start, end string) notify.Preferences {
	return notify.Preferences{TimeZone: zone, Quiet: notify.QuietHours{Start: start, End: end}}
}

// TestQuietUntilClockChange checks the nights on which the clocks change.
// Times are written with their offset, since a repeated one names two
// instants.
func TestQuietUntilClockChange(t *testing.T) {
	for _, c := range []struct {
		name             string
		zone, start, end string
		now              string
		want             string // empty is not quiet
	}{
		// New York skips 02:00 to 03:00 on March 8.
		{"end skipped, the evening before", "America/New_York", "22:00", "02:30", "2026-03-07T23:00:00-05:00", "2026-03-08T03:00:00-04:00"},
		{"end skipped, before the change", "America/New_York", "22:00", "02:30", "2026-03-08T01:45:00-05:00", "2026-03-08T03:00:00-04:00"},
		{"end skipped, after the change", "America/New_York", "22:00", "02:30", "2026-03-08T03:00:00-04:00", ""},
		{"night with the skipped hour", "America/New_York", "22:00", "07:00", "2026-03-07T23:00:00-05:00", "2026-03-08T07:00:00-04:00"},
		// New York repeats 01:00 to 02:00 on November 1.
		{"end after the repeated hour", "America/New_York", "22:00", "02:30", "2026-10-31T23:00:00-04:00", "2026-11-01T02:30:00-05:00"},
		{"end after the repeated hour, second pass", "America/New_York", "22:00", "02:30", "2026-11-01T01:15:00-05:00", "2026-11-01T02:30:00-05:00"},
		{"end repeated, first pass", "America/New_York", "22:00", "01:30", "2026-11-01T01:15:00-04:00", "2026-11-01T01:30:00-04:00"},
		{"end repeated, between the passes", "America/New_York", "22:00", "01:30", "2026-11-01T01:45:00-04:00", ""},
		{"end repeated, second pass", "America/New_York", "22:00", "01:30", "2026-11-01T01:15:00-05:00", "2026-11-01T01:30:00-05:00"},
		// Havana skips 00:00 to 01:00 on March 8, so that day has no midnight.
		{"no midnight, the evening before", "America/Havana", "22:00", "07:00", "2026-03-07T23:00:00-05:00", "2026-03-08T07:00:00-04:00"},
		{"no midnight, the morning", "America/Havana", "22:00", "07:00", "2026-03-08T03:00:00-04:00", "2026-03-08T07:00:00-04:00"},
		{"no midnight, the day", "America/Havana", "12:00", "14:00", "2026-03-08T12:30:00-04:00", "2026-03-08T14:00:00-04:00"},
		{"no midnight, the next night", "America/Havana", "22:00", "07:00", "2026-03-08T23:00:00-04:00", "2026-03-09T07:00:00-04:00"},
		// Havana repeated 00:00 to 01:00 on November 2, 2025.
		{"midnight twice, first pass", "America/Havana", "22:00", "00:30", "2025-11-02T00:15:00-04:00", "2025-11-02T00:30:00-04:00"},
		{"midnight twice, second pass", "America/Havana", "22:00", "00:30", "2025-11-02T00:15:00-05:00", "2025-11-02T00:30:00-05:00"},
	} {
		t.Run(c.name, func(t *testing.T) {
			now, err := time.Parse(time.RFC3339, c.now)
			if err != nil {
				t.Fatal(err)
			}
			var want time.Time
			if c.want != "" {
				if want, err = time.Parse(time.RFC3339, c.want); err != nil {
					t.Fatal(err)
				}
			}
			if got := quiet(c.zone, c.start, c.end).QuietUntil(now); !got.Equal(want) {
				t.Errorf("at %s quiet until %s, want %q", c.now, got.Format(time.RFC3339), c.want)
			}
		})
	}
}

// TestQuietUntilOrdinaryDays checks every day of a year on which the clocks
// do not change against the plain rule: quiet hours end when the wall clock
// next shows their end.
func TestQuietUntilOrdinaryDays(t *testing.T) {
	zones := []string{"", "Asia/Shanghai", "Asia/Kolkata", "Asia/Kathmandu", "Europe/London", "America/New_York", "America/Havana", "Australia/Lord_Howe", "Pacific/Apia", "Pacific/Kiritimati"}
	spans := []struct{ start, end int }{{22 * 60, 7 * 60}, {22 * 60, 2*60 + 30}, {22 * 60, 90}, {12 * 60, 14 * 60}, {0, 6 * 60}, {22 * 60, 0}, {0, 23*60 + 59}, {60, 59}}
	clock := func(m int) string { return time.Unix(int64(m)*60, 0).UTC().Format("15:04") }
	for _, zone := range zones {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		checked := 0
		for _, s := range spans {
			p := quiet(zone, clock(s.start), clock(s.end))
			for day := range 365 {
				for _, m := range []int{s.start - 1, s.start, s.end - 1, s.end, 3 * 60, 13 * 60} {
					now := time.Date(2026, 1, 1+day, 0, m, 17, 0, loc)
					if from, to := now.ZoneBounds(); !from.IsZero() && now.Sub(from) < 24*time.Hour || !to.IsZero() && to.Sub(now) < 24*time.Hour {
						continue
					}
					checked++
					minute, length := now.Hour()*60+now.Minute(), (s.end-s.start+24*60)%(24*60)
					var want time.Time
					if since := (minute - s.start + 24*60) % (24 * 60); since < length {
						want = now.Truncate(time.Minute).Add(time.Duration(length-since) * time.Minute)
					}
					if got := p.QuietUntil(now); !got.Equal(want) {
						t.Fatalf("%s %s-%s at %s: quiet until %s, want %s", zone, p.Quiet.Start, p.Quiet.End, now, got, want)
					}
				}
			}
		}
		// At most two changes a year, each with a day on either side.
		if least := len(spans) * 6 * (365 - 6); checked < least {
			t.Errorf("%s: checked %d instants, want at least %d", zone, checked, least)
		}
	}
}

// TestQuietClocks checks which times are accepted, so that preferences saved
// before stay valid and keep their hours.
func TestQuietClocks(t *testing.T) {
	now := time.Date(2026, 12, 15, 0, 30, 0, 0, time.UTC)
	for end, want := range map[string]time.Time{
		"07:30": time.Date(2026, 12, 15, 7, 30, 0, 0, time.UTC),
		"+7:30": time.Date(2026, 12, 15, 7, 30, 0, 0, time.UTC),
		"23:59": time.Date(2026, 12, 15, 23, 59, 0, 0, time.UTC),
		"24:00": {},
		"7:30":  {},
		"07:60": {},
	} {
		p := quiet("", "00:00", end)
		if err := p.Validate(); (err == nil) == want.IsZero() {
			t.Errorf("%s: %v", end, err)
		}
		if got := p.QuietUntil(now); !got.Equal(want) {
			t.Errorf("%s: quiet until %v, want %v", end, got, want)
		}
	}
}
