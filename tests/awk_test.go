package tests

import (
	"context"
	"strings"
	"testing"

	"github.com/amjadjibon/memsh/pkg/shell"
	"github.com/spf13/afero"
)

func TestAwk(t *testing.T) {
	ctx := context.Background()

	t.Run("awk print second field from stdin", func(t *testing.T) {
		var buf strings.Builder
		s := NewTestShell(t, &buf, shell.WithFS(afero.NewMemMapFs()))
		if err := s.Run(ctx, `echo "hello world" | awk '{print $2}'`); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if strings.TrimSpace(buf.String()) != "world" {
			t.Errorf("expected 'world', got %q", buf.String())
		}
	})

	t.Run("awk processes virtual FS file", func(t *testing.T) {
		fs := afero.NewMemMapFs()
		afero.WriteFile(fs, "/data.txt", []byte("alice 30\nbob 25\n"), 0o644)
		var buf strings.Builder
		s := NewTestShell(t, &buf, shell.WithFS(fs))
		if err := s.Run(ctx, `awk '{print $1}' /data.txt`); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		out := buf.String()
		if !strings.Contains(out, "alice") || !strings.Contains(out, "bob") {
			t.Errorf("unexpected awk output: %q", out)
		}
	})

	t.Run("awk -f reads program from virtual FS", func(t *testing.T) {
		fs := afero.NewMemMapFs()
		afero.WriteFile(fs, "/prog.awk", []byte("{print $2}"), 0o644)
		afero.WriteFile(fs, "/data.txt", []byte("foo bar\nbaz qux\n"), 0o644)

		var buf strings.Builder
		s := NewTestShell(t, &buf, shell.WithFS(fs))
		if err := s.Run(ctx, `awk -f /prog.awk /data.txt`); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		out := buf.String()
		if !strings.Contains(out, "bar") || !strings.Contains(out, "qux") {
			t.Errorf("unexpected awk output: %q", out)
		}
	})

	t.Run("awk NR counts lines", func(t *testing.T) {
		var buf strings.Builder
		s := NewTestShell(t, &buf, shell.WithFS(afero.NewMemMapFs()))
		if err := s.Run(ctx, `echo -e "a\nb\nc" | awk '{print NR}'`); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		out := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
		if len(out) != 3 || out[0] != "1" || out[1] != "2" || out[2] != "3" {
			t.Errorf("expected line count 1,2,3, got %q", out)
		}
	})
}

// awk opens files itself, through the virtual FS: operands (with FILENAME
// and FNR per file, var=value assignments and "-" for stdin), getline <file,
// and print >file / >>file, all relative to the command's directory.
func TestAwkFiles(t *testing.T) {
	fs := afero.NewMemMapFs()
	afero.WriteFile(fs, "/d/f1", []byte("a\nb\n"), 0o644)
	afero.WriteFile(fs, "/d/f2", []byte("c\n"), 0o644)
	var buf strings.Builder
	s := NewTestShell(t, &buf, shell.WithFS(fs))

	script := `cd /d
awk '{ print FILENAME, FNR, NR }' f1 ../d/f2
awk '{ print x, $0 }' x=1 f2
echo z | awk '{ print }' f2 -
awk '{ print > "out" }' f1; awk 'BEGIN { print "more" >> "out" }'; cat out
awk 'BEGIN { while ((getline line < "f1") > 0) print "got", line; print (getline line < "nope") }'
awk '{ print "procsub", $0 }' <(echo p)
awk 'BEGIN { print "gone" > "/dev/null" }'
awk '{ print }' nope; echo "missing=$?"`
	_ = s.Run(context.Background(), script)
	want := `f1 1 1
f1 2 2
../d/f2 1 3
1 c
c
z
a
b
more
got a
got b
-1
procsub p
missing=1
`
	got := buf.String()
	if i := strings.Index(got, "awk: "); i >= 0 {
		// The missing-file message comes from goawk; only its presence matters.
		end := strings.IndexByte(got[i:], '\n')
		got = got[:i] + got[i+end+1:]
	}
	if got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
	if ok, _ := afero.Exists(fs, "/dev/null"); ok {
		t.Fatal("awk created /dev/null in the virtual FS")
	}
}

// awk takes -F, -f and -v before the program, attached or separate, with
// "--" ending them; -v values have their escapes processed and -Ft is a tab.
func TestAwkOptions(t *testing.T) {
	fs := afero.NewMemMapFs()
	afero.WriteFile(fs, "/in", []byte("a:b\tc\n"), 0o644)
	afero.WriteFile(fs, "/p1", []byte("BEGIN { x = 1 }\n"), 0o644)
	afero.WriteFile(fs, "/p2", []byte("END { print \"x=\" x, \"y=\" y }\n"), 0o644)
	var buf strings.Builder
	s := NewTestShell(t, &buf, shell.WithFS(fs))

	script := `awk -v y=7 'BEGIN { print y }'
awk -vy=8 'BEGIN { print y }'
awk -v 'y=a\tb' 'BEGIN { print y }'
awk -F: '{ print $2 }' /in
awk -F : '{ print $1 }' /in
awk -Ft '{ print $2 }' /in
awk -f /p1 -f /p2 -v y=2 /in
awk -- '{ print "dd", $1 }' /in
awk -q 'BEGIN {}' 2>/dev/null; echo "badopt=$?"
awk -v novalue 'BEGIN {}' 2>/dev/null; echo "badv=$?"
awk 2>/dev/null; echo "noprog=$?"`
	_ = s.Run(context.Background(), script)
	want := "7\n8\na\tb\nb\tc\na\nc\nx=1 y=2\ndd a:b\nbadopt=1\nbadv=1\nnoprog=1\n"
	if got := buf.String(); got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
}
