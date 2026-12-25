// Package vpath validates shell operands against the virtual filesystem.
package vpath

import (
	"errors"
	"io/fs"
	"path"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/spf13/afero"
)

// Mode controls whether the final component may be missing.
type Mode uint8

const (
	Existing Mode = iota
	CreateFile
	CreateDir
)

// Resolve returns an absolute path and its metadata (nil for a new entry).
// Check directories before joining the next component: cleaning the whole
// operand would lose both the "missing" in missing/../file and a trailing
// slash. MemMapFs otherwise creates missing parents even for ordinary writes.
func Resolve(fsys afero.Fs, cwd, name string, mode Mode) (string, fs.FileInfo, error) {
	if name == "" {
		return "", nil, syscall.ENOENT
	}
	name = filepath.ToSlash(name)
	abs := filepath.ToSlash(cwd)
	if path.IsAbs(name) {
		abs = "/"
	}
	rest := strings.Trim(name, "/")
	for rest != "" {
		if abs != "/" {
			dir, err := fsys.Stat(abs)
			if err != nil {
				return "", nil, cause(err)
			}
			if !dir.IsDir() {
				return "", nil, syscall.ENOTDIR
			}
		}
		part, tail, _ := strings.Cut(rest, "/")
		abs = path.Join(abs, part)
		rest = strings.TrimLeft(tail, "/")
	}
	info, err := fsys.Stat(abs)
	trailing := strings.HasSuffix(name, "/")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) && (mode == CreateDir || mode == CreateFile && !trailing) {
			return abs, nil, nil
		}
		return "", nil, cause(err)
	}
	if trailing && !info.IsDir() {
		return "", nil, syscall.ENOTDIR
	}
	return abs, info, nil
}

// The caller supplies the operation and the original (uncleaned) operand.
func cause(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return syscall.ENOENT
	}
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		return pe.Err
	}
	return err
}
