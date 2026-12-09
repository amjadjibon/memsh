package tests

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

// Only the FIFOs a command was handed are reachable: a regular host file with
// the interpreter's FIFO prefix stays invisible.
func TestProcessSubstitutionNoHostAccess(t *testing.T) {
	dir := RealTmpDir(t)
	host := filepath.Join(dir, "sh-interp-deadbeef")
	if err := os.WriteFile(host, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var buf strings.Builder
	s := NewTestShell(t, &buf, shell.WithFS(afero.NewMemMapFs()), shell.WithEnv(map[string]string{"TMPDIR": dir}))
	defer s.Close()
	_ = s.Run(context.Background(), `cat `+host+` <(echo ok)`)
	out := buf.String()
	if strings.Contains(out, "secret") {
		t.Fatalf("host file was readable: %q", out)
	}
	if !strings.Contains(out, "ok") {
		t.Fatalf("process substitution not read: %q", out)
	}
}
