package tests

import (
	"context"
	"strings"
	"testing"

	"github.com/amjadjibon/memsh/pkg/shell"
	"github.com/spf13/afero"
)

func TestId(t *testing.T) {
	ctx := context.Background()

	t.Run("default output contains uid gid groups", func(t *testing.T) {
		var buf strings.Builder
		s := NewTestShell(t, &buf,
			shell.WithFS(afero.NewMemMapFs()),
			shell.WithEnv(map[string]string{"USER": "alice", "UID": "1001", "GID": "1001"}),
		)
		if err := s.Run(ctx, "id"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		out := strings.TrimSpace(buf.String())
		if !strings.Contains(out, "uid=1001(alice)") {
			t.Errorf("expected uid=1001(alice) in %q", out)
		}
		if !strings.Contains(out, "gid=") {
			t.Errorf("expected gid= in %q", out)
		}
		if !strings.Contains(out, "groups=") {
			t.Errorf("expected groups= in %q", out)
		}
	})

	t.Run("-u prints only uid", func(t *testing.T) {
		var buf strings.Builder
		s := NewTestShell(t, &buf,
			shell.WithFS(afero.NewMemMapFs()),
			shell.WithEnv(map[string]string{"UID": "42"}),
		)
		if err := s.Run(ctx, "id -u"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if strings.TrimSpace(buf.String()) != "42" {
			t.Errorf("expected '42', got %q", buf.String())
		}
	})

	t.Run("-u -n prints username", func(t *testing.T) {
		var buf strings.Builder
		s := NewTestShell(t, &buf,
			shell.WithFS(afero.NewMemMapFs()),
			shell.WithEnv(map[string]string{"USER": "bob", "UID": "99"}),
		)
		if err := s.Run(ctx, "id -u -n"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if strings.TrimSpace(buf.String()) != "bob" {
			t.Errorf("expected 'bob', got %q", buf.String())
		}
	})

	t.Run("-g prints only gid", func(t *testing.T) {
		var buf strings.Builder
		s := NewTestShell(t, &buf,
			shell.WithFS(afero.NewMemMapFs()),
			shell.WithEnv(map[string]string{"GID": "7"}),
		)
		if err := s.Run(ctx, "id -g"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if strings.TrimSpace(buf.String()) != "7" {
			t.Errorf("expected '7', got %q", buf.String())
		}
	})

	t.Run("falls back to OS user when env unset", func(t *testing.T) {
		var buf strings.Builder
		s := NewTestShell(t, &buf, shell.WithFS(afero.NewMemMapFs()))
		if err := s.Run(ctx, "id"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		out := buf.String()
		if !strings.Contains(out, "uid=") {
			t.Errorf("expected uid= in output, got %q", out)
		}
	})
}

// A shell that does not inherit the host environment must not fall back to
// the host account for HOME, UID, EUID or GID (mvdan.cc/sh fills them from
// the process when they are unset).
func TestShellIdentityVariablesAreVirtual(t *testing.T) {
	var buf strings.Builder
	s := NewTestShell(t, &buf, shell.WithFS(afero.NewMemMapFs()), shell.WithInheritEnv(false))
	script := `echo "$HOME $UID $EUID $GID"; id -u; cd ~ && pwd; env | grep -c '^UID=' || true`
	if err := s.Run(context.Background(), script); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got, want := buf.String(), "/ 1000 1000 1000\n1000\n/\n0\n"; got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}

	buf.Reset()
	if err := s.Run(context.Background(), `UID=0`); err == nil {
		t.Fatal("assigning UID succeeded, want a readonly error")
	}
}

// An inherited host environment keeps its other variables, but not the
// host directories in HOME, PWD and OLDPWD: "cd ~" and "cd -" must work in
// the virtual filesystem.
func TestInheritedEnvDropsHostDirectories(t *testing.T) {
	t.Setenv("HOME", "/host/home/someone")
	t.Setenv("OLDPWD", "/host/previous")
	t.Setenv("MEMSH_TEST_INHERITED", "kept")
	fs := afero.NewMemMapFs()
	_ = fs.MkdirAll("/a", 0o755)

	var buf strings.Builder
	s := NewTestShell(t, &buf, shell.WithFS(fs), shell.WithInheritEnv(true))
	script := `echo "$HOME|$OLDPWD|$MEMSH_TEST_INHERITED"; cd /a && cd ~ && pwd && cd - >/dev/null && pwd`
	if err := s.Run(context.Background(), script); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got, want := buf.String(), "/||kept\n/\n/a\n"; got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
}
