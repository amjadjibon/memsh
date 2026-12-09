package native_test

import (
	"context"
	"strings"
	"testing"

	"github.com/spf13/afero"

	"github.com/amjadjibon/memsh/pkg/shell"
	"github.com/amjadjibon/memsh/tests"
)

// The plugin is reached both directly (the shell routes the printf builtin
// to it) and dynamically through commands such as xargs.

func TestPrintfPluginViaXargs(t *testing.T) {
	ctx := context.Background()
	var buf strings.Builder
	s := tests.NewTestShell(t, &buf, shell.WithFS(afero.NewMemMapFs()))
	if err := s.Run(ctx, `echo world | xargs printf "hello %s\n"`); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := strings.TrimSpace(buf.String()); got != "hello world" {
		t.Fatalf("output = %q, want hello world", got)
	}
}

func TestPrintfPluginViaXargsNoArgs(t *testing.T) {
	ctx := context.Background()
	var buf strings.Builder
	s := tests.NewTestShell(t, &buf, shell.WithFS(afero.NewMemMapFs()))
	if err := s.Run(ctx, `echo x | xargs printf`); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}
