package automationdom

import (
	"fmt"
	"time"
)

// CronSchedule is the user-facing shape of a recurring TriggerCron schedule:
// which days of the week, a daily time window, and a fixed step between fires
// inside that window — the thing the builder UI edits, instead of a raw cron
// expression.
//
// It exists because a standard 5-field cron can only say "these minute values
// within every hour", so "every 45 minutes from 09:00 to 19:00" (09:00, 09:45,
// 10:30 … 18:45) is not representable there at all: "*/45" would fire at 09:00
// and 09:45 of every hour, i.e. twice within a quarter of an hour. A schedule
// is evaluated in its own IANA timezone; a legacy TriggerConfig.CronExpression
// stays UTC.
type CronSchedule struct {
	// Days are ISO-8601 weekdays: 1 = Monday … 7 = Sunday.
	Days []int `json:"days"`
	// TimeFrom/TimeTo bound the daily window as "HH:MM" in Timezone. A fire
	// always happens at TimeFrom; the following ones step every
	// IntervalMinutes and none is later than TimeTo.
	TimeFrom string `json:"time_from"`
	TimeTo   string `json:"time_to"`
	// IntervalMinutes is the step between fires inside the window.
	IntervalMinutes int `json:"interval_minutes"`
	// Timezone is an IANA location name ("Europe/Moscow"). Empty means UTC —
	// the same convention the legacy cron expression already had, and what
	// the UI shows for an automation that was never converted to a schedule.
	Timezone string `json:"timezone"`
}

const (
	// MinScheduleIntervalMinutes is the smallest accepted step. The cron
	// scheduler ticks once a minute, so a finer step would be silently
	// rounded off the schedule's own grid.
	MinScheduleIntervalMinutes = 5
	// MaxScheduleIntervalMinutes is the largest accepted step: a full day,
	// which collapses the window to a single fire at TimeFrom.
	MaxScheduleIntervalMinutes = 24 * 60
	// maxScheduleHorizonDays bounds Next's forward scan: a week plus one day
	// of slack is enough to cross any weekday selection, DST included.
	maxScheduleHorizonDays = 8
)

// Validate rejects a schedule that could never fire or that hides an
// ambiguity (duplicate days, an interval too large for the window). Callers
// wrap the returned error in ErrNodeConfigInvalid.
func (s *CronSchedule) Validate() error {
	if s == nil {
		return fmt.Errorf("schedule is required")
	}
	if len(s.Days) == 0 {
		return fmt.Errorf("schedule requires at least one day of the week")
	}
	seen := make(map[int]bool, len(s.Days))
	for _, d := range s.Days {
		if d < 1 || d > 7 {
			return fmt.Errorf("schedule day %d is out of range 1..7 (1 = Monday)", d)
		}
		if seen[d] {
			return fmt.Errorf("schedule day %d is listed twice", d)
		}
		seen[d] = true
	}
	from, err := parseClockMinutes(s.TimeFrom)
	if err != nil {
		return err
	}
	to, err := parseClockMinutes(s.TimeTo)
	if err != nil {
		return err
	}
	if to <= from {
		return fmt.Errorf("schedule time_to %q must be after time_from %q", s.TimeTo, s.TimeFrom)
	}
	if s.IntervalMinutes < MinScheduleIntervalMinutes {
		return fmt.Errorf("schedule interval_minutes must be at least %d", MinScheduleIntervalMinutes)
	}
	if s.IntervalMinutes > MaxScheduleIntervalMinutes {
		return fmt.Errorf("schedule interval_minutes must be at most %d", MaxScheduleIntervalMinutes)
	}
	if s.IntervalMinutes > to-from {
		return fmt.Errorf("schedule interval_minutes %d does not fit the %s–%s window", s.IntervalMinutes, s.TimeFrom, s.TimeTo)
	}
	if _, err := s.location(); err != nil {
		return err
	}
	return nil
}

