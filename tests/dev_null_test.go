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

// /dev is a directory holding null, merged with anything a script wrote
// under /dev in the virtual FS, so ls, globs and cd see it.
func TestDevDirectory(t *testing.T) {
	fs := afero.NewMemMapFs()
	var buf strings.Builder
	s := NewTestShell(t, &buf, shell.WithFS(fs))
	defer s.Close()

	script := `ls /dev; echo /dev/*
[ -d /dev ] && echo dir=ok
cd /dev && pwd && ls; cd /
echo x > /dev/foo; ls /dev; cat /dev/foo
ls -l /dev | cut -c1-10
cat /dev 2>&1; echo cat=$?
echo y > /dev; echo redirect=$?`
	_ = s.Run(context.Background(), script)
	want := "null\n/dev/null\ndir=ok\n/dev\nnull\nfoo\nnull\nx\n-rw-r--r--\ncrw-rw-rw-\ncat: /dev: Is a directory\ncat=1\nopen /dev: is a directory\nredirect=1\n"
	if got := buf.String(); got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
	if ok, _ := afero.Exists(fs, "/dev/null"); ok {
		t.Fatal("listing /dev created /dev/null in the virtual FS")
	}
}

func TestDevRootEnumeration(t *testing.T) {
	fs := afero.NewMemMapFs()
	var buf strings.Builder
	s := NewTestShell(t, &buf, shell.WithFS(fs))
	defer s.Close()
	for _, extra := range []string{"", "test\n"} {
		if extra != "" {
			if err := afero.WriteFile(fs, "/dev/test", nil, 0644); err != nil {
				t.Fatal(err)
			}
		}
		buf.Reset()
		if err := s.Run(t.Context(), `ls /; echo /*; echo /*/; ls -R /`); err != nil {
			t.Fatal(err)
		}
		want := "dev\n/dev\n/dev/\n/:\ndev\n\n/dev:\nnull\n" + extra
		if got := buf.String(); got != want {
			t.Fatalf("output = %q, want %q", got, want)
		}
		if extra == "" {
			if ok, err := afero.Exists(fs, "/dev"); ok || err != nil {
				t.Fatalf("listing materialized /dev: exists=%v err=%v", ok, err)
			}
		}
	}
}
