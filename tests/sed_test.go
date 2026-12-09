package tests

import (
	"context"
	"strings"
	"testing"

	"github.com/amjadjibon/memsh/pkg/shell"
	"github.com/spf13/afero"
)

// Expected outputs are GNU sed 4.9's.
func TestSed(t *testing.T) {
	tests := []struct {
		name   string
		script string
		want   string
	}{
		{"print line", `seq 3 | sed -n 2p`, "2\n"},
		{"delete line", `seq 3 | sed 2d`, "1\n3\n"},
		{"multiple -e", `echo a | sed -e s/a/b/ -e s/b/c/`, "c\n"},
		{"combined -ne", `seq 3 | sed -ne 3p`, "3\n"},
		{"regex address", `printf 'a\nb\n' | sed '/a/s/a/z/'`, "z\nb\n"},
		{"BRE groups", `echo 'hello world' | sed 's/\(hello\) \(world\)/\2 \1/'`, "world hello\n"},
		{"ERE groups", `echo 'hello world' | sed -E 's/(\w+) (\w+)/\2 \1/'`, "world hello\n"},
		{"-r is ERE", `echo aaa | sed -r 's/a+/X/'`, "X\n"},
		{"ampersand", `echo abc | sed 's/b/[&]/'`, "a[b]c\n"},
		{"escaped ampersand", `echo abc | sed 's/b/\&/'`, "a&c\n"},
		{"nth occurrence", `echo aaaa | sed 's/a/X/2'`, "aXaa\n"},
		{"nth and later", `echo aaaa | sed 's/a/X/2g'`, "aXXX\n"},
		{"anchored first match", `echo aXa | sed 's/^a/Y/'`, "YXa\n"},
		{"line range", `seq 6 | sed -n 2,4p`, "2\n3\n4\n"},
		{"regex range", `seq 6 | sed -n '/2/,/4/p'`, "2\n3\n4\n"},
		{"last line", `seq 3 | sed -n '$p'`, "3\n"},
		{"negation", `seq 3 | sed '2!d'`, "2\n"},
		{"join lines", `seq 4 | sed ':a;N;$!ba;s/\n/,/g'`, "1,2,3,4\n"},
		{"quit", `seq 10 | sed 3q`, "1\n2\n3\n"},
		{"quit streams", `yes | sed 2q`, "y\ny\n"},
		{"line count", `printf 'a\nb\n' | sed -n '$='`, "2\n"},
		{"append one-liner", `seq 2 | sed '1a hi'`, "1\nhi\n2\n"},
		{"insert classic", "seq 2 | sed '2i\\\nhi'", "1\nhi\n2\n"},
		{"change", `seq 3 | sed '2c X'`, "1\nX\n3\n"},
		{"change range", `seq 4 | sed '2,3c X'`, "1\nX\n4\n"},
		{"transliterate", `echo abc | sed 'y/abc/xyz/'`, "xyz\n"},
		{"upper first", `echo 'foo bar' | sed 's/\w\+/\u&/g'`, "Foo Bar\n"},
		{"upper span", `echo 'foo bar' | sed -E 's/(foo) (bar)/\U\1\E \2/'`, "FOO bar\n"},
		{"no final newline kept", `printf 'a\nb' | sed s/b/c/`, "a\nc"},
		{"p without final newline", `printf a | sed p`, "a\na"},
		{"block", `seq 5 | sed -n '/[24]/{s/$/!/;p}'`, "2!\n4!\n"},
		{"step address", `seq 6 | sed -n '0~2p'`, "2\n4\n6\n"},
		{"plus address", `seq 6 | sed -n '/2/,+2p'`, "2\n3\n4\n"},
		{"zero address", `printf 'x\nx\n' | sed '0,/x/s//y/'`, "y\nx\n"},
		{"tac with hold", `seq 3 | sed -n '1!G;h;$p'`, "3\n2\n1\n"},
		{"other delimiter", `echo /usr/bin | sed 's|/usr|/opt|'`, "/opt/bin\n"},
		{"escaped delimiter", `echo a/b | sed 's/\//_/'`, "a_b\n"},
		{"bracket with ]", `echo 'a]b' | sed 's/[]]/X/'`, "aXb\n"},
		{"posix class", `echo a1b2 | sed 's/[[:digit:]]//g'`, "ab\n"},
		{"BRE plus is literal", `echo 'a+b' | sed 's/a+b/X/'`, "X\n"},
		{"BRE escaped plus", `echo aaab | sed 's/a\+/X/'`, "Xb\n"},
		{"leading star literal", `echo '*x' | sed 's/*x/Y/'`, "Y\n"},
		{"empty regex reuses last", `echo foo | sed '/o/s//0/g'`, "f00\n"},
		{"N P D window", `printf '1\n2\n3\n' | sed '$!N;P;D'`, "1\n2\n3\n"},
		{"t loop", `echo aaa | sed ':x;s/a/b/;tx'`, "bbb\n"},
		{"n command", `seq 4 | sed -n 'n;p'`, "2\n4\n"},
		{"I address flag", `printf 'A\nb\n' | sed -n '/a/Ip'`, "A\n"},
		{"i substitute flag", `echo ABC | sed 's/b/x/i'`, "AxC\n"},
		{"comment", `echo a | sed 's/a/b/ # note'`, "b\n"},
		{"branch in block", `printf 'x\ny\n' | sed '/x/{s/x/X/;b};s/y/Y/'`, "X\nY\n"},
		{"read file", `echo a | sed 'r /f'`, "a\nfile\n"},
		{"files concatenated", `sed -n '$p' /f /g`, "g1\n"},
		{"separate files", `sed -s -n '$p' /f /g`, "file\ng1\n"},
		{"missing file", `sed p /nope 2>&1; echo rc=$?`, "sed: can't read /nope: No such file or directory\nrc=2\n"},
		{"unknown command", `sed k 2>&1; echo rc=$?`, "memsh: sed: -e expression #1, char 1: unknown command: `k'\nrc=1\n"},
		{"Q with status", `seq 3 | sed 2Q5; echo rc=$?`, "1\nrc=5\n"},
		{"q prints line", `seq 3 | sed 2q`, "1\n2\n"},
		{"w file", `seq 3 | sed -n '/2/w /out' && cat /out`, "2\n"},
		{"w truncates even unused", `echo old > /out; seq 2 | sed '/x/w /out'; cat /out`, "1\n2\n"},
		{"W first line", `printf 'a\nb\n' | sed -n 'N;W /out' && cat /out`, "a\n"},
		{"s w flag", `printf 'x\ny\n' | sed -n 's/y/Y/w /out' && cat /out`, "Y\n"},
		{"w /dev/stdout", `echo a | sed 'w /dev/stdout'`, "a\na\n"},
		{"R one line each", `seq 3 | sed 'R /h'`, "1\nh1\n2\nh2\n3\n"},
		{"l escapes", `printf 'a\tb\\\001\n' | sed -n l`, "a\\tb\\\\\\001$\n"},
		{"l wraps", `echo abcdefghij | sed -n 'l 5'`, "abcd\\\nefgh\\\nij$\n"},
		{"-l sets width", `echo abcdef | sed -l 4 -n l`, "abc\\\ndef$\n"},
		{"l 0 no wrap", `echo abcdefghij | sed -n 'l 0'`, "abcdefghij$\n"},
		{"e unsupported", `echo a | sed 'e date' 2>&1; echo rc=$?`, "memsh: sed: -e expression #1, char 1: the `e' command is not supported\nrc=1\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fs := afero.NewMemMapFs()
			_ = afero.WriteFile(fs, "/f", []byte("file\n"), 0o644)
			_ = afero.WriteFile(fs, "/g", []byte("g1\n"), 0o644)
			_ = afero.WriteFile(fs, "/h", []byte("h1\nh2\n"), 0o644)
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

func TestSedInPlace(t *testing.T) {
	fs := afero.NewMemMapFs()
	_ = afero.WriteFile(fs, "/a.txt", []byte("one\ntwo\n"), 0o600)
	var buf strings.Builder
	s := NewTestShell(t, &buf, shell.WithFS(fs))
	defer s.Close()

	if err := s.Run(context.Background(), `sed -i.bak 's/one/1/' /a.txt`); err != nil {
		t.Fatalf("Run: %v\n%s", err, buf.String())
	}
	if got, _ := afero.ReadFile(fs, "/a.txt"); string(got) != "1\ntwo\n" {
		t.Errorf("edited = %q", got)
	}
	if got, _ := afero.ReadFile(fs, "/a.txt.bak"); string(got) != "one\ntwo\n" {
		t.Errorf("backup = %q", got)
	}
	if info, _ := fs.Stat("/a.txt"); info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want kept 0600", info.Mode().Perm())
	}
	if buf.Len() != 0 {
		t.Errorf("in-place edit wrote to stdout: %q", buf.String())
	}
}
