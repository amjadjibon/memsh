package shell

import (
	"strings"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"
)

// mvdan.cc/sh answers $$ and $PPID with os.Getpid and os.Getppid, which
// tell a remote client about the memsh process and its host. It offers no
// hook for them, so virtualizePIDs rewrites every reference in a parsed
// script to one of these read-only, unexported shell variables, which
// shellEnviron provides. They must be listed like any other variable (set
// shows them, env does not): a subshell copies its environment by listing
// it. The values mirror a shell started by init.
const (
	pidVar      = "MEMSH_PID"
	ppidVar     = "MEMSH_PPID"
	virtualPID  = "2"
	virtualPPID = "1"
)

var pidVars = map[string]expand.Variable{
	pidVar:  {Set: true, ReadOnly: true, Kind: expand.String, Str: virtualPID},
	ppidVar: {Set: true, ReadOnly: true, Kind: expand.String, Str: virtualPPID},
}

// virtualizePIDs rewrites $$, $PPID and bare PPID in arithmetic within node
// and reports whether it changed anything. Array indexes are left alone,
// since an associative array's m[PPID] is the key "PPID". Names that reach
// the interpreter only at run time, such as ${!name} with name=PPID or
// let PPID, are not covered; eval and trap strings are (see callHandler).
func virtualizePIDs(node syntax.Node) bool {
	changed := false
	arith := func(x syntax.ArithmExpr) {
		w, ok := x.(*syntax.Word)
		if !ok || len(w.Parts) != 1 {
			return
		}
		if lit, ok := w.Parts[0].(*syntax.Lit); ok && lit.Value == "PPID" {
			lit.Value = ppidVar
			changed = true
		}
	}
	syntax.Walk(node, func(n syntax.Node) bool {
		switch n := n.(type) {
		case *syntax.ParamExp:
			if n.Param == nil {
				break
			}
			switch n.Param.Value {
			case "$":
				n.Param.Value = pidVar
				changed = true
			case "PPID":
				n.Param.Value = ppidVar
				changed = true
			}
			if n.Slice != nil {
				arith(n.Slice.Offset)
				arith(n.Slice.Length)
			}
		case *syntax.ArithmExp:
			arith(n.X)
		case *syntax.ArithmCmd:
			arith(n.X)
		case *syntax.BinaryArithm:
			arith(n.X)
			arith(n.Y)
		case *syntax.UnaryArithm:
			arith(n.X)
		case *syntax.ParenArithm:
			arith(n.X)
		case *syntax.CStyleLoop:
			arith(n.Init)
			arith(n.Cond)
			arith(n.Post)
		}
		return true
	})
	return changed
}

// virtualizePIDsInSource does the same for shell source that the
// interpreter parses only when it runs it, such as an eval or trap string.
// It returns src unchanged if it does not parse or needs no rewrite.
func virtualizePIDsInSource(src string) string {
	file, err := syntax.NewParser().Parse(strings.NewReader(src), "")
	if err != nil || !virtualizePIDs(file) {
		return src
	}
	var b strings.Builder
	if err := syntax.NewPrinter().Print(&b, file); err != nil {
		return src
	}
	return b.String()
}
