package interp

import (
	"context"
	"errors"
	"io"
	"syscall"

	"github.com/amjadjibon/memsh/internal/sh/expand"
	publicenv "mvdan.cc/sh/v3/expand"
	public "mvdan.cc/sh/v3/interp"
	"mvdan.cc/sh/v3/syntax"
)

// A virtual shell started by init. Resolve these in lookupVar so that every
// parser entry point and indirect expansion sees the same process identity.
const (
	VirtualPID  = "2"
	VirtualPPID = "1"
)

// Publish the upstream handler context for native and third-party plugins.
func pluginContext(ctx context.Context, hc HandlerContext) context.Context {
	return public.WithHandlerContext(ctx, public.HandlerContext{
		Env: pluginEnv{hc.Env}, Dir: hc.Dir, Pos: hc.Pos, Stdin: hc.Stdin, Stdout: hc.Stdout,
		Stderr: hc.Stderr, LastExitStatus: hc.LastExitStatus,
	})
}

type pluginEnv struct{ env expand.Environ }

func (e pluginEnv) Get(name string) publicenv.Variable { return publicenv.Variable(e.env.Get(name)) }
func (e pluginEnv) Each(fn func(string, publicenv.Variable) bool) {
	e.env.Each(func(n string, v expand.Variable) bool { return fn(n, publicenv.Variable(v)) })
}

// IsBuiltinResult distinguishes a delegated builtin's control flow (for
// example, return or exit) from a plugin error that needs a diagnostic.
func IsBuiltinResult(err error) bool {
	_, ok := errors.AsType[errBuiltinExitStatus](err)
	return ok
}

func (r *Runner) failOutput(cm syntax.Command, err error) {
	if errors.Is(err, syscall.EPIPE) || errors.Is(err, io.ErrClosedPipe) {
		if r.exit.ok() {
			r.exit.code = 141
		}
		return
	}
	name := "memsh"
	switch c := cm.(type) {
	case *syntax.CallExpr:
		if len(c.Args) > 0 && c.Args[0].Lit() != "" {
			name = c.Args[0].Lit()
		}
	case *syntax.DeclClause:
		name = c.Variant.Value
	}
	r.errf("%s: %v\n", name, err)
	if r.exit.ok() {
		r.exit.code = 1
	}
}
