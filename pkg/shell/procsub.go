package shell

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/afero"
)

// fifoNamePrefix is the base-name prefix mvdan.cc/sh gives the FIFOs it
// creates for process substitution, "<(cmd)" and ">(cmd)".
const fifoNamePrefix = "sh-interp-"

// procSubFIFOs returns the process-substitution FIFOs named in args. The
// interpreter creates them on the host, in $TMPDIR (as the runner saw it at
// start) or os.TempDir, and hands their paths to the command as arguments; a
// plugin that only sees the virtual FS could not open them.
//
// A path qualifies only if it sits directly in that directory, carries the
// interpreter's prefix and is a named pipe right now, so a script cannot use
// this to reach any other host file.
func (s *Shell) procSubFIFOs(args []string) map[string]bool {
	tempDir := os.TempDir()
	if dir := s.runner.Env.Get("TMPDIR").String(); filepath.IsAbs(dir) {
		tempDir = dir
	}
	tempDir = filepath.Clean(tempDir)

	var fifos map[string]bool
	for _, arg := range args[1:] {
		if !strings.Contains(arg, fifoNamePrefix) {
			continue
		}
		path := filepath.Clean(arg)
		if filepath.Dir(path) != tempDir || !strings.HasPrefix(filepath.Base(path), fifoNamePrefix) {
			continue
		}
		if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
			continue
		}
		if fifos == nil {
			fifos = make(map[string]bool)
		}
		fifos[path] = true
	}
	return fifos
}

// fifoFs is the virtual FS plus a fixed set of host FIFOs from process
// substitution. Opening or stat-ing one of those paths goes to the host;
// everything else, including every write that is not to one of them, stays
// in the virtual FS.
type fifoFs struct {
	afero.Fs
	fifos map[string]bool
}

func (f fifoFs) Open(name string) (afero.File, error) {
	if f.fifos[filepath.Clean(name)] {
		return os.Open(name)
	}
	return f.Fs.Open(name)
}

func (f fifoFs) OpenFile(name string, flag int, perm os.FileMode) (afero.File, error) {
	if f.fifos[filepath.Clean(name)] {
		// The FIFO already exists; never let a flag create or truncate a
		// host file in its place.
		return os.OpenFile(name, flag&^(os.O_CREATE|os.O_EXCL|os.O_TRUNC), 0)
	}
	return f.Fs.OpenFile(name, flag, perm)
}

func (f fifoFs) Create(name string) (afero.File, error) {
	if f.fifos[filepath.Clean(name)] {
		return os.OpenFile(name, os.O_WRONLY, 0)
	}
	return f.Fs.Create(name)
}

func (f fifoFs) Stat(name string) (os.FileInfo, error) {
	if f.fifos[filepath.Clean(name)] {
		return os.Stat(name)
	}
	return f.Fs.Stat(name)
}
