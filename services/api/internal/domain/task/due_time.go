package taskdom

import "regexp"

// dueTimePattern is the only shape tasks.due_time accepts: a zero-padded
// 24-hour wall-clock time, the same rule as the ck_tasks_due_time constraint
// in migration 000118. "9:00", "24:00" and "" are all refused, so the API and
// the database agree on what a due time looks like.
var dueTimePattern = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// ValidDueTime reports whether s is an "HH:MM" time of day.
func ValidDueTime(s string) bool {
	return dueTimePattern.MatchString(s)
}
