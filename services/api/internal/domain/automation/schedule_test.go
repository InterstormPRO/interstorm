package automationdom

import (
	"testing"
	"time"
)

func mustTime(t *testing.T, v string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, v)
	if err != nil {
		t.Fatalf("parse %q: %v", v, err)
	}
	return parsed
}

func TestCronScheduleValidate(t *testing.T) {
	valid := CronSchedule{
		Days:            []int{1, 2, 3, 4, 5},
		TimeFrom:        "09:00",
		TimeTo:          "19:00",
		IntervalMinutes: 45,
		Timezone:        "Europe/Moscow",
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid schedule rejected: %v", err)
	}

	cases := []struct {
		name     string
		schedule CronSchedule
	}{
		{"no days", CronSchedule{Days: nil, TimeFrom: "09:00", TimeTo: "19:00", IntervalMinutes: 45}},
		{"day zero", CronSchedule{Days: []int{0}, TimeFrom: "09:00", TimeTo: "19:00", IntervalMinutes: 45}},
		{"day eight", CronSchedule{Days: []int{8}, TimeFrom: "09:00", TimeTo: "19:00", IntervalMinutes: 45}},
		{"duplicate day", CronSchedule{Days: []int{1, 1}, TimeFrom: "09:00", TimeTo: "19:00", IntervalMinutes: 45}},
		{"unpadded clock", CronSchedule{Days: []int{1}, TimeFrom: "9:00", TimeTo: "19:00", IntervalMinutes: 45}},
		{"empty to", CronSchedule{Days: []int{1}, TimeFrom: "09:00", IntervalMinutes: 45}},
		{"to equals from", CronSchedule{Days: []int{1}, TimeFrom: "09:00", TimeTo: "09:00", IntervalMinutes: 45}},
		{"to before from", CronSchedule{Days: []int{1}, TimeFrom: "19:00", TimeTo: "09:00", IntervalMinutes: 45}},
		{"interval too small", CronSchedule{Days: []int{1}, TimeFrom: "09:00", TimeTo: "19:00", IntervalMinutes: 4}},
		{"interval larger than window", CronSchedule{Days: []int{1}, TimeFrom: "09:00", TimeTo: "09:30", IntervalMinutes: 45}},
		{"unknown timezone", CronSchedule{Days: []int{1}, TimeFrom: "09:00", TimeTo: "19:00", IntervalMinutes: 45, Timezone: "Mars/Olympus"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.schedule.Validate(); err == nil {
				t.Fatalf("schedule %+v was accepted, want an error", tc.schedule)
			}
		})
	}

	// Empty Timezone is the documented UTC fallback, not an error.
	if err := (&CronSchedule{Days: []int{1}, TimeFrom: "09:00", TimeTo: "09:30", IntervalMinutes: 30}).Validate(); err != nil {
		t.Fatalf("empty timezone rejected: %v", err)
	}
}

func TestCronScheduleOccurrencesPerDay(t *testing.T) {
	weekdays := CronSchedule{Days: []int{1, 2, 3, 4, 5}, TimeFrom: "09:00", TimeTo: "19:00", IntervalMinutes: 45}
	// 09:00 … 18:45, stepping 45 minutes = 14 fires (18:45 + 45m would be
	// 19:30, past the window).
	if got := weekdays.OccurrencesPerDay(); got != 14 {
		t.Fatalf("OccurrencesPerDay = %d, want 14", got)
	}
	hourly := CronSchedule{Days: []int{1}, TimeFrom: "09:00", TimeTo: "10:00", IntervalMinutes: 60}
	if got := hourly.OccurrencesPerDay(); got != 2 {
		t.Fatalf("OccurrencesPerDay = %d, want 2", got)
	}
	if got := (&CronSchedule{Days: []int{1}, TimeFrom: "9:00"}).OccurrencesPerDay(); got != 0 {
		t.Fatalf("OccurrencesPerDay of an invalid schedule = %d, want 0", got)
	}
}

// TestCronScheduleNextWeekdays pins the exact shape of the requirement:
// "every weekday from 09:00 to 19:00 every 45 minutes".
func TestCronScheduleNextWeekdays(t *testing.T) {
	schedule := CronSchedule{
		Days:            []int{1, 2, 3, 4, 5},
		TimeFrom:        "09:00",
		TimeTo:          "19:00",
		IntervalMinutes: 45,
	}

	cases := []struct {
		name  string
		after string
		want  string
	}{
		{"before the window", "2026-11-30T08:00:00Z", "2026-11-30T09:00:00Z"},
		{"exactly on a fire", "2026-11-30T09:00:00Z", "2026-11-30T09:45:00Z"},
		{"mid window", "2026-11-30T10:00:00Z", "2026-11-30T10:30:00Z"},
		{"last fire of the day", "2026-11-30T18:45:00Z", "2026-12-01T09:00:00Z"},
		{"after the window", "2026-11-30T19:30:00Z", "2026-12-01T09:00:00Z"},
		{"friday evening skips the weekend", "2026-12-04T19:30:00Z", "2026-12-07T09:00:00Z"},
		{"saturday skips to monday", "2026-12-05T12:00:00Z", "2026-12-07T09:00:00Z"},
		{"sunday skips to monday", "2026-12-06T23:59:00Z", "2026-12-07T09:00:00Z"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			next, ok := schedule.Next(mustTime(t, tc.after))
			if !ok {
				t.Fatalf("Next(%s) returned no fire", tc.after)
			}
			if got := next.UTC().Format(time.RFC3339); got != tc.want {
				t.Fatalf("Next(%s) = %s, want %s", tc.after, got, tc.want)
			}
		})
	}
}

