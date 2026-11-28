package backup

import (
	"fmt"
	"time"
)

// Schedule is a daily wall-clock time (local zone). Chosen over interval
// durations because the run time stays predictable across pod restarts: an
// interval would restart its countdown on every reschedule of the pod and
// drift into working hours.
type Schedule struct {
	Hour   int
	Minute int
}

const scheduleLayout = "15:04"

func ParseSchedule(s string) (Schedule, error) {
	t, err := time.Parse(scheduleLayout, s)
	if err != nil {
		return Schedule{}, fmt.Errorf("schedule %q must be HH:MM (24h): %w", s, err)
	}
	return Schedule{Hour: t.Hour(), Minute: t.Minute()}, nil
}

// Next returns the first scheduled time strictly after now.
func (s Schedule) Next(now time.Time) time.Time {
	next := time.Date(now.Year(), now.Month(), now.Day(), s.Hour, s.Minute, 0, 0, now.Location())
	if next.After(now) {
		return next
	}
	return time.Date(now.Year(), now.Month(), now.Day()+1, s.Hour, s.Minute, 0, 0, now.Location())
}
