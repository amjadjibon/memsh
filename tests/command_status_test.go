package tests

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/amjadjibon/memsh/pkg/shell"
	"mvdan.cc/sh/v3/interp"
)

// A failing command must set $? and let the script continue, as in bash,
// instead of aborting the rest of the script.
func TestFailingCommandSetsStatusAndContinues(t *testing.T) {
	tests := []struct {
		name   string
		script string
		want   string
	}{
		{"or fallback", `ls /nope || echo fallback`, "ls: cannot access '/nope': No such file or directory\nfallback"},
		{"if else", `if cat /nope 2>/dev/null; then echo y; else echo n; fi`, "n"},
		{"status 1", `cat /nope 2>/dev/null; echo rc=$?`, "rc=1"},
		{"ls goes on, status 2", `mkdir /d; ls /nope /d 2>/dev/null; echo rc=$?`, "/d:\nrc=2"},
		{"not found 127", `nosuchcmd; echo rc=$?`, "memsh: nosuchcmd: command not found\nrc=127"},
		{"name added when missing", `echo '{' > /bad.json; jq . /bad.json 2>&1 | grep -c '^jq: '`, "1"},
		{"name not doubled", "sed k 2>&1", "sed: -e expression #1, char 1: unknown command: `k'"},
		{"path command name", `/bin/nosuch 2>&1; echo rc=$?`, "memsh: /bin/nosuch: command not found\nrc=127"},
		{"cd failure", `cd /nope 2>/dev/null; echo rc=$?`, "rc=1"},
		{"set -e still stops", `set -e; cat /nope 2>/dev/null; echo unreachable`, ""},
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

// When the failing command is the last one, Run returns an error that carries
// both the exit status and the command's original message.
func TestRunReturnsLastCommandError(t *testing.T) {
	var buf strings.Builder
	s := NewTestShell(t, &buf)
	defer s.Close()

	err := s.Run(context.Background(), `echo first; sed k`)
	var code interp.ExitStatus
	if !errors.As(err, &code) || code != 1 {
		t.Fatalf("exit status = %d; want 1 (err %v)", code, err)
	}
	var cmdErr *shell.CommandError
	if !errors.As(err, &cmdErr) || !strings.Contains(err.Error(), "unknown command") {
		t.Fatalf("err = %v, want CommandError with the sed message", err)
	}
	if got := buf.String(); !strings.Contains(got, "first\n") {
		t.Fatalf("output = %q, want commands before the failure to run", got)
	}
}

func TestReportRunErrorSkipsReportedStatus(t *testing.T) {
	var out strings.Builder
	shell.ReportRunError(&out, &shell.CommandError{Err: errors.New("cat: x"), Status: 1})
	shell.ReportRunError(&out, interp.ExitStatus(1))
	shell.ReportRunError(&out, nil)
	if out.Len() != 0 {
		t.Fatalf("printed %q for already-reported errors", out.String())
	}
	shell.ReportRunError(&out, errors.New("parse error"))
	if got := out.String(); got != "memsh: parse error\n" {
		t.Fatalf("got %q", got)
	}
}

// A writer whose reader has gone away ends silently with SIGPIPE's status,
// as a real process would, instead of printing "broken pipe".
func TestBrokenPipeIsSilent(t *testing.T) {
	var buf strings.Builder
	s := NewTestShell(t, &buf)
	defer s.Close()

	script := `printf '%s\n' $(seq 50000) | sed k 2>/dev/null`
	_ = s.Run(context.Background(), script)
	if got := buf.String(); strings.Contains(got, "broken pipe") {
		t.Fatalf("output = %q, want no broken pipe message", got)
	}
}
