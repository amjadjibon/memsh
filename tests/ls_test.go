package tests

import (
	"context"
	"strings"
	"testing"

	"github.com/amjadjibon/memsh/pkg/shell"
	"github.com/spf13/afero"
)

// ls prints the files named as operands as given (not their base names),
// sorted and before any directory; it heads each directory with its name
// when there is more than one operand or -R, and -R with no operand starts
// from "." as GNU ls does. The expected output is GNU ls 9 run on the same
// tree (LC_ALL=C), with the absolute path rewritten.
func TestLsOperands(t *testing.T) {
	var buf strings.Builder
	s := NewTestShell(t, &buf, shell.WithFS(afero.NewMemMapFs()))
	script := `mkdir /w; cd /w
mkdir -p a/b a/c/d e; echo x > a/b/f; echo y > a/z; echo q > top; : > a/.hid
echo "== file abs"; ls /w/a/b/f
echo "== file rel"; ls a/b/f ./top
echo "== files sorted, then dirs"; ls top a/z e a 2>&1
echo "== one dir"; ls a
echo "== missing + dir"; ls nope a 2>&1
echo "== missing + file"; ls nope top 2>&1
echo "== two dirs"; ls a/c e
echo "== R default"; (cd a && ls -R)
echo "== R operand"; ls -R a/c
echo "== R two"; ls -R a/c e
echo "== trailing slash"; ls a/ ; ls -R a/c/
echo "== glob"; ls a/*`
	_ = s.Run(context.Background(), script)
	want := `== file abs
/w/a/b/f
== file rel
./top
a/b/f
== files sorted, then dirs
a/z
top

a:
b
c
z

e:
== one dir
b
c
z
== missing + dir
ls: cannot access 'nope': No such file or directory
a:
b
c
z
== missing + file
ls: cannot access 'nope': No such file or directory
top
== two dirs
a/c:
d

e:
== R default
.:
b
c
z

./b:
f

./c:
d

./c/d:
== R operand
a/c:
d

a/c/d:
== R two
a/c:
d

a/c/d:

e:
== trailing slash
b
c
z
a/c/:
d

a/c/d:
== glob
a/z

a/b:
f

a/c:
d
`
	if got := buf.String(); got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
}

// ls -d lists directories by the name they were given instead of their
// contents, so "ls -d */" names the subdirectories. Expected output is GNU
// ls 9 on the same tree.
func TestLsDirectoryFlag(t *testing.T) {
	var buf strings.Builder
	s := NewTestShell(t, &buf, shell.WithFS(afero.NewMemMapFs()))
	script := `mkdir /w; cd /w; mkdir -p a/b c; touch f a/x
ls -d; ls -d a c f; ls -d */; ls -dR a
ls -d nope a 2>&1; echo rc=$?
ls --directory /dev/null
ls -ld a | cut -c1`
	_ = s.Run(context.Background(), script)
	want := ".\na\nc\nf\na/\nc/\na\nls: cannot access 'nope': No such file or directory\na\nrc=2\n/dev/null\nd\n"
	if got := buf.String(); got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
}

func TestLsInvalidOperands(t *testing.T) {
	var buf strings.Builder
	s := NewTestShell(t, &buf)
	defer s.Close()
	if err := s.Run(t.Context(), `touch f; mkdir d; ls -d f/ "" d/; echo $?; ls f//; echo $?`); err != nil {
		t.Fatal(err)
	}
	want := `ls: cannot access 'f/': Not a directory
ls: cannot access '': No such file or directory
d/
2
ls: cannot access 'f//': Not a directory
2
`
	if got := buf.String(); got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
}
