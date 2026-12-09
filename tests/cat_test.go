package tests

import (
	"context"
	"strings"
	"testing"

	"github.com/amjadjibon/memsh/pkg/shell"
	"github.com/spf13/afero"
)

// Expected outputs are GNU cat's.
func TestCatOptions(t *testing.T) {
	tests := []struct {
		script string
		want   string
	}{
		{`cat -n /f`, "     1\ta\tb\n     2\t\n     3\t\n     4\tc\n"},
		{`cat -b /f`, "     1\ta\tb\n\n\n     2\tc\n"},
		{`cat -s /f`, "a\tb\n\nc\n"},
		{`cat -A /f`, "a^Ib$\n$\n$\nc$\n"},
		{`cat -v /ctl`, "^A^?M-C\n"},
		{`cat -n /f /g`, "     1\ta\tb\n     2\t\n     3\t\n     4\tc\n     5\tg\n"},
		{`cat /nope /g; echo rc=$?`, "cat: /nope: No such file or directory\ng\nrc=1\n"},
		{`cat /; echo rc=$?`, "cat: /: Is a directory\nrc=1\n"},
	}
	for _, tt := range tests {
		t.Run(tt.script, func(t *testing.T) {
			fs := afero.NewMemMapFs()
			_ = afero.WriteFile(fs, "/f", []byte("a\tb\n\n\nc\n"), 0o644)
			_ = afero.WriteFile(fs, "/g", []byte("g\n"), 0o644)
			_ = afero.WriteFile(fs, "/ctl", []byte("\x01\x7f\xc3\n"), 0o644)
			var buf strings.Builder
			s := NewTestShell(t, &buf, shell.WithFS(fs))
			defer s.Close()
			_ = s.Run(context.Background(), tt.script)
			if got := buf.String(); got != tt.want {
				t.Fatalf("output = %q, want %q", got, tt.want)
			}
		})
	}
}
