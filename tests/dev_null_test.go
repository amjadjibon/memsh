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

// Commands that open /dev/null themselves, through sc.FS, see the same
// device as redirects: it reads empty, swallows writes without creating a
// file, and test and stat report a character device.
func TestDevNullForCommands(t *testing.T) {
	fs := afero.NewMemMapFs()
	var buf strings.Builder
	s := NewTestShell(t, &buf, shell.WithFS(fs))
	defer s.Close()

	script := `echo kept | tee /dev/null
cat /dev/null; echo cat=$?
cp /dev/null /empty; wc -c < /empty
cat /dev/../dev/null; echo rel=$?
[ -e /dev/null ] && [ -c /dev/null ] && [ -w /dev/null ] && echo test=ok
stat -c '%A %F %f' /dev/null
ls -l /dev/null | cut -c1-10`
	_ = s.Run(context.Background(), script)
	want := "kept\ncat=0\n0\nrel=0\ntest=ok\ncrw-rw-rw- character special file 21b6\ncrw-rw-rw-\n"
	if got := buf.String(); got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
	if ok, _ := afero.Exists(fs, "/dev/null"); ok {
		t.Fatal("a command created /dev/null in the virtual FS")
	}
}
