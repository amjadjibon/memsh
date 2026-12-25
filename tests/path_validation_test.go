package tests

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/amjadjibon/memsh/pkg/shell"
	"github.com/spf13/afero"
	"mvdan.cc/sh/v3/interp"
)

// A failed lookup must leave both the original file and any name that
// path.Clean would have resolved it to untouched.
func TestInvalidFilePaths(t *testing.T) {
	for _, tc := range []struct {
		script string
		status interp.ExitStatus
	}{
		{"echo replacement > keep/", 1},
		{"echo replacement > missing/child", 1},
		{"echo replacement > missing/../keep", 1},
		{"echo replacement > /w/missing/../keep", 1},
		{"echo replacement >> src/../keep", 1},
		{"echo replacement > keep/.", 1},
		{"echo replacement > new/", 1},
		{"echo replacement > dir", 1},
		{"echo replacement > src/child", 1},
		{"echo replacement > ''", 1},
		{"cat < missing/../keep", 1},
		{"cat < keep/", 1},
		{"ls -d missing/../keep", 2},
		{"ls -d keep/.", 2},
		{"ls src/../keep", 2},
		{"touch keep/", 1},
		{"touch missing/child", 1},
		{"touch src/../keep", 1},
		{"touch -r missing/../src keep", 1},
		{"touch -r '' keep", 1},
		{"touch new/", 1},
		{"touch ''", 1},
		{"cp src keep/", 1},
		{"cp src missing/child", 1},
		{"cp src /w/missing/../keep", 1},
		{"cp src/ keep", 1},
		{"cp missing/../src keep", 1},
		{"cp src new/", 1},
		{"cp src dir/../src", 1},
		{"cp src keep new", 1},
		{"cp -r dir missing/child", 1},
		{"mv src keep/", 1},
		{"mv src missing/child", 1},
		{"mv src src/../keep", 1},
		{"mv src/ keep", 1},
		{"mv missing/../src keep", 1},
		{"mv src new/", 1},
		{"mv src keep new", 1},
		{"mv src /dev/null", 1},
		{"mv src dir/../src", 1},
		{"cp -r dir dir/nested", 1},
		{"mv dir dir/nested", 1},
		{"mv dir keep", 1},
		{"cp -r dir keep", 1},
		{"cp src ''", 1},
		{"mv src ''", 1},
		{"touch -c keep/", 1},
	} {
		t.Run(tc.script, func(t *testing.T) {
			fs := afero.NewMemMapFs()
			if err := fs.MkdirAll("/w/dir", 0o755); err != nil {
				t.Fatal(err)
			}
			stamp := time.Unix(123, 0)
			for _, name := range []string{"src", "keep"} {
				if err := afero.WriteFile(fs, "/w/"+name, []byte(name), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := fs.Chtimes("/w/"+name, stamp, stamp); err != nil {
					t.Fatal(err)
				}
			}
			var buf strings.Builder
			s := NewTestShell(t, &buf, shell.WithFS(fs))
			defer s.Close()
			err := s.Run(t.Context(), "cd /w; "+tc.script)
			var code interp.ExitStatus
			if !errors.As(err, &code) || code != tc.status || buf.Len() == 0 {
				t.Errorf("error=%v, output=%q, want status %d with diagnostic", err, buf.String(), tc.status)
			}
			for _, name := range []string{"src", "keep"} {
				fi, err := fs.Stat("/w/" + name)
				if err != nil || !fi.ModTime().Equal(stamp) {
					t.Errorf("%s removed or modified: %v", name, err)
				}
				got, err := afero.ReadFile(fs, "/w/"+name)
				if err != nil || string(got) != name {
					t.Errorf("%s content=%q error=%v", name, got, err)
				}
			}
			for _, name := range []string{"/w/new", "/w/missing", "/w/src/child", "/w/dir/nested", "/dev/null"} {
				if exists, err := afero.Exists(fs, name); err != nil || exists {
					t.Errorf("unexpected path %s: exists=%v err=%v", name, exists, err)
				}
			}
		})
	}
}

func TestValidFilePaths(t *testing.T) {
	var buf strings.Builder
	s := NewTestShell(t, &buf)
	defer s.Close()
	script := `set -e
mkdir -p /w/dir
cd /w
echo original > dir//../keep
(cd dir && echo appended >> ../keep)
cp ./dir/../keep dir/
mv dir/keep dir/../moved
cat < ./moved
touch -c missing/child
touch -r moved dir/new
ls -d dir/ dir/./new
cp -r dir/ copy/
mv copy/ renamed/
ls renamed
touch /dev/null /dev
echo discard > /dev/null
echo device > /dev/file
cat /dev/file
cp <(echo pipe) frompipe
cat frompipe`
	if err := s.Run(t.Context(), script); err != nil {
		t.Fatalf("%v: %s", err, buf.String())
	}
	if got, want := buf.String(), "original\nappended\ndir/\ndir/./new\nnew\ndevice\npipe\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestRedirectPathErrors(t *testing.T) {
	var buf strings.Builder
	s := NewTestShell(t, &buf)
	defer s.Close()
	script := `echo original > keep
echo skipped > missing/child || echo failed=$?
echo skipped 2>> keep/ || echo failed=$?
echo skipped &> missing/../keep || echo failed=$?
cat keep
set -e
echo skipped > keep/
echo unreachable`
	err := s.Run(t.Context(), script)
	var status interp.ExitStatus
	if !errors.As(err, &status) || status != 1 {
		t.Fatalf("got %v, want status 1", err)
	}
	got := buf.String()
	if strings.Count(got, "failed=1\n") != 3 || !strings.Contains(got, "original\n") || strings.Contains(got, "skipped") || strings.Contains(got, "unreachable") {
		t.Fatalf("unexpected redirect behavior: %q", got)
	}
}

func TestTransferConflicts(t *testing.T) {
	for _, cmd := range []string{"cp -r src dest", "mv src dest"} {
		t.Run(cmd, func(t *testing.T) {
			var buf strings.Builder
			s := NewTestShell(t, &buf)
			defer s.Close()
			setup := `mkdir -p src/sub dest/src
echo original > dest/src/sub
echo source > src/sub/file
`
			if err := s.Run(t.Context(), setup+cmd+` 2>/dev/null || echo failed=$?
cat dest/src/sub src/sub/file`); err != nil {
				t.Fatal(err)
			}
			if got := buf.String(); got != "failed=1\noriginal\nsource\n" {
				t.Fatalf("output = %q", got)
			}
		})
	}
}
