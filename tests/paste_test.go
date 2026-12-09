package tests

import (
	"context"
	"strings"
	"testing"

	"github.com/amjadjibon/memsh/pkg/shell"
	"github.com/spf13/afero"
)

func TestPaste(t *testing.T) {
	ctx := context.Background()

	t.Run("merges two files with tab delimiter", func(t *testing.T) {
		fs := afero.NewMemMapFs()
		afero.WriteFile(fs, "/a.txt", []byte("1\n2\n3\n"), 0o644)
		afero.WriteFile(fs, "/b.txt", []byte("a\nb\nc\n"), 0o644)
		var buf strings.Builder
		s := NewTestShell(t, &buf, shell.WithFS(fs))
		if err := s.Run(ctx, "paste /a.txt /b.txt"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
		if len(lines) != 3 || lines[0] != "1\ta" || lines[1] != "2\tb" {
			t.Errorf("unexpected output: %q", buf.String())
		}
	})

	t.Run("-d changes delimiter", func(t *testing.T) {
		fs := afero.NewMemMapFs()
		afero.WriteFile(fs, "/a.txt", []byte("x\ny\n"), 0o644)
		afero.WriteFile(fs, "/b.txt", []byte("1\n2\n"), 0o644)
		var buf strings.Builder
		s := NewTestShell(t, &buf, shell.WithFS(fs))
		if err := s.Run(ctx, "paste -d , /a.txt /b.txt"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
		if len(lines) != 2 || lines[0] != "x,1" {
			t.Errorf("expected 'x,1', got %q", buf.String())
		}
	})

	t.Run("-s serial mode", func(t *testing.T) {
		fs := afero.NewMemMapFs()
		afero.WriteFile(fs, "/c.txt", []byte("a\nb\nc\n"), 0o644)
		var buf strings.Builder
		s := NewTestShell(t, &buf, shell.WithFS(fs))
		if err := s.Run(ctx, "paste -s /c.txt"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		out := strings.TrimSpace(buf.String())
		if out != "a\tb\tc" {
			t.Errorf("expected 'a\\tb\\tc', got %q", out)
		}
	})
}

// TestPasteLongLines checks that lines over bufio.Scanner's 64 KiB token
// limit are pasted whole instead of failing or ending early.
func TestPasteLongLines(t *testing.T) {
	long := strings.Repeat("x", 70000)
	for script, want := range map[string]string{
		"paste -s /big":     long + "\n",
		"paste /big /small": long + "\t1\n",
	} {
		t.Run(script, func(t *testing.T) {
			fs := afero.NewMemMapFs()
			_ = afero.WriteFile(fs, "/big", []byte(long+"\n"), 0o644)
			_ = afero.WriteFile(fs, "/small", []byte("1\n"), 0o644)
			var buf strings.Builder
			s := NewTestShell(t, &buf, shell.WithFS(fs))
			if err := s.Run(context.Background(), script); err != nil {
				t.Fatalf("Run: %v", err)
			}
			if buf.String() != want {
				t.Fatalf("output has %d bytes, want %d", buf.Len(), len(want))
			}
		})
	}
}

// Expected outputs are GNU paste's.
func TestPasteOptions(t *testing.T) {
	tests := []struct {
		script string
		want   string
	}{
		{`paste -sd, /a`, "1,2,3\n"},
		{`paste -d,: /a /b /a`, "1,x:1\n2,y:2\n3,:3\n"},
		{`paste - - < /a`, "1\t2\n3\t\n"},
		{`paste -s -d '\0' /a`, "123\n"},
		{`paste /a /nope 2>&1; echo rc=$?`, "paste: /nope: No such file or directory\nrc=1\n"},
	}
	for _, tt := range tests {
		t.Run(tt.script, func(t *testing.T) {
			fs := afero.NewMemMapFs()
			_ = afero.WriteFile(fs, "/a", []byte("1\n2\n3\n"), 0o644)
			_ = afero.WriteFile(fs, "/b", []byte("x\ny\n"), 0o644)
			var buf strings.Builder
			s := NewTestShell(t, &buf, shell.WithFS(fs))
			_ = s.Run(context.Background(), tt.script)
			if got := buf.String(); got != tt.want {
				t.Fatalf("output = %q, want %q", got, tt.want)
			}
		})
	}
}
