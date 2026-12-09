package tests

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amjadjibon/memsh/pkg/shell"
	"github.com/spf13/afero"
)

// Commands can read "<(cmd)" and write ">(cmd)" paths, which the interpreter
// creates as FIFOs on the host rather than in the virtual FS.
func TestProcessSubstitution(t *testing.T) {
	tests := []struct {
		name   string
		script string
		want   string
	}{
		{"cat", `cat <(echo hi)`, "hi"},
		{"diff", `diff <(echo a) <(echo a) && echo same`, "same"},
		{"paste", `paste <(seq 2) <(seq 3 4)`, "1\t3\n2\t4"},
		{"sort", `sort -n <(printf '3\n1\n2\n')`, "1\n2\n3"},
		{"grep", `grep -c x <(printf 'x\ny\nx\n')`, "2"},
		{"while-read", `while read l; do echo "got $l"; done < <(echo x)`, "got x"},
		{"write", `echo out > >(cat); wait`, "out"},
		{"two inputs", `cat <(echo a) <(echo b)`, "a\nb"},
		{"in and out", `sort <(printf 'b\na\n') > >(tr a-z A-Z); wait`, "A\nB"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf strings.Builder
			s := NewTestShell(t, &buf, shell.WithFS(afero.NewMemMapFs()))
			defer s.Close()
			if err := s.Run(context.Background(), tt.script); err != nil {
				t.Fatalf("run: %v\noutput: %s", err, buf.String())
			}
			if got := strings.TrimSpace(buf.String()); got != tt.want {
				t.Fatalf("output = %q, want %q", got, tt.want)
			}
		})
	}
}

// Process substitutions are in-memory pipes named /dev/fd/N: nothing is
// created in the host's temp dir, and a host file is not reachable through a
// FIFO-like name.
func TestProcessSubstitutionStaysInMemory(t *testing.T) {
	dir := RealTmpDir(t)
	host := filepath.Join(dir, "sh-interp-deadbeef")
	if err := os.WriteFile(host, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var buf strings.Builder
	s := NewTestShell(t, &buf, shell.WithFS(afero.NewMemMapFs()), shell.WithEnv(map[string]string{"TMPDIR": dir}))
	defer s.Close()
	_ = s.Run(context.Background(), `echo <(true); cat `+host+` <(echo ok) 2>/dev/null`)
	if got := buf.String(); got != "/dev/fd/63\nok\n" {
		t.Fatalf("output = %q, want the pipe path and its data only", got)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("temp dir has %d entries, want only the planted file", len(entries))
	}
}

// A substitution nobody reads, or one whose reader stops early, must not
// leave the script blocked.
func TestProcessSubstitutionDoesNotBlock(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var buf strings.Builder
	s := NewTestShell(t, &buf, shell.WithFS(afero.NewMemMapFs()))
	defer s.Close()
	if err := s.Run(ctx, `true <(yes); head -1 <(yes); echo done`); err != nil {
		t.Fatalf("run: %v", err)
	}
	if got := buf.String(); got != "y\ndone\n" {
		t.Fatalf("output = %q, want y and done", got)
	}
}
