package native_test

import (
	"context"
	"strings"
	"testing"

	"github.com/spf13/afero"

	"github.com/amjadjibon/memsh/pkg/shell"
	"github.com/amjadjibon/memsh/tests"
)

func TestXargsRunsCommandWithStdinItems(t *testing.T) {
	ctx := context.Background()
	var buf strings.Builder
	s := tests.NewTestShell(t, &buf, shell.WithFS(afero.NewMemMapFs()))
	if err := s.Run(ctx, `printf 'a b\nc\n' | xargs echo`); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := strings.TrimSpace(buf.String()); got != "a b c" {
		t.Fatalf("output = %q, want a b c", got)
	}
}

// As in GNU xargs, empty input still runs the command once unless -r.
func TestXargsEmptyStdinRunsOnceUnlessR(t *testing.T) {
	ctx := context.Background()
	var buf strings.Builder
	s := tests.NewTestShell(t, &buf, shell.WithFS(afero.NewMemMapFs()))
	if err := s.Run(ctx, `printf '' | xargs echo; printf '' | xargs -r echo never`); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := buf.String(); got != "\n" {
		t.Fatalf("output = %q, want one empty line", got)
	}
}

// With no command, xargs runs echo.
func TestXargsDefaultsToEcho(t *testing.T) {
	ctx := context.Background()
	var buf strings.Builder
	s := tests.NewTestShell(t, &buf, shell.WithFS(afero.NewMemMapFs()))
	if err := s.Run(ctx, `echo a b | xargs`); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := buf.String(); got != "a b\n" {
		t.Fatalf("output = %q, want a b", got)
	}
}

func TestXargsUnknownCommand(t *testing.T) {
	ctx := context.Background()
	var buf strings.Builder
	s := tests.NewTestShell(t, &buf, shell.WithFS(afero.NewMemMapFs()))
	if err := s.Run(ctx, `echo x | xargs nosuchcmd`); err == nil {
		t.Fatal("expected error for unknown command")
	}
}
