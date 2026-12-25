package native

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/amjadjibon/memsh/pkg/shell/internal/vpath"
	"github.com/amjadjibon/memsh/pkg/shell/plugins"
)

type TouchPlugin struct{}

func (TouchPlugin) Name() string                                 { return "touch" }
func (TouchPlugin) Description() string                          { return "create or update file timestamps" }
func (TouchPlugin) Usage() string                                { return "touch [-c] [-r ref] <file>..." }
func (TouchPlugin) Run(ctx context.Context, args []string) error { return runTouch(ctx, args) }

func runTouch(ctx context.Context, args []string) error {
	sc := plugins.ShellCtx(ctx)
	noCreate := false
	reference := ""
	hasReference := false
	var targets []string
	for i := 1; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			targets = append(targets, args[i+1:]...)
			break
		}
		if a == "" || a[0] != '-' || a == "-" {
			targets = append(targets, a)
			continue
		}
		if a == "-r" {
			if i+1 >= len(args) {
				return fmt.Errorf("touch: missing operand for -r")
			}
			i++
			reference = args[i]
			hasReference = true
			continue
		}
		unknown := ""
		for _, c := range a[1:] {
			switch c {
			case 'c':
				noCreate = true
			default:
				unknown += string(c)
			}
		}
		if unknown != "" {
			return fmt.Errorf("touch: invalid option -- '%s'", unknown)
		}
	}
	if len(targets) == 0 {
		return fmt.Errorf("touch: missing file operand")
	}
	stamp := time.Now()
	if hasReference {
		_, refInfo, err := vpath.Resolve(sc.FS, sc.Cwd, reference, vpath.Existing)
		if err != nil {
			return fmt.Errorf("touch: cannot stat '%s': %s", reference, fsErrText(err))
		}
		stamp = refInfo.ModTime()
	}
	mode := vpath.CreateFile
	if noCreate {
		mode = vpath.Existing
	}
	for _, target := range targets {
		abs, info, err := vpath.Resolve(sc.FS, sc.Cwd, target, mode)
		if noCreate && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("touch: cannot touch '%s': %s", target, fsErrText(err))
		}
		if info == nil {
			// Never truncate a file created between the lookup and open.
			f, err := sc.FS.OpenFile(abs, os.O_CREATE|os.O_WRONLY, defaultFileMode)
			if err != nil {
				return fmt.Errorf("touch: cannot touch '%s': %w", target, err)
			}
			if err := f.Close(); err != nil {
				return fmt.Errorf("touch: cannot touch '%s': %w", target, err)
			}
		}
		if err := sc.FS.Chtimes(abs, stamp, stamp); err != nil {
			return fmt.Errorf("touch: cannot touch '%s': %w", target, err)
		}
	}
	return nil
}
