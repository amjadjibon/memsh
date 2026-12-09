package tests

import (
	"context"
	"strings"
	"testing"

	"github.com/spf13/afero"

	"github.com/amjadjibon/memsh/pkg/shell"
)

func TestHeadTailLegacyCount(t *testing.T) {
	cases := map[string]string{
		"head -2 /f":       "1\n2",
		"tail -1 /f":       "4",
		"cat /f | head -3": "1\n2\n3",
		"head -n1 /f":      "1",
	}
	for script, want := range cases {
		t.Run(script, func(t *testing.T) {
			fs := afero.NewMemMapFs()
			_ = afero.WriteFile(fs, "/f", []byte("1\n2\n3\n4\n"), 0o644)
			var buf strings.Builder
			s := NewTestShell(t, &buf, shell.WithFS(fs))
			if err := s.Run(context.Background(), script); err != nil {
				t.Fatalf("run: %v", err)
			}
			if got := strings.TrimSpace(buf.String()); got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		})
	}
}

func TestHeadTailPreserveLineBytes(t *testing.T) {
	longLine := strings.Repeat("x", 70*1024)
	for _, tc := range []struct {
		script, input, want string
	}{
		{"head -n1 /f", "first\r\nlast", "first\r\n"},
		{"head -n2 /f", "first\nlast", "first\nlast"},
		{"head -n1 /f", longLine + "\nlast", longLine + "\n"},
		{"tail -n1 /f", "first\nlast", "last"},
		{"tail -n2 /f", "first\nsecond\r\nlast", "second\r\nlast"},
		{"tail -n2 /f", "first\n" + longLine + "\nlast", longLine + "\nlast"},
		{"tail -n2 /f", "\n", "\n"},
		{"tail -n0 /f", "first\nlast", ""},
	} {
		t.Run(tc.script, func(t *testing.T) {
			fs := afero.NewMemMapFs()
			if err := afero.WriteFile(fs, "/f", []byte(tc.input), 0o644); err != nil {
				t.Fatal(err)
			}
			var buf strings.Builder
			s := NewTestShell(t, &buf, shell.WithFS(fs))
			if err := s.Run(t.Context(), tc.script); err != nil {
				t.Fatal(err)
			}
			if got := buf.String(); got != tc.want {
				t.Fatalf("got %q (%d bytes), want %q (%d bytes)",
					got[:min(24, len(got))], len(got), tc.want[:min(24, len(tc.want))], len(tc.want))
			}
		})
	}
}
