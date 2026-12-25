package native

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/amjadjibon/memsh/pkg/shell/plugins"
	"mvdan.cc/sh/v3/interp"
)

type LsPlugin struct{}

func (LsPlugin) Name() string                                 { return "ls" }
func (LsPlugin) Description() string                          { return "list directory contents" }
func (LsPlugin) Usage() string                                { return "ls [-l] [-a] [-d] [-R] [path]..." }
func (LsPlugin) Run(ctx context.Context, args []string) error { return runLs(ctx, args) }

func runLs(ctx context.Context, args []string) error {
	hc := interp.HandlerCtx(ctx)
	sc := plugins.ShellCtx(ctx)
	longFormat, showAll, recursive, dirsAsFiles := false, false, false, false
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
		switch a {
		case "--format=long":
			longFormat = true
			continue
		case "--all":
			showAll = true
			continue
		case "--recursive":
			recursive = true
			continue
		case "--directory":
			dirsAsFiles = true
			continue
		}
		unknown := ""
		for _, c := range a[1:] {
			switch c {
			case 'l':
				longFormat = true
			case 'a':
				showAll = true
			case 'R':
				recursive = true
			case 'd':
				dirsAsFiles = true
			default:
				unknown += string(c)
			}
		}
		if unknown != "" {
			return fmt.Errorf("ls: invalid option -- '%s'", unknown)
		}
	}
	if len(targets) == 0 {
		targets = []string{"."}
	}

	entry := func(name string, info os.FileInfo) {
		if longFormat && info != nil {
			fmt.Fprintf(hc.Stdout, "%s  %8d  %s  %s\n", modeString(info.Mode()), info.Size(), info.ModTime().Format("Jan 02 15:04"), name)
		} else {
			fmt.Fprintln(hc.Stdout, name)
		}
	}

	// Like GNU ls: report each missing operand and go on, exiting 2 if any
	// could not be listed; print the files named as operands first, as
	// given, then each directory, headed by its name when there is more than
	// one operand or -R. With -d a directory is listed like a file, by
	// the name it was given, and -R has nothing to descend into.
	failed := false
	type operand struct {
		name string
		info os.FileInfo
	}
	var files, dirs []operand
	for _, target := range targets {
		var info os.FileInfo
		var err error
		if target == "" {
			err = os.ErrNotExist
		} else {
			info, err = sc.FS.Stat(sc.ResolvePath(target))
			if err == nil && strings.HasSuffix(target, "/") && !info.IsDir() {
				err = syscall.ENOTDIR
			}
		}
		if err != nil {
			fmt.Fprintf(hc.Stderr, "ls: cannot access '%s': %s\n", target, fsErrText(err))
			failed = true
			continue
		}
		if info.IsDir() && !dirsAsFiles {
			dirs = append(dirs, operand{target, info})
		} else {
			files = append(files, operand{target, info})
		}
	}
	byName := func(ops []operand) {
		sort.SliceStable(ops, func(i, j int) bool { return ops[i].name < ops[j].name })
	}
	byName(files)
	byName(dirs)
	for _, f := range files {
		entry(f.name, f.info)
	}

	headers := len(targets) > 1 || recursive
	printed := len(files) > 0
	var listDir func(dir string)
	listDir = func(dir string) {
		if printed {
			fmt.Fprintln(hc.Stdout)
		}
		printed = true
		if headers {
			fmt.Fprintf(hc.Stdout, "%s:\n", dir)
		}
		absDir := sc.ResolvePath(dir)
		f, err := sc.FS.Open(absDir)
		if err != nil {
			fmt.Fprintf(hc.Stderr, "ls: cannot open directory '%s': %s\n", dir, fsErrText(err))
			failed = true
			return
		}
		names, err := f.Readdirnames(-1)
		f.Close()
		if err != nil {
			fmt.Fprintf(hc.Stderr, "ls: reading directory '%s': %s\n", dir, fsErrText(err))
			failed = true
			return
		}
		sort.Strings(names)
		var subdirs []string
		for _, name := range names {
			if !showAll && strings.HasPrefix(name, ".") {
				continue
			}
			info, err := sc.FS.Stat(filepath.Join(absDir, name))
			if err != nil {
				info = nil
			}
			entry(name, info)
			if recursive && info != nil && info.IsDir() {
				subdirs = append(subdirs, name)
			}
		}
		for _, name := range subdirs {
			// "." lists as "./b", and "a/" as "a/b", as in GNU ls.
			if strings.HasSuffix(dir, "/") {
				listDir(dir + name)
			} else {
				listDir(dir + "/" + name)
			}
		}
	}
	for _, d := range dirs {
		listDir(d.name)
	}
	if failed {
		return interp.ExitStatus(2)
	}
	return nil
}
