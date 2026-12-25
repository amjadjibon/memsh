package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/amjadjibon/memsh/pkg/shell"
	"github.com/spf13/afero"
)

func newQuota(t *testing.T, l Limits, seed map[string]string) *QuotaFs {
	t.Helper()
	base := afero.NewMemMapFs()
	for p, c := range seed {
		if err := afero.WriteFile(base, p, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fs, err := l.WrapFS(base)
	if err != nil {
		t.Fatal(err)
	}
	q, ok := fs.(*QuotaFs)
	if !ok {
		t.Fatalf("WrapFS returned %T, want *QuotaFs", fs)
	}
	return q
}

func TestWrapFSWithoutLimitsIsPassthrough(t *testing.T) {
	base := afero.NewMemMapFs()
	fs, err := Limits{}.WrapFS(base)
	if err != nil || fs != base {
		t.Fatalf("WrapFS() = %v, %v; want base fs unchanged", fs, err)
	}
}

func TestQuotaFsRejectsWritePastByteLimit(t *testing.T) {
	entries := entryCost("/a") + entryCost("/b")
	q := newQuota(t, Limits{MaxBytes: entries + 10}, map[string]string{"/a": "1234"})

	f, err := q.Create("/b")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte("123456")); err != nil {
		t.Fatalf("write within limit: %v", err)
	}
	if _, err := f.Write([]byte("x")); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("write past limit err = %v, want ErrQuotaExceeded", err)
	}
	_ = f.Close()
	if _, b := q.Usage(); b != entries+10 {
		t.Fatalf("usage = %d bytes, want %d", b, entries+10)
	}
	// Overwriting existing bytes does not grow the file.
	if err := afero.WriteFile(q, "/a", []byte("abcd"), 0o644); err != nil {
		t.Fatalf("same-size overwrite: %v", err)
	}
}

func TestQuotaFsAppendAndTruncate(t *testing.T) {
	entry := entryCost("/log")
	q := newQuota(t, Limits{MaxBytes: entry + 8}, map[string]string{"/log": "1234"})

	f, err := q.OpenFile("/log", os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("5678"); err != nil {
		t.Fatalf("append to limit: %v", err)
	}
	if _, err := f.WriteString("9"); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("append past limit err = %v", err)
	}
	if err := f.Truncate(2); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if _, b := q.Usage(); b != entry+2 {
		t.Fatalf("usage after truncate = %d, want %d", b, entry+2)
	}
	// O_TRUNC on open refunds the old size.
	if err := afero.WriteFile(q, "/log", []byte("abcdefgh"), 0o644); err != nil {
		t.Fatalf("rewrite to limit: %v", err)
	}
}

func TestQuotaFsFileLimitAndRefunds(t *testing.T) {
	q := newQuota(t, Limits{MaxFiles: 2}, map[string]string{"/a": "x"})

	if err := afero.WriteFile(q, "/b", []byte("y"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := afero.WriteFile(q, "/c", nil, 0o644); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("third file err = %v, want ErrQuotaExceeded", err)
	}
	if ok, _ := afero.Exists(q, "/c"); ok {
		t.Fatal("rejected file was created")
	}
	if err := q.Remove("/b"); err != nil {
		t.Fatal(err)
	}
	if err := afero.WriteFile(q, "/c", nil, 0o644); err != nil {
		t.Fatalf("create after remove: %v", err)
	}
	// Renaming over an existing file frees the destination.
	if err := q.Rename("/c", "/a"); err != nil {
		t.Fatal(err)
	}
	if files, _ := q.Usage(); files != 1 {
		t.Fatalf("files after rename-over = %d, want 1", files)
	}
	// Directories count as files, including parents created implicitly.
	if err := q.MkdirAll("/d/e", 0o755); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("MkdirAll past file limit err = %v, want ErrQuotaExceeded", err)
	}
	if err := afero.WriteFile(q, "/d/f", nil, 0o644); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("file in missing dir err = %v, want ErrQuotaExceeded", err)
	}
	if ok, _ := afero.DirExists(q, "/d"); ok {
		t.Fatal("rejected directory was created")
	}
	if err := q.Mkdir("/d", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := q.RemoveAll("/d"); err != nil {
		t.Fatal(err)
	}
	if files, _ := q.Usage(); files != 1 {
		t.Fatalf("files after RemoveAll = %d, want 1", files)
	}
}

func TestQuotaFsChargesNamesAndDirectories(t *testing.T) {
	q := newQuota(t, Limits{MaxBytes: 1 << 20}, nil)
	long := strings.Repeat("n", 64<<10)
	var err error
	for i := 0; i < 100 && err == nil; i++ {
		if i%2 == 0 {
			err = q.Mkdir(fmt.Sprintf("/%s%d", long, i), 0o755)
		} else {
			err = afero.WriteFile(q, fmt.Sprintf("/%s%d", long, i), nil, 0o644)
		}
	}
	if !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("long empty names err = %v, want ErrQuotaExceeded", err)
	}
	if _, b := q.Usage(); b > 1<<20 {
		t.Fatalf("usage %d bytes exceeds the limit", b)
	}
}

