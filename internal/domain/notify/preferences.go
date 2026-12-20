package notify

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// locations caches the zones that location loaded, by name.
var locations sync.Map

// location returns the IANA zone name, UTC for an empty or unknown one. It
// reads the zone database once per zone.
func location(name string) *time.Location {
	if name == "" {
		return time.UTC
	}
	if l, ok := locations.Load(name); ok {
		return l.(*time.Location)
	}
	l, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	locations.Store(name, l)
	return l
}

// Preferences are what a user chose about their notifications.
type Preferences struct {
	// Locale is the BCP 47 tag of their language; empty takes the app's.
	Locale string
	// TimeZone is the IANA zone of Quiet; empty is UTC.
	TimeZone string
	Quiet    QuietHours
	OptOuts  []OptOut
}

// QuietHours are a daily span of local time, HH:MM to HH:MM, which may cross
// midnight. Both empty is none.
type QuietHours struct {
	Start string
	End   string
}

// OptOut turns off a category on a channel, or on every channel when
// Channel is empty.
type OptOut struct {
	Category string
	Channel  Channel
}

// MaxOptOuts bounds the opt-outs of one user.
const MaxOptOuts = 100

// Validate reports the first invalid preference as an error matching
// ErrInvalid.
func (p Preferences) Validate() error {
	if len(p.Locale) > 35 || strings.ContainsFunc(p.Locale, func(r rune) bool {
		return r != '-' && r != '_' && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9')
	}) {
		return Invalid("locale", "The locale must be a language tag such as zh-CN.")
	}
	if p.TimeZone != "" {
		if _, err := time.LoadLocation(p.TimeZone); err != nil || p.TimeZone == "Local" {
			return Invalid("time_zone", "The time zone must be an IANA name such as Asia/Shanghai.")
		}
	}
	if (p.Quiet.Start == "") != (p.Quiet.End == "") {
		return Invalid("quiet_hours", "Quiet hours need both a start and an end.")
	}
	if p.Quiet.Start != "" {
		start, ok1 := clock(p.Quiet.Start)
		end, ok2 := clock(p.Quiet.End)
		if !ok1 || !ok2 {
			return Invalid("quiet_hours", "Quiet hours must be times such as 22:00.")
		}
		if start == end {
			return Invalid("quiet_hours", "Quiet hours must not start and end at the same time.")
		}
	}
	if len(p.OptOuts) > MaxOptOuts {
		return Invalid("opt_outs", fmt.Sprintf("At most %d opt-outs are allowed.", MaxOptOuts))
	}
	for _, o := range p.OptOuts {
		if o.Category == "" || len(o.Category) > 100 {
			return Invalid("opt_outs", "Each opt-out needs a category.")
		}
		if o.Channel != "" && !o.Channel.Valid() {
			return Invalid("opt_outs", "Unknown channel.")
		}
	}
	return nil
}

// Normalize drops repeated opt-outs and sorts them, so that equal
// preferences compare equal.
func (p Preferences) Normalize() Preferences {
	p.OptOuts = slices.Clone(p.OptOuts)
	slices.SortFunc(p.OptOuts, func(a, b OptOut) int {
		if c := strings.Compare(a.Category, b.Category); c != 0 {
			return c
		}
		return strings.Compare(string(a.Channel), string(b.Channel))
	})
	p.OptOuts = slices.Compact(p.OptOuts)
	return p
}

// OptedOut reports whether the user turned off category on channel c.
func (p Preferences) OptedOut(category string, c Channel) bool {
	return slices.ContainsFunc(p.OptOuts, func(o OptOut) bool {
		return o.Category == category && (o.Channel == "" || o.Channel == c)
	})
}

// QuietUntil returns when the user's quiet hours end, if now is within
// them, and the zero time if it is not.
func (p Preferences) QuietUntil(now time.Time) time.Time {
	start, ok1 := clock(p.Quiet.Start)
	end, ok2 := clock(p.Quiet.End)
	if !ok1 || !ok2 || start == end {
		return time.Time{}
	}
	loc := location(p.TimeZone)
	local := now.In(loc)
	midnight := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	minute := local.Hour()*60 + local.Minute()
	at := func(day, m int) time.Time {
		return time.Date(midnight.Year(), midnight.Month(), midnight.Day()+day, m/60, m%60, 0, 0, loc)
	}
	if start < end {
		if minute >= start && minute < end {
			return at(0, end)
		}
		return time.Time{}
	}
	// The span crosses midnight.
	switch {
	case minute >= start:
		return at(1, end)
	case minute < end:
		return at(0, end)
	}
	return time.Time{}
}

// clock parses HH:MM into minutes after midnight.
func clock(s string) (int, bool) {
	h, m, ok := strings.Cut(s, ":")
	if !ok || len(h) != 2 || len(m) != 2 {
		return 0, false
	}
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, false
	}
	return hh*60 + mm, true
}
