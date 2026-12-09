package native_test

import (
	"context"
	"strings"
	"testing"

	"github.com/spf13/afero"

	"github.com/amjadjibon/memsh/pkg/shell"
	"github.com/amjadjibon/memsh/tests"
)

// A literal "echo" is routed to EchoPlugin by the shell's call handler; xargs
// reaches it through the exec handler instead.

func TestEchoPluginViaXargsCombinedFlags(t *testing.T) {
	ctx := context.Background()
	var buf strings.Builder
	s := tests.NewTestShell(t, &buf, shell.WithFS(afero.NewMemMapFs()))
	if err := s.Run(ctx, `echo hi | xargs echo -ne`); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := buf.String(); got != "hi" {
		t.Fatalf("output = %q, want hi (no newline, no literal -ne)", got)
	}
}

func TestEchoPluginViaXargsPlainArgs(t *testing.T) {
	ctx := context.Background()
	var buf strings.Builder
	s := tests.NewTestShell(t, &buf, shell.WithFS(afero.NewMemMapFs()))
	if err := s.Run(ctx, `echo one two | xargs echo`); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := strings.TrimSpace(buf.String()); got != "one two" {
		t.Fatalf("output = %q, want one two", got)
	}
}
