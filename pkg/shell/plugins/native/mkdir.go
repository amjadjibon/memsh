package native

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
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
		var name string
		var err error
		if parents {
			name, err = mkdirParents(sc, dir, perm, created)
		} else {
			name, err = dir, mkdirOne(sc, dir, perm)
			if err == nil {
				created(dir)
			}
		}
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

// mkdirOne makes dir, whose parent must already be a directory and which
// must not exist. afero's Mkdir checks neither the parent nor, for a file,
// the name itself, and MemMapFs quietly creates missing parents.
func mkdirOne(sc plugins.ShellContext, dir string, perm os.FileMode) error {
	abs := sc.ResolvePath(dir)
	if _, err := sc.FS.Stat(abs); err == nil {
		return fs.ErrExist
	}
	parent, err := sc.FS.Stat(path.Dir(abs))
	if err != nil {
		return err
	}
	if !parent.IsDir() {
		return syscall.ENOTDIR
	}
	return sc.FS.Mkdir(abs, perm)
}

// mkdirParents is mkdir -p: it makes each missing directory along dir,
// naming it by the operand's text up to that component as GNU mkdir does
// in -v output and errors. An existing directory is fine; an existing
// file is "File exists" at the end of the path and "Not a directory"
// before it. Parents get 0755 and only dir itself gets perm. On failure it
// returns the name of the component that failed.
func mkdirParents(sc plugins.ShellContext, dir string, perm os.FileMode, created func(string)) (string, error) {
	end := len(strings.TrimRight(dir, "/"))
	for i := 0; i <= end; i++ {
		if i < end && (dir[i] != '/' || i == 0 || dir[i-1] == '/') {
			continue
		}
		name, last := dir[:i], i == end
		if last {
			name = dir
		}
		abs := sc.ResolvePath(name)
		if info, err := sc.FS.Stat(abs); err == nil {
			switch {
			case info.IsDir():
				continue
			case last:
				return name, fs.ErrExist
			default:
				return name, syscall.ENOTDIR
			}
		}
		mode := os.FileMode(0o755)
		if last {
			mode = perm
		}
		if err := sc.FS.Mkdir(abs, mode); err != nil {
			return name, err
		}
		created(name)
	}
	return dir, nil
}
