package tests

import (
	"context"
	"strings"
	"testing"
)

// Expected outputs are GNU date's.
func TestDateParsingAndFormats(t *testing.T) {
	tests := []struct {
		script string
		want   string
	}{
		{`date -u -d @0`, "Thu Jan  1 00:00:00 UTC 1970"},
		{`date -u -d @1700000000 +%s`, "1700000000"},
		{`date -u -d '2024-02-29 13:45:01' '+%a %A %b %B %d %e %j %H %I %p %M %S %y %C %u %w %U %W %V %G'`,
			"Thu Thursday Feb February 29 29 060 13 01 PM 45 01 24 20 4 4 08 09 09 2024"},
		{`date -u -d '2024-02-29 13:45:01' '+%F %T %D %R %r'`, "2024-02-29 13:45:01 02/29/24 13:45 01:45:01 PM"},
		{`date -u -d 2024-01-01 -I`, "2024-01-01"},
		{`date -u -d '2024-01-01 10:00' -Iseconds`, "2024-01-01T10:00:00+00:00"},
		{`date -u -d '2024-01-01 10:00' -R`, "Mon, 01 Jan 2024 10:00:00 +0000"},
		{`date -u -d '2024-01-01 10:00' --rfc-3339=seconds`, "2024-01-01 10:00:00+00:00"},
		{`date -u -d '2024-01-31 +1 month' +%F`, "2024-03-02"},
		{`date -u -d '2024-03-10 3 days ago' +%F`, "2024-03-07"},
		{`date -u -d '2024-03-10 -2 weeks' +%F`, "2024-02-25"},
		{`date -u -d '2024-03-10 10:00 1 hour ago' +%T`, "09:00:00"},
		{`date -u -d '2024-03-10 tomorrow' +%F`, "2024-03-11"},
		{`date -u -d 'Jan 2 2024' +%F`, "2024-01-02"},
		{`date -u -d '2024-01-02 03:04:05 UTC' +%s`, "1704164645"},
		{`date -u -d '2024-01-01 12:00' '+%-d/%-m %_H %3N %^a'`, "1/1 12 000 MON"},
		{`date -u -r /f +%Y`, ""},
		{`date -d garbage 2>&1; echo rc=$?`, "date: invalid date 'garbage'\nrc=1"},
		{`date -s now 2>&1; echo rc=$?`, "date: cannot set date: Operation not permitted\nrc=1"},
	}
	for _, tt := range tests {
		t.Run(tt.script, func(t *testing.T) {
			var buf strings.Builder
			s := NewTestShell(t, &buf)
			defer s.Close()
			_ = s.Run(context.Background(), "touch /f; "+tt.script)
			got := strings.TrimSuffix(buf.String(), "\n")
			if tt.want == "" {
				if len(got) != 4 {
					t.Fatalf("output = %q, want a year", got)
				}
				return
			}
			if got != tt.want {
				t.Fatalf("output = %q, want %q", got, tt.want)
			}
		})
	}
}