// OccurrencesPerDay is how many fires a full day of this schedule produces —
// the number the builder UI shows as "≈N times a day".
func (s *CronSchedule) OccurrencesPerDay() int {
	from, fromErr := parseClockMinutes(s.TimeFrom)
	to, toErr := parseClockMinutes(s.TimeTo)
	if fromErr != nil || toErr != nil || s.IntervalMinutes < MinScheduleIntervalMinutes || to <= from {
		return 0
	}
	return (to-from)/s.IntervalMinutes + 1
}

// Next returns the first fire strictly after `after`, in the schedule's own
// timezone. The bool is false when no fire falls inside the forward horizon,
// which only happens for a misconfigured schedule (Validate should have
// rejected it first) — the scheduler treats that as "not due", never as an
// error worth retrying.
//
// Times are compared as instants, so a fire is "the next one" even when the
// schedule's local date is still the previous one in UTC. DST is left to
// time.Date: a fire that lands on a skipped local time normalizes the same way
// any other time.Date in the codebase does, and because the scan always
// compares instants a fall-back hour can never produce the same fire twice.
func (s *CronSchedule) Next(after time.Time) (time.Time, bool) {
	if s == nil {
		return time.Time{}, false
	}
	from, fromErr := parseClockMinutes(s.TimeFrom)
	to, toErr := parseClockMinutes(s.TimeTo)
	if fromErr != nil || toErr != nil || to <= from {
		return time.Time{}, false
	}
	step := s.IntervalMinutes
	if step < MinScheduleIntervalMinutes {
		return time.Time{}, false
	}
	loc, err := s.location()
	if err != nil {
		loc = time.UTC
	}
	days := make(map[time.Weekday]bool, len(s.Days))
	for _, d := range s.Days {
		if d >= 1 && d <= 7 {
			days[isoWeekday(d)] = true
		}
	}
	if len(days) == 0 {
		return time.Time{}, false
	}

	// Walk local calendar days, starting from the day `after` falls on in the
	// schedule's timezone — "Monday 09:00" must mean 09:00 where the schedule
	// lives, not 09:00 UTC rendered there.
	start := after.In(loc)
	day := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, loc)
	for i := 0; i < maxScheduleHorizonDays; i++ {
		d := day.AddDate(0, 0, i)
		if !days[d.Weekday()] {
			continue
		}
		for m := from; m <= to; m += step {
			candidate := time.Date(d.Year(), d.Month(), d.Day(), m/60, m%60, 0, 0, loc)
			if candidate.After(after) {
				return candidate, true
			}
		}
	}
	return time.Time{}, false
}

// isoWeekday maps an ISO-8601 weekday (1 = Monday … 7 = Sunday) onto Go's
// time.Weekday (0 = Sunday).
func isoWeekday(iso int) time.Weekday {
	return time.Weekday(iso % 7)
}

// parseClockMinutes turns "HH:MM" into minutes since local midnight. The
// length/colon check is explicit because time.Parse accepts an unpadded hour
// ("9:00"), which would let two spellings of the same schedule exist in the
// stored config.
func parseClockMinutes(v string) (int, error) {
	if len(v) != 5 || v[2] != ':' {
		return 0, fmt.Errorf("schedule time %q is not HH:MM", v)
	}
	parsed, err := time.Parse("15:04", v)
	if err != nil {
		return 0, fmt.Errorf("schedule time %q is not HH:MM", v)
	}
	return parsed.Hour()*60 + parsed.Minute(), nil
}

// location resolves the schedule's timezone, falling back to UTC for the empty
// value (the legacy-cron convention).
func (s *CronSchedule) location() (*time.Location, error) {
	if s.Timezone == "" {
		return time.UTC, nil
	}
	loc, err := time.LoadLocation(s.Timezone)
	if err != nil {
		return nil, fmt.Errorf("schedule timezone %q is not a known IANA location", s.Timezone)
	}
	return loc, nil
}