// TestQuotaFsUsageMatchesFilesystem checks that incremental accounting
// agrees with a fresh measurement after creates, renames and removals.
func TestQuotaFsUsageMatchesFilesystem(t *testing.T) {
	base := afero.NewMemMapFs()
	fs, err := Limits{MaxBytes: 1 << 20}.WrapFS(base)
	if err != nil {
		t.Fatal(err)
	}
	q := fs.(*QuotaFs)
	check := func(step string) {
		t.Helper()
		files, bytes := q.Usage()
		wantFiles, wantBytes, err := fsUsage(base)
		if err != nil {
			t.Fatal(err)
		}
		if files != wantFiles || bytes != wantBytes {
			t.Fatalf("%s: usage = %d files %d bytes, filesystem has %d files %d bytes",
				step, files, bytes, wantFiles, wantBytes)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(q.MkdirAll("/a/b/c", 0o755))
	check("mkdir -p")
	must(afero.WriteFile(q, "/a/b/c/file", []byte("hello"), 0o644))
	must(afero.WriteFile(q, "/x/y/implicit", []byte("hi"), 0o644))
	check("create")
	must(q.Rename("/a", "/a-much-longer-name"))
	check("rename dir longer")
	must(q.Rename("/a-much-longer-name/b", "/s"))
	check("rename dir shorter")
	must(afero.WriteFile(q, "/t", []byte("old"), 0o644))
	must(q.Rename("/x/y/implicit", "/t"))
	check("rename over file")
	must(q.Remove("/t"))
	must(q.RemoveAll("/s"))
	check("remove")
	must(q.RemoveAll("/x"))
	must(q.Remove("/a-much-longer-name"))
	check("remove tree")
	if files, _ := q.Usage(); files != 0 {
		t.Fatalf("files after removing everything = %d, want 0", files)
	}
}

func TestLimitedBuffer(t *testing.T) {
	b := NewLimitedBuffer(5)
	if n, err := b.Write([]byte("abc")); n != 3 || err != nil {
		t.Fatalf("Write = %d, %v", n, err)
	}
	if n, err := b.Write([]byte("defg")); n != 2 || err == nil {
		t.Fatalf("Write past cap = %d, %v; want 2, error", n, err)
	}
	if got := b.String(); !strings.HasPrefix(got, "abcde") || !strings.Contains(got, "truncated") {
		t.Fatalf("String() = %q", got)
	}
	b.Reset()
	if b.String() != "" {
		t.Fatal("Reset did not clear")
	}
}

// A write the quota refuses fails the command, whether the command reports
// write errors itself (cat) or ignores them (seq, the echo builtin).
func TestQuotaRefusedRedirectFailsCommand(t *testing.T) {
	base := afero.NewMemMapFs()
	fs, err := Limits{MaxBytes: entryCost("/out") + 3}.WrapFS(base)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	s, err := shell.New(shell.WithFS(fs), shell.WithStdIO(strings.NewReader(""), &out, &out),
		shell.WithWASMEnabled(false), shell.WithInheritEnv(false))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	script := `echo hello > /out; echo "rc=$?" >&2
seq 1 100 > /out; echo "rc=$?" >&2
{ echo a; echo bcd; } > /out; echo "rc=$?" >&2
awk 'BEGIN { print "hello" > "/out" }'; echo "rc=$?" >&2
echo ok > /out; echo "rc=$?" >&2`
	if err := s.Run(context.Background(), script); err != nil {
		t.Fatalf("Run: %v", err)
	}
	var rcs []string
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.HasPrefix(line, "rc=") {
			rcs = append(rcs, line)
		}
	}
	if got := strings.Join(rcs, " "); got != "rc=1 rc=1 rc=1 rc=1 rc=0" {
		t.Fatalf("statuses = %q, want rc=1 rc=1 rc=1 rc=1 rc=0\n%s", got, out.String())
	}
	if !strings.Contains(out.String(), "awk: write /out: "+ErrQuotaExceeded.Error()) {
		t.Fatalf("missing awk write error in %q", out.String())
	}
	if !strings.Contains(out.String(), "echo: write /out: "+ErrQuotaExceeded.Error()) {
		t.Fatalf("missing echo write error in %q", out.String())
	}
}

func TestQuotaRefusedBuiltinOutput(t *testing.T) {
	for _, tc := range []struct{ name, cmd string }{
		{"alias", "alias"},
		{"declare", "declare -p word"},
		{"set", "set -o"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := afero.NewMemMapFs()
			fs, err := (Limits{MaxBytes: entryCost("/out") + 3}).WrapFS(base)
			if err != nil {
				t.Fatal(err)
			}
			var out, diag strings.Builder
			s, err := shell.New(shell.WithFS(fs), shell.WithStdIO(strings.NewReader(""), &out, &diag), shell.WithWASMEnabled(false), shell.WithInheritEnv(false))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			script := "alias example='echo hello'; declare word=abcdefghijk; " + tc.cmd + " > /out || echo rc=$?; echo ok > /out; cat /out"
			if err := s.Run(t.Context(), script); err != nil {
				t.Fatal(err)
			}
			if got := out.String(); got != "rc=1\nok\n" {
				t.Fatalf("stdout = %q", got)
			}
			want := tc.name + ": write /out: " + ErrQuotaExceeded.Error()
			if got := diag.String(); !strings.HasPrefix(got, want) || strings.Count(got, "\n") != 1 {
				t.Fatalf("stderr = %q, want one %q error", got, want)
			}
			if err := s.Run(t.Context(), "set -e; "+tc.cmd+" > /out; echo unreachable"); err == nil || strings.Contains(out.String(), "unreachable") {
				t.Fatalf("set -e failed: err=%v output=%q", err, out.String())
			}
		})
	}
}
