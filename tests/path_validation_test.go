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
		{"rm keep/", 1},
		{"rm missing/../keep", 1},
		{"rm /w/src/../keep", 1},
		{"rm -r dir/.", 1},
		{"rm -rf dir/..//", 1},
		{"rm -r ''", 1},
		{"rm -d /w", 1},
		{"rm -rf ///", 1},
		{"rm -r /dev", 1},
		{"rm -f /dev/null", 1},
		{"rmdir dir/.", 1},
		{"rmdir missing/../dir", 1},
		{"rmdir keep/../dir", 1},
		{"echo new | tee keep/", 1},
		{"echo new | tee missing/child", 1},
		{"echo new | tee -a src/../keep", 1},
		{"echo new | tee -a new/", 1},
		{"echo new | tee dir", 1},
		{"echo new | tee ''", 1},
		{"sed -i 's/keep/new/' missing/../keep", 2},
		{"sed -i.bak 's/keep/new/' keep/", 2},
		{"sed --in-place 's/keep/new/' src/../keep", 2},
		{"sed -i 's/keep/new/' ''", 2},
		{"sed -i 's/keep/new/' /dev/null", 2},
		{"sed -i'*/' 's/keep/new/' keep", 1},
		{"sed -i'missing/../keep' 's/src/new/' src", 1},
		{"sed -i'missing/*' 's/keep/new/' keep", 1},
		{"sed -i 'w missing/../keep' src", 1},
		{"sed -i 's/src/new/w keep/' src", 1},
		{"sed -i 'W dir' src", 1},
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
			var buf, stderr strings.Builder
			s := NewTestShell(t, &buf, shell.WithFS(fs), shell.WithStdIO(strings.NewReader(""), &buf, &stderr))
			defer s.Close()
			err := s.Run(t.Context(), "cd /w; "+tc.script)
			var code interp.ExitStatus
			if !errors.As(err, &code) || code != tc.status || stderr.Len() == 0 {
				t.Errorf("error=%v, stderr=%q, want status %d with diagnostic", err, stderr.String(), tc.status)
			}
			for _, name := range []string{"/", "/w", "/w/dir"} {
				if info, err := fs.Stat(name); err != nil || !info.IsDir() {
					t.Errorf("directory %s removed or replaced: %v", name, err)
				}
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
			for _, name := range []string{"/w/new", "/w/missing", "/w/src/child", "/w/dir/nested", "/dev/null", "/w/keep.bak", "/w/srcmissing"} {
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

func TestRemovalPaths(t *testing.T) {
	var buf strings.Builder
	s := NewTestShell(t, &buf)
	defer s.Close()
	script := `set -e
mkdir -p work/dir work/empty
cd work
echo old > keep
rm -f missing/../keep keep/ keep/../keep
cat keep
echo nested > dir/file
rm dir//../dir/file
rmdir dir/
rm -d empty/
mkdir -p tree/sub
echo data > tree/sub/file
rm -r tree/
ls`
	if err := s.Run(t.Context(), script); err != nil || buf.String() != "old\nkeep\n" {
		t.Fatalf("error=%v output=%q", err, buf.String())
	}
}

func TestTeeMixedPaths(t *testing.T) {
	var out, stderr strings.Builder
	s := NewTestShell(t, &out, shell.WithStdIO(strings.NewReader(""), &out, &stderr))
	defer s.Close()
	script := `mkdir dir
echo old > keep
echo one | tee first keep/ missing/child dir/../second /dev/null
echo status=$?
echo two | tee -a missing/../keep first second
echo status=$?
cat keep first second`
	if err := s.Run(t.Context(), script); err != nil {
		t.Fatal(err)
	}
	if want := "one\nstatus=1\ntwo\nstatus=1\nold\none\ntwo\none\ntwo\n"; out.String() != want {
		t.Errorf("stdout=%q, want %q", out.String(), want)
	}
	for _, name := range []string{"keep/", "missing/child", "missing/../keep"} {
		if !strings.Contains(stderr.String(), "tee: "+name+":") {
			t.Errorf("missing diagnostic for %q in %q", name, stderr.String())
		}
	}
}

func TestSedInPlacePaths(t *testing.T) {
	var buf strings.Builder
	s := NewTestShell(t, &buf)
	defer s.Close()
	script := `set -e
mkdir -p work/dir
cd work
echo old > file
sed -i.bak 's/old/new/' dir/../file
cat file file.bak
echo old > ./-
sed -i 's/old/literal/' -
cat ./-
sed -i 's/new/done/' missing/../file file 2>/dev/null || echo status=$?
cat file
mkdir -p backups/dir
echo before > dir/data
echo 's/before/after/' > script
sed -i -f missing/../script dir/data 2>/dev/null || echo status=$?
sed -i'backups/*' -f script -e 'r missing/../file' -e 'R file/../script' dir/data
cat backups/dir/data dir/data`
	if err := s.Run(t.Context(), script); err != nil || buf.String() != "new\nold\nliteral\nstatus=2\ndone\nstatus=1\nbefore\nafter\n" {
		t.Fatalf("error=%v output=%q", err, buf.String())
	}
}
