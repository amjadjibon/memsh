package tests

import (
	"context"
	"strings"
	"testing"
)

// Expected outputs are GNU tr's.
func TestTrSets(t *testing.T) {
	const input = `printf 'Hello, World-1 a-z\tA\\b\n2nd\n' | `
	tests := []struct {
		cmd  string
		want string
	}{
		{`tr '\n' ' '`, "Hello, World-1 a-z\tA\\b 2nd "},
		{`tr 'a\-z' '123'`, "Hello, World21 123\tA\\b\n2nd\n"},
		{`tr -d '[:punct:]'`, "Hello World1 az\tAb\n2nd\n"},
		{`tr '[:lower:]' '[:upper:]'`, "HELLO, WORLD-1 A-Z\tA\\B\n2ND\n"},
		{`tr '\101' x`, "Hello, World-1 a-z\tx\\b\n2nd\n"},
		{`tr -d '[:digit:]-'`, "Hello, World az\tA\\b\nnd\n"},
		{`tr -d '\t\\'`, "Hello, World-1 a-zAb\n2nd\n"},
	}
	for _, tt := range tests {
		t.Run(tt.cmd, func(t *testing.T) {
			var buf strings.Builder
			s := NewTestShell(t, &buf)
			defer s.Close()
			_ = s.Run(context.Background(), input+tt.cmd)
			if got := buf.String(); got != tt.want {
				t.Fatalf("output = %q, want %q", got, tt.want)
			}
		})
	}
}
