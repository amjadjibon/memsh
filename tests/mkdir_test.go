package tests

import (
	"context"
	"strings"
	"testing"

	"github.com/amjadjibon/memsh/pkg/shell"
	"github.com/spf13/afero"
)

// mkdir without -p needs an existing parent and a free name; -p accepts
// existing directories but not a file in the way. Errors and -v name the
// operand (or, with -p, the component) as GNU mkdir does, and each failed
// operand is reported while the rest are still made. The expected output
// is GNU mkdir 9 on the same tree (LC_ALL=C).
func TestMkdirErrors(t *testing.T) {
	fs := afero.NewMemMapFs()
	var buf strings.Builder
	s := NewTestShell(t, &buf, shell.WithFS(fs))
	script := `mkdir /w; cd /w; touch f; mkdir x
mkdir a/b/c; echo rc=$?
mkdir x; echo rc=$?
mkdir f; echo rc=$?
mkdir f/y; echo rc=$?
mkdir -p f; echo rc=$?
mkdir -p f/y/z; echo rc=$?
mkdir -p x; echo rc=$?
mkdir -pv a/b/c x/d; echo rc=$?
mkdir -v n1 x n2; echo rc=$?
mkdir n3/; echo rc=$?
mkdir -m 700 m; ls -ld m | cut -c1-10
mkdir -p -m 700 p1/p2; ls -ld p1 p1/p2 | cut -c1-10
mkdir -pv ./q//r/; echo rc=$?
mkdir -p .; echo rc=$?
mkdir .; echo rc=$?
mkdir -p ../w/s; echo rc=$?`
	_ = s.Run(context.Background(), script)
	want := `mkdir: cannot create directory 'a/b/c': No such file or directory
rc=1
mkdir: cannot create directory 'x': File exists
rc=1
mkdir: cannot create directory 'f': File exists
rc=1
mkdir: cannot create directory 'f/y': Not a directory
rc=1
mkdir: cannot create directory 'f': File exists
rc=1
mkdir: cannot create directory 'f': Not a directory
rc=1
rc=0
mkdir: created directory 'a'
mkdir: created directory 'a/b'
mkdir: created directory 'a/b/c'
mkdir: created directory 'x/d'
rc=0
mkdir: created directory 'n1'
mkdir: cannot create directory 'x': File exists
mkdir: created directory 'n2'
rc=1
rc=0
drwx------
drwxr-xr-x
drwx------
mkdir: created directory './q'
mkdir: created directory './q//r/'
rc=0
rc=0
mkdir: cannot create directory '.': File exists
rc=1
rc=0
`
	if got := buf.String(); got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
	if ok, _ := afero.IsDir(fs, "/w/f"); ok {
		t.Fatal("mkdir replaced the file /w/f")
	}
}
