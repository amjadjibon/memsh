package native

import (
	"context"
	"fmt"
	"strings"

	"github.com/amjadjibon/memsh/pkg/shell/plugins"
	"mvdan.cc/sh/v3/interp"
)

type PwdPlugin struct{}

func (PwdPlugin) Name() string                                 { return "pwd" }
func (PwdPlugin) Description() string                          { return "print working directory" }
func (PwdPlugin) Usage() string                                { return "pwd [-LP]" }
func (PwdPlugin) Run(ctx context.Context, args []string) error { return runPwd(ctx, args) }

// runPwd prints the virtual cwd. The virtual filesystem has no symlinks, so
// -P (physical) and -L (logical) print the same path.
func runPwd(ctx context.Context, args []string) error {
	for _, a := range args[1:] {
		if a == "--" {
			break
		}
		if len(a) < 2 || a[0] != '-' {
			continue
		}
		if bad := strings.Trim(a[1:], "LP"); bad != "" {
			return fmt.Errorf("invalid option -- '%s'", bad)
		}
	}
	_, err := fmt.Fprintln(interp.HandlerCtx(ctx).Stdout, plugins.ShellCtx(ctx).Cwd)
	return err
}
