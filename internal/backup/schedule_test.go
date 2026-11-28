package backup

import (
	"testing"
	"time"
)

func TestParseSchedule(t *testing.T) {
	got, err := ParseSchedule("02:30")
	if err != nil {
		t.Fatalf("ParseSchedule: %v", err)
	}
	if got != (Schedule{Hour: 2, Minute: 30}) {
		t.Errorf("got %+v", got)
	}
}

func TestParseScheduleRejectsGarbage(t *testing.T) {
	for _, in := range []string{"", "25:00", "2:5pm", "6h"} {
		if _, err := ParseSchedule(in); err == nil {
			t.Errorf("ParseSchedule(%q) succeeded, want error", in)
		}
	}
}

func TestScheduleNext(t *testing.T) {
	sched := Schedule{Hour: 2, Minute: 30}
	cases := map[string]struct{ now, want time.Time }{
		"before today's slot": {
			time.Date(2026, 1, 10, 1, 0, 0, 0, time.UTC),
			time.Date(2026, 1, 10, 2, 30, 0, 0, time.UTC),
		},
		"exactly at slot rolls to tomorrow": {
			time.Date(2026, 1, 10, 2, 30, 0, 0, time.UTC),
			time.Date(2026, 1, 11, 2, 30, 0, 0, time.UTC),
		},
		"after slot": {
			time.Date(2026, 1, 31, 23, 0, 0, 0, time.UTC),
			time.Date(2026, 2, 1, 2, 30, 0, 0, time.UTC),
		},
	}
	for name, c := range cases {
		if got := sched.Next(c.now); !got.Equal(c.want) {
			t.Errorf("%s: got %v, want %v", name, got, c.want)
		}
	}
}
