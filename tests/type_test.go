package tests

import (
	"context"
	"strings"
	"testing"

	"github.com/amjadjibon/memsh/pkg/shell"
)

// type and command -v/-V describe memsh's commands as bash would, without
// consulting the host PATH. Expected values follow bash 5.
func TestTypeAndCommandQuery(t *testing.T) {
	tests := []struct {
		name   string
		script string
		want   string
	}{
		{"plugin is builtin", `type ls`, "ls is a shell builtin"},
		{"plugin -t", `type -t jq`, "builtin"},
		{"plugin -p prints nothing", `type -p ls; echo rc=$?`, "rc=0"},
		{"keyword", `type if`, "if is a shell keyword"},
		{"function", `f() { :; }; type -t f; command -v f`, "function\nf"},
		{"alias", `alias ll='ls -l'; type ll; type -t ll; command -v ll`,
			"ll is aliased to `ls -l'\nalias\nalias ll='ls -l'"},
		{"unalias", `alias ll='ls -l'; unalias ll; type ll 2>&1; echo rc=$?`, "type: ll: not found\nrc=1"},
		{"not found", `type nosuch 2>&1; echo rc=$?`, "type: nosuch: not found\nrc=1"},
		{"-t not found is silent", `type -t nosuch; echo rc=$?`, "rc=1"},
		{"command -v names", `command -v cd jq if`, "cd\njq\nif"},
		{"command -v not found", `command -v nosuch; echo rc=$?`, "rc=1"},
		{"command -v guard", `if command -v jq >/dev/null; then echo have; fi`, "have"},
		{"command -V", `command -V cd`, "cd is a shell builtin"},
		{"command still runs", `command echo hi`, "hi"},
		{"function named type wins", `type() { echo mine; }; type ls`, "mine"},
		{"which sees runtime alias", `alias g=grep; which g`, "g: aliased to grep"},
		{"which not found status", `which nosuch 2>/dev/null; echo rc=$?`, "rc=1"},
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

// A program that exists only on the host is not reported while host commands
// are blocked, so "command -v x && x" cannot pick something that won't run.
func TestCommandQueryHidesHostPath(t *testing.T) {
	var buf strings.Builder
	s := NewTestShell(t, &buf)
	defer s.Close()
	_ = s.Run(context.Background(), `command -v sh; echo rc=$?; type -P sh; echo rc=$?`)
	if got := strings.TrimSpace(buf.String()); got != "rc=1\nrc=1" {
		t.Fatalf("output = %q, want host programs hidden", got)
	}

	buf.Reset()
	ext := NewTestShell(t, &buf, shell.WithAllowExternalCommands(true))
	defer ext.Close()
	_ = ext.Run(context.Background(), `type -P sh`)
	if got := strings.TrimSpace(buf.String()); !strings.HasSuffix(got, "/sh") {
		t.Fatalf("with external commands, type -P sh = %q, want a host path", got)
	}
}
