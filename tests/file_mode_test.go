package tests

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/amjadjibon/memsh/pkg/shell"
	"github.com/spf13/afero"
)

// afero.MemMapFs.Create gives files mode 0; commands that create files must
// give them 0644 like a real system with umask 022.
func TestCreatedFilesHaveDefaultMode(t *testing.T) {
	fs := afero.NewMemMapFs()
	var buf strings.Builder
	s := NewTestShell(t, &buf, shell.WithFS(fs))
	defer s.Close()

	script := `touch /touched
echo a | tee /teed >/dev/null
echo b > /src
gzip -k /src
tar -cf /a.tar /src
zip -q /a.zip /src`
	if err := s.Run(context.Background(), script); err != nil {
		t.Fatalf("Run: %v\n%s", err, buf.String())
	}
	for _, p := range []string{"/touched", "/teed", "/src.gz", "/a.tar", "/a.zip"} {
		info, err := fs.Stat(p)
		if err != nil {
			t.Fatalf("stat %s: %v", p, err)
		}
		if got := info.Mode().Perm(); got != 0o644 {
			t.Errorf("%s mode = %v, want -rw-r--r--", p, got)
		}
	}
}

func TestCpKeepsSourceMode(t *testing.T) {
	fs := afero.NewMemMapFs()
	_ = afero.WriteFile(fs, "/secret", []byte("x"), 0o600)
	var buf strings.Builder
	s := NewTestShell(t, &buf, shell.WithFS(fs))
	defer s.Close()

	if err := s.Run(context.Background(), `cp /secret /copy`); err != nil {
		t.Fatalf("Run: %v", err)
	}
	info, err := fs.Stat("/copy")
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != os.FileMode(0o600) {
		t.Errorf("copy mode = %v, want -rw-------", got)
	}
}
