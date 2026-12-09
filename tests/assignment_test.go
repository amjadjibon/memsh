package tests

import (
	"context"
	"strings"
	"testing"
)

// Backslashes in an unquoted assignment value quote the next character and are
// removed, as in bash. mvdan.cc/sh before v3.15.0 kept them.
func TestAssignmentBackslashes(t *testing.T) {
	tests := []struct {
		script string
		want   string
	}{
		{`x=a\'b; echo "$x"`, "a'b"},
		{`x='it'\''s'; echo "$x"`, "it's"},
		{`x=\$HOME; echo "$x"`, "$HOME"},
		{`x=a\ b; echo "$x"`, "a b"},
		{`x=\~; echo "$x"`, "~"},
		{`x=a\\b; echo "$x"`, `a\b`},
	}
	for _, tt := range tests {
		t.Run(tt.script, func(t *testing.T) {
			var buf strings.Builder
			s := NewTestShell(t, &buf)
			defer s.Close()
			_ = s.Run(context.Background(), tt.script)
			if got := strings.TrimSpace(buf.String()); got != tt.want {
				t.Fatalf("output = %q, want %q", got, tt.want)
			}
		})
	}
}
