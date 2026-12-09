package tests

import (
	"context"
	"strings"
	"testing"

	"github.com/amjadjibon/memsh/pkg/shell"
	"github.com/spf13/afero"
)

// Expected outputs are GNU cut's.
func TestCutOptions(t *testing.T) {
	const input = "a,b,c,d\nno delim\n1,2\nx,,y\nabcdefgh\n"
	tests := []struct {
		args string
		want string
	}{
		{"-d, -f2", "b|no delim|2||abcdefgh"},
		{"-d, -f2-", "b,c,d|no delim|2|,y|abcdefgh"},
		{"-d , -f -2", "a,b|no delim|1,2|x,|abcdefgh"},
		{"-d, -f3,1", "a,c|no delim|1|x,y|abcdefgh"},
		{"-d, -f2 -s", "b|2|"},
		{"-d, -f2 --complement", "a,c,d|no delim|1|x,y|abcdefgh"},
		{"-d, -f1,3 --output-delimiter=:", "a:c|no delim|1|x:y|abcdefgh"},
		{"--delimiter=, --fields=2", "b|no delim|2||abcdefgh"},
		{"-c2-", ",b,c,d|o delim|,2|,,y|bcdefgh"},
		{"-c1,3,5", "abc|n e|12|x,|ace"},
		{"-c2-3,5-6 --output-delimiter=:", ",b:c,|o :el|,2|,,|bc:ef"},
		{"-b1-2", "a,|no|1,|x,|ab"},
		{"-c2 --complement", "ab,c,d|n delim|12|x,y|acdefgh"},
	}
	for _, tt := range tests {
		t.Run(tt.args, func(t *testing.T) {
			fs := afero.NewMemMapFs()
			_ = afero.WriteFile(fs, "/in", []byte(input), 0o644)
			var buf strings.Builder
			s := NewTestShell(t, &buf, shell.WithFS(fs))
			defer s.Close()
			if err := s.Run(context.Background(), "cut "+tt.args+" /in"); err != nil {
				t.Fatalf("Run: %v\n%s", err, buf.String())
			}
			got := strings.ReplaceAll(strings.TrimSuffix(buf.String(), "\n"), "\n", "|")
			if got != tt.want {
				t.Fatalf("cut %s = %q, want %q", tt.args, got, tt.want)
			}
		})
	}
}

func TestCutErrors(t *testing.T) {
	for _, script := range []string{`cut -d, -f0 /in`, `cut -d, -f3-1 /in`, `cut -dab -f1 /in`, `cut -c1 -d, /in`, `cut /in`} {
		t.Run(script, func(t *testing.T) {
			var buf strings.Builder
			s := NewTestShell(t, &buf)
			defer s.Close()
			if err := s.Run(context.Background(), script); err == nil {
				t.Fatalf("expected an error, output %q", buf.String())
			}
		})
	}
}
