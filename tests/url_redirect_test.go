package tests

import (
	"context"
	"strings"
	"testing"

	"github.com/amjadjibon/memsh/pkg/shell"
	"github.com/spf13/afero"
)

// A refused URL in a redirect or source is a failed command with status 1,
// as for a missing file, rather than an error that halts the whole script.
func TestRefusedURLOpenIsCommandError(t *testing.T) {
	var buf strings.Builder
	s := NewTestShell(t, &buf, shell.WithFS(afero.NewMemMapFs()))
	defer s.Close()
	err := s.Run(context.Background(), `cat 2>/dev/null < http://10.20.30.40/x; echo rc=$?; source http://10.20.30.40/x 2>/dev/null; echo rc=$?`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if got := buf.String(); got != "rc=1\nrc=1\n" {
		t.Fatalf("output = %q, want both to fail with status 1", got)
	}
}
