package tests

import (
	"context"
	"strings"
	"testing"

	"github.com/amjadjibon/memsh/pkg/shell"
	"github.com/spf13/afero"
)

func TestStatFormat(t *testing.T) {
	tests := []struct {
		script string
		want   string
	}{
		{`stat -c '%n %s %a %A %F' /f`, "/f 6 600 -rw------- regular file\n"},
		{`stat -c '%n %a %A %F' /d`, "/d 755 drwxr-xr-x directory\n"},
		{`stat -c '%F' /empty`, "regular empty file\n"},
		{`stat -c '%U:%G %u/%g' /f`, "alice:alice 1001/1001\n"},
		{`stat --printf='%s|%n\n' /f`, "6|/f\n"},
		{`stat --format='[%-4s]' /f`, "[6   ]\n"},
		{`stat -c %04a /f`, "0600\n"},
		{`stat /nope 2>&1; echo rc=$?`, "stat: cannot statx '/nope': No such file or directory\nrc=1\n"},
	}
	for _, tt := range tests {
		t.Run(tt.script, func(t *testing.T) {
			fs := afero.NewMemMapFs()
			_ = afero.WriteFile(fs, "/f", []byte("hello\n"), 0o600)
			_ = afero.WriteFile(fs, "/empty", nil, 0o644)
			_ = fs.Mkdir("/d", 0o755)
			var buf strings.Builder
			s := NewTestShell(t, &buf, shell.WithFS(fs), shell.WithInheritEnv(false),
				shell.WithEnv(map[string]string{"USER": "alice", "UID": "1001", "GID": "1001"}))
			defer s.Close()
			_ = s.Run(context.Background(), tt.script)
			if got := buf.String(); got != tt.want {
				t.Fatalf("output = %q, want %q", got, tt.want)
			}
		})
	}
}