// TestCronScheduleNextFullDay walks a whole day to pin the fire grid (an
// anchored step from TimeFrom, never cron's "every Nth minute of every hour").
func TestCronScheduleNextFullDay(t *testing.T) {
	schedule := CronSchedule{
		Days:            []int{1},
		TimeFrom:        "09:00",
		TimeTo:          "19:00",
		IntervalMinutes: 45,
	}
	want := []string{
		"09:00", "09:45", "10:30", "11:15", "12:00", "12:45", "13:30",
		"14:15", "15:00", "15:45", "16:30", "17:15", "18:00", "18:45",
	}
	after := mustTime(t, "2026-11-30T00:00:00Z")
	for i, expected := range want {
		next, ok := schedule.Next(after)
		if !ok {
			t.Fatalf("fire %d: no next fire after %s", i, after)
		}
		if got := next.UTC().Format("15:04"); got != expected {
			t.Fatalf("fire %d = %s, want %s", i, got, expected)
		}
		after = next
	}
	// The fire after the last one of the day belongs to the following Monday.
	next, ok := schedule.Next(after)
	if !ok {
		t.Fatal("no fire after the last one of the day")
	}
	if got := next.UTC().Format(time.RFC3339); got != "2026-12-07T09:00:00Z" {
		t.Fatalf("next weekly fire = %s, want 2026-12-07T09:00:00Z", got)
	}
}

func TestCronScheduleNextUsesScheduleTimezone(t *testing.T) {
	schedule := CronSchedule{
		Days:            []int{1, 2, 3, 4, 5, 6, 7},
		TimeFrom:        "09:00",
		TimeTo:          "10:00",
		IntervalMinutes: 60,
		Timezone:        "Europe/Moscow",
	}
	// 05:30 UTC is 08:30 in Moscow, before the window.
	next, ok := schedule.Next(mustTime(t, "2026-11-30T05:30:00Z"))
	if !ok {
		t.Fatal("no fire")
	}
	if got := next.UTC().Format(time.RFC3339); got != "2026-11-30T06:00:00Z" {
		t.Fatalf("Next = %s, want 2026-11-30T06:00:00Z (09:00 MSK)", got)
	}
	// 23:00 MSK on Sunday is already Monday in UTC terms? No — 20:00 UTC is
	// 23:00 MSK Sunday, so the next fire must be Monday 09:00 MSK.
	next, ok = schedule.Next(mustTime(t, "2026-11-29T20:00:00Z"))
	if !ok {
		t.Fatal("no fire")
	}
	if got := next.UTC().Format(time.RFC3339); got != "2026-11-30T06:00:00Z" {
		t.Fatalf("Next = %s, want 2026-11-30T06:00:00Z (Monday 09:00 MSK)", got)
	}
}

// TestCronScheduleNextAcrossDST makes sure a DST transition can neither stall
// the scan nor produce the same fire twice — both would silently change how
// often an automation runs.
func TestCronScheduleNextAcrossDST(t *testing.T) {
	schedule := CronSchedule{
		Days:            []int{1, 2, 3, 4, 5, 6, 7},
		TimeFrom:        "01:00",
		TimeTo:          "05:00",
		IntervalMinutes: 60,
		Timezone:        "America/New_York",
	}
	// Spring forward (2027-03-14) and fall back (2027-11-07) in the same walk.
	starts := []string{"2027-03-13T00:00:00Z", "2027-11-06T00:00:00Z"}
	for _, start := range starts {
		t.Run(start, func(t *testing.T) {
			after := mustTime(t, start)
			previous := after
			for i := 0; i < 60; i++ {
				next, ok := schedule.Next(after)
				if !ok {
					t.Fatalf("fire %d: no next fire after %s", i, after)
				}
				if !next.After(previous) {
					t.Fatalf("fire %d: %s is not after %s", i, next, previous)
				}
				previous = next
				after = next
			}
		})
	}
}

func TestCronScheduleNextMisconfigured(t *testing.T) {
	if _, ok := (&CronSchedule{TimeFrom: "09:00", TimeTo: "19:00", IntervalMinutes: 45}).Next(time.Now()); ok {
		t.Fatal("a schedule without days produced a fire")
	}
	if _, ok := (&CronSchedule{Days: []int{1}, TimeFrom: "09:00", TimeTo: "09:00", IntervalMinutes: 45}).Next(time.Now()); ok {
		t.Fatal("an empty window produced a fire")
	}
	if _, ok := (*CronSchedule)(nil).Next(time.Now()); ok {
		t.Fatal("a nil schedule produced a fire")
	}
}
