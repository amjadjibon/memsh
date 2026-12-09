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

// Expected outputs are GNU head's and tail's.
func TestHeadTailCountsAndHeaders(t *testing.T) {
	tests := []struct {
		script string
		want   string
	}{
		{`seq 5 | head -n -2`, "1\n2\n3\n"},
		{`seq 5 | head -n-2`, "1\n2\n3\n"},
		{`printf 'abcdef' | head -c -2`, "abcd"},
		{`seq 5 | tail -n +3`, "3\n4\n5\n"},
		{`seq 5 | tail -n +0`, "1\n2\n3\n4\n5\n"},
		{`seq 3 | tail -c +3`, "2\n3\n"},
		{`seq 3 | tail -c 4`, "2\n3\n"},
		{`seq 3000 | head -c 1K | wc -c`, "1024\n"},
		{`seq 5 | head --lines=2`, "1\n2\n"},
		{`head -n1 /a /b`, "==> /a <==\n1\n\n==> /b <==\n1\n"},
		{`head -q -n1 /a /b`, "1\n1\n"},
		{`tail -v -n1 /a`, "==> /a <==\n3\n"},
		{`tail -n1 /a /nope /b 2>&1; echo rc=$?`, "==> /a <==\n3\ntail: cannot open '/nope' for reading: No such file or directory\n\n==> /b <==\n2\nrc=1\n"},
		{`head -n x /a 2>/dev/null; echo rc=$?`, "rc=1\n"},
		{`tail -f /a 2>/dev/null; echo rc=$?`, "rc=1\n"},
	}
	for _, tt := range tests {
		t.Run(tt.script, func(t *testing.T) {
			fs := afero.NewMemMapFs()
			_ = afero.WriteFile(fs, "/a", []byte("1\n2\n3\n"), 0o644)
			_ = afero.WriteFile(fs, "/b", []byte("1\n2\n"), 0o644)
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
