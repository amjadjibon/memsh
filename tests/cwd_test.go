package tests

import (
	"context"
	"strings"
	"testing"

	"github.com/spf13/afero"

	"github.com/amjadjibon/memsh/pkg/shell"
)

// TestPluginsSeeCdWithinSameScript: plugins must resolve relative paths
// against the directory set by an earlier cd in the same Run, and inside a
// subshell against the subshell's directory.
func TestPluginsSeeCdWithinSameScript(t *testing.T) {
	fs := afero.NewMemMapFs()
	_ = fs.MkdirAll("/d", 0o755)
	_ = fs.MkdirAll("/e", 0o755)
	_ = afero.WriteFile(fs, "/d/f", []byte("in-d\n"), 0o644)
	_ = afero.WriteFile(fs, "/e/f", []byte("in-e\n"), 0o644)

	var buf strings.Builder
	s := NewTestShell(t, &buf, shell.WithFS(fs))
	script := `cd /d; cat f; (cd /e; cat f); cat f; echo x | tee g > /dev/null; cd /e; cat ../d/g`
	if err := s.Run(context.Background(), script); err != nil {
		t.Fatalf("run: %v (output %q)", err, buf.String())
	}
	if got, want := buf.String(), "in-d\nin-e\nin-d\nx\n"; got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
	if s.Cwd() != "/e" {
		t.Fatalf("Cwd() = %q, want /e", s.Cwd())
	}
}

// Redirects, source and file tests resolve relative paths against the
// directory the command runs in, including after a cd in the same script and
// inside subshells.
func TestRelativePathsFollowCdInSameScript(t *testing.T) {
	fs := afero.NewMemMapFs()
	_ = fs.MkdirAll("/d/e", 0o755)
	var buf strings.Builder
	s := NewTestShell(t, &buf, shell.WithFS(fs))
	defer s.Close()

	script := `cd /d
echo hi > f
cd e
echo 'echo sourced' > s.sh
source s.sh
(cd /d && cat f >> copy)
[ -f s.sh ] && echo test-ok`
	if err := s.Run(context.Background(), script); err != nil {
		t.Fatalf("Run: %v\n%s", err, buf.String())
	}
	if got := strings.TrimSpace(buf.String()); got != "sourced\ntest-ok" {
		t.Fatalf("output = %q", got)
	}
	for _, p := range []string{"/d/f", "/d/e/s.sh", "/d/copy"} {
		if ok, _ := afero.Exists(fs, p); !ok {
			t.Errorf("%s not created", p)
		}
	}
	if ok, _ := afero.Exists(fs, "/f"); ok {
		t.Error("redirect after cd wrote to the old directory")
	}
}

// A virtual start directory that does not exist on the host runs the
// interpreter in a host temp dir; paths the interpreter makes absolute from
// it must still land in the virtual directory.
func TestRelativePathsInVirtualOnlyStartDir(t *testing.T) {
	fs := afero.NewMemMapFs()
	_ = fs.MkdirAll("/memsh-virtual-only/work", 0o755)
	var buf strings.Builder
	s := NewTestShell(t, &buf, shell.WithFS(fs), shell.WithCwd("/memsh-virtual-only/work"))
	defer s.Close()

	if err := s.Run(context.Background(), `echo x > f; [ -f f ] && echo test-ok; echo *`); err != nil {
		t.Fatalf("Run: %v\n%s", err, buf.String())
	}
	if got := strings.TrimSpace(buf.String()); got != "test-ok\nf" {
		t.Fatalf("output = %q", got)
	}
	if ok, _ := afero.Exists(fs, "/memsh-virtual-only/work/f"); !ok {
		t.Error("f not created in the virtual start directory")
	}
}
