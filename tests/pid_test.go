package tests

import (
	"context"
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
	s := NewTestShell(t, &buf, shell.WithFS(afero.NewMemMapFs()), shell.WithInheritEnv(false))
	defer s.Close()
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
env | grep -Ec '^MEMSH_(P)?PID=' || :
trap 'echo trap $$' EXIT`
	if err := s.Run(context.Background(), script); err != nil {
		t.Fatal(err)
	}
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
}

func TestVirtualPIDsAtRuntime(t *testing.T) {
	var buf strings.Builder
	s := NewTestShell(t, &buf, shell.WithInheritEnv(false))
	defer s.Close()
	script := `set -- outer
cat > /script <<'END'
echo source "$1" $$ $PPID
result=inside
return 7
echo unreachable
END
source /script first; echo $? "$result" "$1"
. /script second; echo $? "$1"
alias ids='echo alias $$ $PPID'
ids
command eval 'echo command $$ $PPID'
builtin eval 'echo builtin $$ $PPID'
name=PPID; echo parent ${!name}
name='$'; echo process ${!name}
let 'n=PPID'; echo arithmetic "$n"
a=(zero one two); echo "${a[PPID]}" "${a[$$]}"
MEMSH_PID_file=wrong
eval 'echo $$_file "$$_file"'
eval 'echo payload > /$$_file'
cat /2_file
trap 'echo trap $$_file "$$_file"' EXIT`
	if err := s.Run(t.Context(), script); err != nil {
		t.Fatalf("%v: %s", err, buf.String())
	}
	want := `source first 2 1
7 inside outer
source second 2 1
7 outer
alias 2 1
command 2 1
builtin 2 1
parent 1
process 2
arithmetic 1
one two
2_file 2_file
payload
trap 2_file 2_file
`
	if got := buf.String(); got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
}
