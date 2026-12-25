package metrics

import "time"

// windowDays is how many calendar days in UTC the last 30 days are, today
// included.
const windowDays = 30

// WindowStart is where the last 30 days of every view begin, as of now: 00:00
// UTC of the day 29 days before that of now (AC-DSH-02).
func WindowStart(now time.Time) time.Time {
	// Truncate counts from the zero time in UTC, so this is a whole day of UTC.
	return now.UTC().Truncate(24*time.Hour).AddDate(0, 0, 1-windowDays)
}
