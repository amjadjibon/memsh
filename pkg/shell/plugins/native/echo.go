package native

import (
	"context"
	"io"
	"strings"

	"mvdan.cc/sh/v3/interp"
)

type EchoPlugin struct{}

func (EchoPlugin) Name() string                                 { return "echo" }
func (EchoPlugin) Description() string                          { return "print arguments" }
func (EchoPlugin) Usage() string                                { return "echo [-neE] [arg]..." }
func (EchoPlugin) Run(ctx context.Context, args []string) error { return runEcho(ctx, args) }

// runEcho follows bash's echo: leading arguments made only of n, e and E are
// flags (the last of -e/-E wins), and -e expands escapes (see escEcho), with
// \c ending all output.
func runEcho(ctx context.Context, args []string) error {
	hc := interp.HandlerCtx(ctx)
	newline, expand := true, false
	args = args[1:]
	for len(args) > 0 {
		flags, ok := strings.CutPrefix(args[0], "-")
		if !ok || flags == "" || strings.Trim(flags, "neE") != "" {
			break
		}
		for _, f := range flags {
			switch f {
			case 'n':
				newline = false
			case 'e':
				expand = true
			case 'E':
				expand = false
			}
		}
		args = args[1:]
	}

	out := strings.Join(args, " ")
	stop := false
	if expand {
		out, stop = expandEscapes(out, escEcho)
	}
	if newline && !stop {
		out += "\n"
	}
	_, err := io.WriteString(hc.Stdout, out)
	return err
}
