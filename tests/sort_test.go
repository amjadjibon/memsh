package tests

import (
	"context"
	"strings"
	"testing"

	"github.com/amjadjibon/memsh/pkg/shell"
	"github.com/spf13/afero"
)

// Expected outputs are GNU sort's with LC_ALL=C.
func TestSortOptions(t *testing.T) {
	const words = "b 2 x\nA 10 y\na 1 z\nB 2 w\n  c 3 v\n"
	tests := []struct {
		name  string
		input string
		args  string
		want  string
	}{
		{"fold case", words, "-f", "  c 3 v|a 1 z|A 10 y|B 2 w|b 2 x"},
		{"numeric whole line", words, "-n", "  c 3 v|A 10 y|B 2 w|a 1 z|b 2 x"},
		{"numeric key", words, "-k2,2n", "a 1 z|B 2 w|b 2 x|  c 3 v|A 10 y"},
		{"reverse key then second key", words, "-k2,2nr -k1,1", "A 10 y|  c 3 v|B 2 w|b 2 x|a 1 z"},
		{"key option fold", words, "-k1,1f -k3", "  c 3 v|A 10 y|a 1 z|B 2 w|b 2 x"},
		{"unique by key", words, "-u -k2,2n", "a 1 z|b 2 x|  c 3 v|A 10 y"},
		{"ignore leading blanks", words, "-b", "A 10 y|B 2 w|a 1 z|b 2 x|  c 3 v"},
		{"character positions", words, "-k1.2,1.3", "A 10 y|a 1 z|B 2 w|b 2 x|  c 3 v"},
		{"separator", "3,b\n1,a\n2,c\n10,a\n", "-t, -k2 -k1n", "1,a|10,a|3,b|2,c"},
		{"human sizes", "10K\n2M\n1.5G\n512\n", "-h", "512|10K|2M|1.5G"},
		{"general numeric", "x 1e3\ny 2.5\nz abc\n", "-k2g", "z abc|y 2.5|x 1e3"},
		{"version", "v1.10\nv1.9\nv1.9~rc1\n", "-V", "v1.9~rc1|v1.9|v1.10"},
		{"decimal numeric", "1.5\n1.25\n-2\n", "-n", "-2|1.25|1.5"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fs := afero.NewMemMapFs()
			_ = afero.WriteFile(fs, "/in", []byte(tt.input), 0o644)
			var buf strings.Builder
			s := NewTestShell(t, &buf, shell.WithFS(fs))
			defer s.Close()
			if err := s.Run(context.Background(), "sort "+tt.args+" /in"); err != nil {
				t.Fatalf("Run: %v\n%s", err, buf.String())
			}
			got := strings.ReplaceAll(strings.TrimSuffix(buf.String(), "\n"), "\n", "|")
			if got != tt.want {
				t.Fatalf("sort %s = %q, want %q", tt.args, got, tt.want)
			}
		})
	}
}

func TestSortCheckAndOutput(t *testing.T) {
	fs := afero.NewMemMapFs()
	_ = afero.WriteFile(fs, "/in", []byte("b\na\n"), 0o644)
	var buf strings.Builder
	s := NewTestShell(t, &buf, shell.WithFS(fs))
	defer s.Close()

	_ = s.Run(context.Background(), `sort -c /in; echo rc=$?; sort -C /in; echo rc=$?; sort -o /in /in; cat /in; sort -c /in; echo rc=$?`)
	want := "sort: /in:2: disorder: a\nrc=1\nrc=1\na\nb\nrc=0\n"
	if got := buf.String(); got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
}

func TestSortMissingFile(t *testing.T) {
	var buf strings.Builder
	s := NewTestShell(t, &buf)
	defer s.Close()
	_ = s.Run(context.Background(), `sort /nope; echo rc=$?`)
	if got := buf.String(); got != "sort: cannot read: /nope: No such file or directory\nrc=2\n" {
		t.Fatalf("output = %q", got)
	}
}
