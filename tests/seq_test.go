package tests

import (
	"context"
	"strings"
	"testing"
)

// Expected outputs are GNU seq's.
func TestSeqOptions(t *testing.T) {
	tests := []struct {
		script string
		want   string
	}{
		{`seq 3`, "1\n2\n3\n"},
		{`seq 5 -2 1`, "5\n3\n1\n"},
		{`seq -w 8 10`, "08\n09\n10\n"},
		{`seq -w -5 3 5`, "-5\n-2\n01\n04\n"},
		{`seq 0 0.5 2`, "0.0\n0.5\n1.0\n1.5\n2.0\n"},
		{`seq 1 0.1 1.3`, "1.0\n1.1\n1.2\n1.3\n"},
		{`seq -s, 3`, "1,2,3\n"},
		{`seq -f %03g 3`, "001\n002\n003\n"},
		{`seq -1 1`, "-1\n0\n1\n"},
		{`seq 5 1`, ""},
		{`seq 1 0 3 2>&1; echo rc=$?`, "memsh: seq: invalid Zero increment value: '0'\nrc=1\n"},
		{`seq x 2>&1; echo rc=$?`, "memsh: seq: invalid floating point argument: 'x'\nrc=1\n"},
	}
	for _, tt := range tests {
		t.Run(tt.script, func(t *testing.T) {
			var buf strings.Builder
			s := NewTestShell(t, &buf)
			defer s.Close()
			_ = s.Run(context.Background(), tt.script)
			if got := buf.String(); got != tt.want {
				t.Fatalf("output = %q, want %q", got, tt.want)
			}
		})
	}
}
