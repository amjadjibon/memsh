package tests

import (
	"context"
	"strings"
	"testing"
)

// printf follows bash: flags, width, precision, floats and format reuse.
func TestPrintfFormats(t *testing.T) {
	tests := []struct {
		name   string
		script string
		want   string
	}{
		{"float precision", `printf '%05.2f|%5.1f%%' 3.14159 99.44`, "03.14| 99.4%"},
		{"string width and precision", `printf '%.3s|%5s|%-5s|' abcdef ab cd`, "abc|   ab|cd   |"},
		{"hex octal", `printf '%x|%X|%#o|%#x' 255 255 8 255`, "ff|FF|010|0xff"},
		{"exponent and g", `printf '%e %g %g %g' 12345.678 0.0001 1e10 0.333333333`, "1.234568e+04 0.0001 1e+10 0.333333"},
		{"star width", `printf '%*d|%-*d|' 5 42 3 7`, "   42|7  |"},
		{"format reuse", `printf '%d-%d\n' 1 2 3`, "1-2\n3-0\n"},
		{"char code", `printf '%d' "'A"`, "65"},
		{"zero pad int", `x=$(printf '%03d' 7); echo "$x"`, "007\n"},
		{"unsigned wrap", `printf '%u' -1`, "18446744073709551615"},
		{"escapes", `printf '\x41\101\t|'`, "AA\t|"},
		{"%b stops at \\c", `printf '%b|' 'a\tb\c rest' never; echo`, "a\tb\n"},
		{"%c first char", `printf '%c%c' hello w`, "hw"},
		{"%q", `printf '%q ' 'a b' ''`, "'a b' '' "},
		{"invalid number", `printf '%d\n' abc 2>&1; echo rc=$?`, "printf: abc: invalid number\n0\nrc=1\n"},
		{"invalid conversion", `printf '%z' 2>&1; echo rc=$?`, "printf: `z': invalid format character\nrc=1\n"},
		{"function wins", `printf() { echo func; }; printf x`, "func\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf strings.Builder
			s := NewTestShell(t, &buf)
			defer s.Close()
			_ = s.Run(context.Background(), tt.script)
			if got := buf.String(); got != tt.want {
				t.Fatalf("output = %q, want %q", got, tt.want)
			}
		})
	}
}

// printf -v assigns instead of printing, honouring local variables, as in
// bash 5.
func TestPrintfToVariable(t *testing.T) {
	tests := []struct {
		name   string
		script string
		want   string
	}{
		{"assigns", `printf -v x '%03d' 7; echo "[$x]"`, "[007]"},
		{"reuses format", `printf -v x '%s,' a b c; echo "$x"`, "a,b,c,"},
		{"keeps newlines", `printf -v x '%s\n' a b; echo "${#x}"`, "4"},
		{"quotes kept", `printf -v x '%s' "it's \$(x) \\ \"d\""; echo "$x"`, `it's $(x) \ "d"`},
		{"double dash", `printf -v x -- '%s' dash; echo "$x"`, "dash"},
		{"array element", `printf -v 'a[2]' '%s' two; echo "${a[2]}"`, "two"},
		{"local scope", `f() { local l; printf -v l '%s' in; echo "in=$l"; }; f; echo "out=[$l]"`, "in=in\nout=[]"},
		{"no stdout", `printf -v x hi | wc -c`, "0"},
		{"bad number", `printf -v x %d abc 2>&1; echo "rc=$? x=[$x]"`, "printf: abc: invalid number\nrc=1 x=[0]"},
		{"invalid name", `printf -v 1a x 2>&1; echo rc=$?`, "printf: `1a': not a valid identifier\nrc=2"},
		{"missing format", `printf -v x 2>&1; echo rc=$?`, "printf: usage: printf [-v var] format [arguments]\nrc=2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf strings.Builder
			s := NewTestShell(t, &buf)
			defer s.Close()
			_ = s.Run(context.Background(), tt.script)
			if got := strings.TrimSpace(buf.String()); got != tt.want {
				t.Fatalf("output = %q, want %q", got, tt.want)
			}
		})
	}
}
