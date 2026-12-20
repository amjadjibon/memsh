package tests

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/amjadjibon/memsh/pkg/shell"
	"github.com/spf13/afero"
)

// $$ and $PPID report fixed virtual values, never the memsh process's own
// IDs, wherever the interpreter expands them: plain and braced forms,
// arithmetic, command substitutions, subshells, pipelines, background
// jobs, functions, here-documents, eval and trap. An associative array key
// spelled PPID stays a key.
func TestShellPIDsAreVirtual(t *testing.T) {
	var buf strings.Builder
	s := NewTestShell(t, &buf, shell.WithFS(afero.NewMemMapFs()))
	script := `echo $$ $PPID ${$} ${PPID} ${#PPID} ${PPID:-x} "$$"
echo $(( $$ + PPID )); (( PPID == 1 )) && echo arith
for ((i=PPID; i<2; i++)); do echo loop $i; done
s=abcdef; echo ${s:PPID:$$}
echo $(echo sub $$); (echo subshell $$); echo "$$-$PPID" | cat
{ echo bg $$; } & wait
f() { echo fn $$ $PPID; }; f
cat <<EOF
doc $$ $PPID
EOF
eval 'echo eval $$ $PPID'
declare -A m; m[PPID]=k; echo ${!m[@]}
env | grep -c MEMSH
trap 'echo trap $$' EXIT`
	_ = s.Run(context.Background(), script)
	want := `2 1 2 1 1 1 2
3
arith
loop 1
bc
sub 2
subshell 2
2-1
bg 2
fn 2 1
doc 2 1
eval 2 1
PPID
0
trap 2
`
	got := buf.String()
	if got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
	for _, id := range []int{os.Getpid(), os.Getppid()} {
		if strings.Contains(got, strconv.Itoa(id)) {
			t.Fatalf("output %q leaks the host process ID %d", got, id)
		}
	}
}
