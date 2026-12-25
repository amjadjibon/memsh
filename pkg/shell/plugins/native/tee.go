package native

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/amjadjibon/memsh/pkg/shell/plugins"
	"github.com/spf13/afero"
	"mvdan.cc/sh/v3/interp"
)

type TeePlugin struct{}

func (TeePlugin) Name() string                                 { return "tee" }
func (TeePlugin) Description() string                          { return "read stdin; write to stdout and files" }
func (TeePlugin) Usage() string                                { return "tee [-a] [file]..." }
func (TeePlugin) Run(ctx context.Context, args []string) error { return runTee(ctx, args) }

func runTee(ctx context.Context, args []string) error {
	hc := interp.HandlerCtx(ctx)
	sc := plugins.ShellCtx(ctx)

	appendMode := false
	var targets []string

	endOfFlags := false
	for i := 1; i < len(args); i++ {
		a := args[i]
		if endOfFlags || a == "" || a[0] != '-' {
			targets = append(targets, a)
			continue
		}
		if a == "--" {
			endOfFlags = true
			continue
		}
		if a == "--append" {
			appendMode = true
			continue
		}
		unknown := ""
		for _, c := range a[1:] {
			switch c {
			case 'a':
				appendMode = true
			default:
				unknown += string(c)
			}
		}
		if unknown != "" {
			return fmt.Errorf("tee: invalid option -- '%s'", unknown)
		}
	}

	flags := os.O_WRONLY | os.O_CREATE
	if appendMode {
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
	}
	writers := []io.Writer{hc.Stdout}
	var toClose []io.Closer
	failed := false
	for _, t := range targets {
		absPath, err := resolveOutputPath(sc, t)
		var f afero.File
		if err == nil {
			f, err = sc.FS.OpenFile(absPath, flags, defaultFileMode)
		}
		if err != nil {
			// A bad destination does not stop stdout or the remaining files.
			fmt.Fprintf(hc.Stderr, "tee: %s: %s\n", t, fsErrText(err))
			failed = true
			continue
		}
		writers = append(writers, f)
		toClose = append(toClose, f)
	}
	defer func() {
		for _, c := range toClose {
			c.Close()
		}
	}()

	_, err := copyWithContext(ctx, io.MultiWriter(writers...), hc.Stdin)
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		return err
	}
	if failed {
		return interp.ExitStatus(1)
	}
	return nil
}
