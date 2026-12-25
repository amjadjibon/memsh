package native

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"

	"github.com/amjadjibon/memsh/pkg/shell/plugins"
	"mvdan.cc/sh/v3/interp"
)

type MkdirPlugin struct{}

func (MkdirPlugin) Name() string                                 { return "mkdir" }
func (MkdirPlugin) Description() string                          { return "create directories" }
func (MkdirPlugin) Usage() string                                { return "mkdir [-p] [-v] [-m mode] <dir>..." }
func (MkdirPlugin) Run(ctx context.Context, args []string) error { return runMkdir(ctx, args) }

func runMkdir(ctx context.Context, args []string) error {
	hc := interp.HandlerCtx(ctx)
	sc := plugins.ShellCtx(ctx)
	verbose, parents := false, false
	var perm os.FileMode = 0o755
	var dirs []string
	for i := 1; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			dirs = append(dirs, args[i+1:]...)
			break
		}
		if a == "" || a[0] != '-' {
			dirs = append(dirs, a)
			continue
		}
		if a == "-m" || a == "--mode" {
			if i+1 >= len(args) {
				return fmt.Errorf("mkdir: missing operand for -m")
			}
			i++
			v, err := strconv.ParseUint(args[i], 8, 32)
			if err != nil {
				return fmt.Errorf("mkdir: invalid mode '%s'", args[i])
			}
			perm = os.FileMode(v)
			continue
		}
		if a == "--parents" {
			parents = true
			continue
		}
		if a == "--verbose" {
			verbose = true
			continue
		}
		unknown := ""
		for _, c := range a[1:] {
			switch c {
			case 'p':
				parents = true
			case 'v':
				verbose = true
			default:
				unknown += string(c)
			}
		}
		if unknown != "" {
			return fmt.Errorf("mkdir: invalid option -- '%s'", unknown)
		}
	}
	if len(dirs) == 0 {
		return fmt.Errorf("mkdir: missing operand")
	}
	// Like GNU mkdir: report each operand that cannot be made and go on,
	// exiting 1 if any failed.
	created := func(name string) {
		if verbose {
			fmt.Fprintf(hc.Stdout, "mkdir: created directory '%s'\n", name)
		}
	}
	failed := false
	for _, dir := range dirs {
		name, err := mkdirPath(sc, dir, perm, parents, created)
		if err != nil {
			fmt.Fprintf(hc.Stderr, "mkdir: cannot create directory '%s': %s\n", name, fsErrText(err))
			failed = true
		}
	}
	if failed {
		return interp.ExitStatus(1)
	}
	return nil
}

// mkdirPath examines each component before ResolvePath can clean it away.
// In particular, missing/../x still requires missing to be a directory.
// With -p, report the failing component and create intermediate directories
// with the default mode. Plain mkdir always reports the original operand.
func mkdirPath(sc plugins.ShellContext, dir string, perm os.FileMode, parents bool, created func(string)) (string, error) {
	if dir == "" {
		return dir, fs.ErrNotExist
	}
	// A virtual working directory can be missing (WithCwd, or after rm).
	// MemMapFs.Mkdir would silently recreate it for a relative operand.
	if !parents && dir[0] != '/' {
		info, err := sc.FS.Stat(sc.Cwd)
		if err != nil {
			return dir, err
		}
		if !info.IsDir() {
			return dir, syscall.ENOTDIR
		}
	}
	end := len(strings.TrimRight(dir, "/"))
	for i := 0; i <= end; i++ {
		if i < end && (dir[i] != '/' || i == 0 || dir[i-1] == '/') {
			continue
		}
		name, last := dir[:i], i == end
		if last {
			name = dir
		}
		report := name
		if !parents {
			report = dir
		}
		abs := sc.ResolvePath(name)
		info, err := sc.FS.Stat(abs)
		if err == nil {
			if last && (!parents || !info.IsDir()) {
				return report, fs.ErrExist
			}
			if !info.IsDir() {
				return report, syscall.ENOTDIR
			}
			continue
		}
		if !errors.Is(err, fs.ErrNotExist) || (!parents && !last) {
			return report, err
		}
		mode := os.FileMode(0o755)
		if last {
			mode = perm
		}
		if err := sc.FS.Mkdir(abs, mode); err != nil {
			if parents && errors.Is(err, fs.ErrExist) {
				if info, e := sc.FS.Stat(abs); e == nil && info.IsDir() {
					continue
				}
			}
			return report, err
		}
		created(name)
	}
	return dir, nil
}
