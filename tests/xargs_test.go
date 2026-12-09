package tests

import (
	"context"
	"strings"
	"testing"

	"github.com/amjadjibon/memsh/pkg/shell"
	"github.com/spf13/afero"
)

// Expected outputs and statuses are GNU xargs'.
func TestXargsOptions(t *testing.T) {
	tests := []struct {
		name   string
		script string
		want   string
	}{
		{"one per command", `echo a b c | xargs -n1`, "a\nb\nc\n"},
		{"two per command", `echo a b c | xargs -n 2 echo X`, "X a b\nX c\n"},
		{"replace", `printf 'one\ntwo\n' | xargs -I{} echo "[{}]"`, "[one]\n[two]\n"},
		{"replace custom", `echo f1 | xargs -I % echo % %`, "f1 f1\n"},
		{"quotes and escapes", `echo "'a b' \"c d\" e\\ f" | xargs -n1`, "a b\nc d\ne f\n"},
		{"null separated", `printf 'a b\0c\0' | xargs -0 -n1`, "a b\nc\n"},
		{"delimiter", `printf 'a b\nc\n' | xargs -d '\n' -n1`, "a b\nc\n"},
		{"lines", `printf 'a b\nc\nd e\n' | xargs -L 2`, "a b c\nd e\n"},
		{"runs once on empty input", `printf '' | xargs echo hi`, "hi\n"},
		{"-r skips empty input", `printf '' | xargs -r echo hi`, ""},
		{"default command is echo", `printf 'x\ny\n' | xargs`, "x y\n"},
		{"trace", `echo a | xargs -t echo 2>&1`, "echo a\na\n"},
		{"failed command gives 123", `echo /nope | xargs cat 2>/dev/null; echo rc=$?`, "rc=123\n"},
		{"missing command gives 127", `echo a | xargs nosuch 2>&1; echo rc=$?`, "xargs: nosuch: No such file or directory\nrc=127\n"},
		{"eof string", `echo a b STOP c | xargs -E STOP`, "a b\n"},
		{"arg file", `xargs -a /args echo`, "p q\n"},
		{"runs printf plugin", `echo 3.14159 | xargs printf '%.2f\n'`, "3.14\n"},
		{"unmatched quote", `echo "it's" | xargs echo 2>/dev/null; echo rc=$?`, "rc=1\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fs := afero.NewMemMapFs()
			_ = afero.WriteFile(fs, "/args", []byte("p\nq\n"), 0o644)
			var buf strings.Builder
			s := NewTestShell(t, &buf, shell.WithFS(fs))
			defer s.Close()
			_ = s.Run(context.Background(), tt.script)
			if got := buf.String(); got != tt.want {
				t.Fatalf("output = %q, want %q", got, tt.want)
			}
		})
	}
}
