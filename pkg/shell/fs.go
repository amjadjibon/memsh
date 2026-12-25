package shell

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/afero"
	"mvdan.cc/sh/v3/interp"
)

// openHandler intercepts file opens (like redirects) to route them to MemMapFs.
// Every error is returned as an *os.PathError: mvdan.cc/sh prints those and
// sets status 1, but halts the whole script on any other error, such as a
// refused URL or an exceeded session quota.
func (s *Shell) openHandler(ctx context.Context, path string, flag int, perm os.FileMode) (io.ReadWriteCloser, error) {
	f, err := s.open(ctx, path, flag, perm)
	if err != nil {
		var pe *os.PathError
		if !errors.As(err, &pe) {
			err = &os.PathError{Op: "open", Path: path, Err: err}
		}
		return nil, err
	}
	return f, nil
}

func (s *Shell) open(ctx context.Context, path string, flag int, perm os.FileMode) (io.ReadWriteCloser, error) {
	// Intercept URL reads before path resolution. filepath.Join/Clean would
	// mangle "http://host/path" into "/http:/host/path", so we must check first.
	if strings.HasPrefix(path, "https://") || strings.HasPrefix(path, "http://") {
		if flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND) != 0 {
			return nil, errors.New("cannot open URL for writing: " + path)
		}
		data, err := sourceURL(ctx, path, s.networkDialer)
		if err != nil {
			return nil, err
		}
		return &urlReadCloser{bytes.NewReader(data)}, nil
	}

	return devFs{Fs: s.fs}.OpenFile(s.handlerPath(ctx, path), flag, perm)
}

const (
	devDir  = "/dev"
	devNull = "/dev/null"
)

// devFs is the virtual FS with the device files a shell provides on top:
// /dev/null, the /dev directory holding it, and the process substitutions
// (/dev/fd/N) a command was handed in its arguments. The interpreter's file handlers and every plugin's sc.FS
// go through it, so "> /dev/null", "cat /dev/null", "tee /dev/null" and
// "[ -c /dev/null ]" agree. Without it a plugin writing /dev/null created a
// real file that kept the output and counted against the session quota.
// Everything else goes to the virtual FS.
type devFs struct {
	afero.Fs
	substs map[string]*procSubst
}

func (f devFs) Open(name string) (afero.File, error) {
	switch dir := filepath.Clean(name); dir {
	case devNull:
		return nullDevice{}, nil
	case "/", devDir:
		return f.openDir(dir)
	}
	if p := f.substs[name]; p != nil {
		return p.openConsumer(), nil
	}
	return f.Fs.Open(name)
}

func (f devFs) OpenFile(name string, flag int, perm os.FileMode) (afero.File, error) {
	switch dir := filepath.Clean(name); dir {
	case devNull:
		return nullDevice{}, nil
	case "/", devDir:
		if flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND) != 0 {
			return nil, &os.PathError{Op: "open", Path: name, Err: syscall.EISDIR}
		}
		return f.openDir(dir)
	}
	if p := f.substs[name]; p != nil {
		return p.openConsumer(), nil
	}
	return f.Fs.OpenFile(name, flag, perm)
}

func (f devFs) Create(name string) (afero.File, error) {
	return f.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o666)
}

func (f devFs) Stat(name string) (os.FileInfo, error) {
	switch filepath.Clean(name) {
	case devNull:
		return nullInfo{}, nil
	case devDir:
		if info, err := f.Fs.Stat(devDir); err == nil {
			return info, nil
		}
		return devDirInfo{}, nil
	}
	if p := f.substs[name]; p != nil {
		return pipeInfo{name: p.path}, nil
	}
	return f.Fs.Stat(name)
}

// nullDevice is an open /dev/null: reads hit EOF and writes are discarded.
type nullDevice struct{}

func (nullDevice) Read([]byte) (int, error)               { return 0, io.EOF }
func (nullDevice) ReadAt([]byte, int64) (int, error)      { return 0, io.EOF }
func (nullDevice) Write(p []byte) (int, error)            { return len(p), nil }
func (nullDevice) WriteAt(p []byte, _ int64) (int, error) { return len(p), nil }
func (nullDevice) WriteString(s string) (int, error)      { return len(s), nil }
func (nullDevice) Seek(int64, int) (int64, error)         { return 0, nil }
func (nullDevice) Truncate(int64) error                   { return nil }
func (nullDevice) Sync() error                            { return nil }
func (nullDevice) Close() error                           { return nil }
func (nullDevice) Name() string                           { return devNull }
func (nullDevice) Stat() (os.FileInfo, error)             { return nullInfo{}, nil }
func (nullDevice) Readdir(int) ([]os.FileInfo, error)     { return nil, syscall.ENOTDIR }
func (nullDevice) Readdirnames(int) ([]string, error)     { return nil, syscall.ENOTDIR }

type nullInfo struct{}

