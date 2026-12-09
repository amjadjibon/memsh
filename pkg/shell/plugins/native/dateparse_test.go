package native

import (
	"testing"
	"time"
)

// Relative items and weekdays against a fixed now, Wednesday 2026-12-09
// 10:00 UTC. Expected values are GNU date's for the same now.
func TestParseDateStringRelative(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	tests := map[string]string{
		"":                    "2026-12-09 00:00:00",
		"now":                 "2026-12-09 10:00:00",
		"today":               "2026-12-09 10:00:00",
		"UTC":                 "2026-12-09 00:00:00",
		"14:30":               "2026-12-09 14:30:00",
		"5":                   "2026-12-09 05:00:00",
		"Mar 5":               "2026-03-05 00:00:00",
		"wednesday":           "2026-12-09 00:00:00",
		"friday":              "2026-12-11 00:00:00",
		"next wednesday":      "2026-12-16 00:00:00",
		"next friday":         "2026-12-11 00:00:00",
		"last wednesday":      "2026-12-02 00:00:00",
		"last friday":         "2026-12-04 00:00:00",
		"friday 9am":          "2026-12-11 09:00:00",
		"tomorrow 9am":        "2026-12-10 09:00:00",
		"yesterday":           "2026-12-08 10:00:00",
		"next week":           "2026-12-16 10:00:00",
		"fortnight ago":       "2026-11-25 10:00:00",
		"1 year 2 months ago": "2027-10-09 10:00:00",
		"+90 minutes":         "2026-12-09 11:30:00",
		"day":                 "2026-12-10 10:00:00",
	}
	for in, want := range tests {
		got, err := parseDateString(in, now, time.UTC)
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if s := got.UTC().Format("2006-01-02 15:04:05"); s != want {
			t.Errorf("%q = %s, want %s", in, s, want)
		}
	}
}
