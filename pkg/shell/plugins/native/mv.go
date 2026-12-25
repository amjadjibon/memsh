package native

import (
	"context"
	"fmt"
	"path"

	"github.com/amjadjibon/memsh/pkg/shell/plugins"
	"github.com/spf13/afero"
)

type MvPlugin struct{}

func (MvPlugin) Name() string                                 { return "mv" }
func (MvPlugin) Description() string                          { return "move or rename files" }
func (MvPlugin) Usage() string                                { return "mv <src> <dst>" }
func (MvPlugin) Run(ctx context.Context, args []string) error { return runMv(ctx, args) }

func runMv(ctx context.Context, args []string) error {
	sc := plugins.ShellCtx(ctx)
	if len(args) < 3 {
		return fmt.Errorf("mv: missing destination file operand")
	}
	dst := args[len(args)-1]
	sources := args[1 : len(args)-1]
	for _, src := range sources {
		p, err := resolveTransfer(sc, src, dst, len(sources) > 1)
		if err != nil {
			return fmt.Errorf("mv: %w", err)
		}
		if base := path.Base(src); base == "." || base == ".." {
			return fmt.Errorf("mv: cannot move '%s': Device or resource busy", src)
		}
		if p.target != nil && p.target.IsDir() {
			empty, err := afero.IsEmpty(sc.FS, p.to)
			if err != nil {
				return err
			}
			if !empty {
				return fmt.Errorf("mv: cannot move '%s' to '%s': Directory not empty", src, p.to)
			}
		}
		if err := sc.FS.Rename(p.from, p.to); err != nil {
			return fmt.Errorf("mv: cannot move '%s' to '%s': %w", src, dst, err)
		}
	}
	return nil
}
