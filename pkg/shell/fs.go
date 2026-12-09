package shell

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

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

	absPath := s.handlerPath(ctx, path)
	if absPath == devNull {
		return nullDevice{}, nil
	}
	f, err := s.fs.OpenFile(absPath, flag, perm)
	return f, err
}

const devNull = "/dev/null"

// nullDevice is /dev/null for redirects: reads hit EOF and writes are
// discarded. Without it "> /dev/null" created a real file that kept the
// output and counted against the session's byte quota.
type nullDevice struct{}

func (nullDevice) Read([]byte) (int, error)    { return 0, io.EOF }
func (nullDevice) Write(p []byte) (int, error) { return len(p), nil }
func (nullDevice) Close() error                { return nil }

// handlerPath turns a path the interpreter hands to a file handler into a
// virtual absolute path. A relative path is resolved against the directory
// of the command being run, not s.cwd, which only advances when Run returns
// and so is stale after a cd earlier in the same script or in a subshell.
func (s *Shell) handlerPath(ctx context.Context, path string) string {
	if !filepath.IsAbs(path) {
		return filepath.Join(s.virtualDir(interp.HandlerCtx(ctx).Dir), path)
	}
	// The interpreter builds absolute paths from its own directory, which is
	// a host temp dir standing in for the virtual start directory when that
	// does not exist on the host (see virtualDir).
	if s.realCwd != s.startCwd && s.startCwd != "" {
		if rel, ok := strings.CutPrefix(path, s.realCwd); ok && (rel == "" || rel[0] == '/') {
			return filepath.Join(s.startCwd, rel)
		}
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
