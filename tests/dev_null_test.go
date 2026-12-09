package tests

import (
	"context"
	"strings"
	"testing"

	"github.com/amjadjibon/memsh/pkg/shell"
	"github.com/spf13/afero"
)

// Redirects to /dev/null discard output instead of writing a file into the
// virtual FS, and reading it yields nothing.
func TestDevNullRedirect(t *testing.T) {
	fs := afero.NewMemMapFs()
	var buf strings.Builder
	s := NewTestShell(t, &buf, shell.WithFS(fs))
	defer s.Close()

	script := `echo a > /dev/null
echo b >> /dev/null
cat /nope 2>/dev/null
wc -c < /dev/null`
	_ = s.Run(context.Background(), script)
	if got := strings.TrimSpace(buf.String()); got != "0" {
		t.Fatalf("output = %q, want 0", got)
	}
	if ok, _ := afero.Exists(fs, "/dev/null"); ok {
		t.Fatal("redirect created /dev/null in the virtual FS")
	}
}
