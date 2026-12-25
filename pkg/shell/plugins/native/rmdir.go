package native

import (
	"context"
	"fmt"

	"github.com/amjadjibon/memsh/pkg/shell/plugins"
	"mvdan.cc/sh/v3/interp"
)

type RmdirPlugin struct{}

func (RmdirPlugin) Name() string                                 { return "rmdir" }
func (RmdirPlugin) Description() string                          { return "remove empty directories" }
func (RmdirPlugin) Usage() string                                { return "rmdir <dir>..." }
func (RmdirPlugin) Run(ctx context.Context, args []string) error { return runRmdir(ctx, args) }

func runRmdir(ctx context.Context, args []string) error {
	hc := interp.HandlerCtx(ctx)
	sc := plugins.ShellCtx(ctx)
	if len(args) < 2 {
		return fmt.Errorf("rmdir: missing operand")
	}
	for _, target := range args[1:] {
		absPath, info, err := resolveRemoval(sc, target)
		if err != nil {
			return fmt.Errorf("rmdir: cannot remove '%s': %s", target, fsErrText(err))
		}
		if !info.IsDir() {
			return fmt.Errorf("rmdir: cannot remove '%s': Not a directory", target)
		}
		if err := removeEmptyDir(sc.FS, absPath); err != nil {
			return fmt.Errorf("rmdir: cannot remove '%s': %s", target, fsErrText(err))
		}
		if len(args) > 2 {
			fmt.Fprintf(hc.Stdout, "rmdir: removing directory, '%s'\n", target)
		}
	}
	return nil
}