func (nullInfo) Name() string       { return "null" }
func (nullInfo) Size() int64        { return 0 }
func (nullInfo) Mode() fs.FileMode  { return fs.ModeDevice | fs.ModeCharDevice | 0o666 }
func (nullInfo) ModTime() time.Time { return time.Time{} }
func (nullInfo) IsDir() bool        { return false }
func (nullInfo) Sys() any           { return nil }

// openDir merges virtual entries into a snapshot of the backing directory.
// Listing / must not create /dev in the backing FS or charge it to a quota.
func (f devFs) openDir(dir string) (afero.File, error) {
	var entries []os.FileInfo
	var info os.FileInfo = devDirInfo{}
	d, err := f.Fs.Open(dir)
	if err == nil {
		defer d.Close()
		info, err = d.Stat()
		if err != nil {
			return nil, err
		}
		entries, err = d.Readdir(-1)
		if err != nil {
			return nil, err
		}
	} else if dir != devDir || !os.IsNotExist(err) {
		return nil, err
	}
	if dir == "/" {
		if !slices.ContainsFunc(entries, func(i os.FileInfo) bool { return i.Name() == "dev" }) {
			entries = append(entries, devDirInfo{})
		}
	} else {
		// The virtual device also shadows a backing file named null.
		entries = slices.DeleteFunc(entries, func(i os.FileInfo) bool { return i.Name() == "null" })
		entries = append(entries, nullInfo{})
	}
	slices.SortFunc(entries, func(a, b os.FileInfo) int { return strings.Compare(a.Name(), b.Name()) })
	return &virtualDir{name: dir, info: info, entries: entries}, nil
}

type virtualDir struct {
	name    string
	info    os.FileInfo
	entries []os.FileInfo
	pos     int
}

func (d *virtualDir) Readdir(n int) ([]os.FileInfo, error) {
	rest := d.entries[d.pos:]
	if n <= 0 {
		d.pos = len(d.entries)
		return rest, nil
	}
	if len(rest) == 0 {
		return nil, io.EOF
	}
	rest = rest[:min(n, len(rest))]
	d.pos += len(rest)
	return rest, nil
}

func (d *virtualDir) Readdirnames(n int) ([]string, error) {
	infos, err := d.Readdir(n)
	names := make([]string, len(infos))
	for i, info := range infos {
		names[i] = info.Name()
	}
	return names, err
}

func (d *virtualDir) Seek(offset int64, whence int) (int64, error) {
	if offset == 0 && whence == io.SeekStart {
		d.pos = 0
		return 0, nil
	}
	return 0, d.isDir("seek")
}

func (d *virtualDir) isDir(op string) error {
	return &os.PathError{Op: op, Path: d.name, Err: syscall.EISDIR}
}

func (d *virtualDir) Read([]byte) (int, error)           { return 0, d.isDir("read") }
func (d *virtualDir) ReadAt([]byte, int64) (int, error)  { return 0, d.isDir("read") }
func (d *virtualDir) Write([]byte) (int, error)          { return 0, d.isDir("write") }
func (d *virtualDir) WriteAt([]byte, int64) (int, error) { return 0, d.isDir("write") }
func (d *virtualDir) WriteString(string) (int, error)    { return 0, d.isDir("write") }
func (d *virtualDir) Truncate(int64) error               { return d.isDir("truncate") }
func (d *virtualDir) Sync() error                        { return nil }
func (d *virtualDir) Close() error                       { return nil }
func (d *virtualDir) Name() string                       { return d.name }
func (d *virtualDir) Stat() (os.FileInfo, error)         { return d.info, nil }

type devDirInfo struct{}

func (devDirInfo) Name() string       { return "dev" }
func (devDirInfo) Size() int64        { return 0 }
func (devDirInfo) Mode() fs.FileMode  { return fs.ModeDir | 0o755 }
func (devDirInfo) ModTime() time.Time { return time.Time{} }
func (devDirInfo) IsDir() bool        { return true }
func (devDirInfo) Sys() any           { return nil }

// handlerPath turns a path the interpreter hands to a file handler into a
// virtual absolute path. A relative path is resolved against the directory
// of the command being run, not s.cwd, which only advances when Run returns
// and so is stale after a cd earlier in the same script or in a subshell.
func (s *Shell) handlerPath(ctx context.Context, path string) string {
	if !filepath.IsAbs(path) {
		return filepath.Join(s.commandDir(interp.HandlerCtx(ctx).Dir), path)
	}
	return path
}

// urlReadCloser wraps a bytes.Reader as an io.ReadWriteCloser.
// Writes are rejected; the URL content was fetched at open time.
type urlReadCloser struct{ *bytes.Reader }

func (urlReadCloser) Write(_ []byte) (int, error) { return 0, errors.New("read-only: URL source") }
func (urlReadCloser) Close() error                { return nil }

// resolvePath resolves a path relative to the current working directory.
func (s *Shell) resolvePath(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(s.cwd, path)
}
