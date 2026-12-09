package session

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/spf13/afero"
)

// ErrQuotaExceeded is returned by a QuotaFs write that would take the
// filesystem past its byte or file limit.
var ErrQuotaExceeded = errors.New("session filesystem quota exceeded")

// QuotaFs wraps an afero.Fs and enforces Limits.MaxBytes / Limits.MaxFiles
// as data is written, instead of after a command has finished. Usage is
// measured once when the wrapper is created and then tracked incrementally.
//
// Every entry, file or directory, counts as one file and is charged
// entryCost bytes for its path and bookkeeping on top of its content, the
// same way Limits.ValidateFS measures a filesystem. Otherwise empty files,
// directories and long names would hold memory the quota never sees.
type QuotaFs struct {
	afero.Fs
	maxBytes int64
	maxFiles int

	mu    sync.Mutex
	bytes int64
	files int
}

// entryOverhead approximates what an in-memory filesystem keeps per entry
// besides its path and content (file record, map slots, directory link).
const entryOverhead = 128

// entryCost is the byte charge for one entry at path, excluding content.
func entryCost(path string) int64 {
	return entryOverhead + int64(len(cleanPath(path)))
}

func cleanPath(path string) string {
	path = filepath.Clean(path)
	if path == "." || path == ".." {
		return "/"
	}
	return path
}

// treeUsage counts every entry under root (root included unless it is "/")
// with its entry cost and, for regular files, its size.
func treeUsage(fs afero.Fs, root string) (files int, bytes int64, err error) {
	err = afero.Walk(fs, root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if cleanPath(path) == "/" {
			return nil
		}
		files++
		bytes += entryCost(path)
		if !info.IsDir() {
			bytes += info.Size()
		}
		return nil
	})
	return files, bytes, err
}

// WrapFS returns fs wrapped in a QuotaFs when l has filesystem limits, and fs
// unchanged otherwise.
func (l Limits) WrapFS(fs afero.Fs) (afero.Fs, error) {
	if !l.HasFSLimits() {
		return fs, nil
	}
	files, bytes, err := fsUsage(fs)
	if err != nil {
		return nil, err
	}
	return &QuotaFs{Fs: fs, maxBytes: l.MaxBytes, maxFiles: l.MaxFiles, bytes: bytes, files: files}, nil
}

// Usage reports the tracked entry count and byte total.
func (q *QuotaFs) Usage() (files int, bytes int64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.files, q.bytes
}

func (q *QuotaFs) Name() string { return "QuotaFs(" + q.Fs.Name() + ")" }

// reserve accounts for a change of dBytes bytes and dFiles files, failing
// (and changing nothing) if a growth would exceed a limit.
func (q *QuotaFs) reserve(dBytes int64, dFiles int) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if dBytes > 0 && q.maxBytes > 0 && q.bytes+dBytes > q.maxBytes {
		return fmt.Errorf("%w: %d bytes (max %d)", ErrQuotaExceeded, q.bytes+dBytes, q.maxBytes)
	}
	if dFiles > 0 && q.maxFiles > 0 && q.files+dFiles > q.maxFiles {
		return fmt.Errorf("%w: %d files (max %d)", ErrQuotaExceeded, q.files+dFiles, q.maxFiles)
	}
	q.bytes += dBytes
	q.files += dFiles
	return nil
}

// entryUsage returns what the single entry at name is charged (its entry
// cost plus, for a regular file, its size) and whether it exists.
func (q *QuotaFs) entryUsage(name string) (bytes int64, exists bool) {
	info, err := q.Fs.Stat(name)
	if err != nil {
		return 0, false
	}
	bytes = entryCost(name)
	if !info.IsDir() {
		bytes += info.Size()
	}
	return bytes, true
}

// createEntries runs op, which creates name and, as the in-memory
// filesystem does, any missing parent directories, charging an entry for
// each path that does not exist yet.
func (q *QuotaFs) createEntries(op, name string, create func() error) error {
	var files int
	var bytes int64
	for p := cleanPath(name); p != "/"; p = filepath.Dir(p) {
		if _, err := q.Fs.Stat(p); err == nil {
			break
		}
		files++
		bytes += entryCost(p)
	}
	if err := q.reserve(bytes, files); err != nil {
		return &os.PathError{Op: op, Path: name, Err: err}
	}
	if err := create(); err != nil {
		_ = q.reserve(-bytes, -files)
		return err
	}
	return nil
}

func (q *QuotaFs) Mkdir(name string, perm os.FileMode) error {
	return q.createEntries("mkdir", name, func() error { return q.Fs.Mkdir(name, perm) })
}

func (q *QuotaFs) MkdirAll(path string, perm os.FileMode) error {
	return q.createEntries("mkdir", path, func() error { return q.Fs.MkdirAll(path, perm) })
}

func (q *QuotaFs) Create(name string) (afero.File, error) {
	return q.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o666)
}

func (q *QuotaFs) Open(name string) (afero.File, error) {
	return q.OpenFile(name, os.O_RDONLY, 0)
}

func (q *QuotaFs) OpenFile(name string, flag int, perm os.FileMode) (afero.File, error) {
	if flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND) == 0 {
		return q.Fs.OpenFile(name, flag, perm)
	}

	var size int64
	info, statErr := q.Fs.Stat(name)
	exists := statErr == nil
	if exists && !info.IsDir() {
		size = info.Size()
	}
	var f afero.File
	open := func() (err error) {
		f, err = q.Fs.OpenFile(name, flag, perm)
		return err
	}
	var err error
	if !exists && flag&os.O_CREATE != 0 {
		err = q.createEntries("open", name, open)
	} else {
		err = open()
	}
	if err != nil {
		return nil, err
	}
	if exists && flag&os.O_TRUNC != 0 && size > 0 {
		_ = q.reserve(-size, 0)
	}
	if fi, err := f.Stat(); err == nil && fi.IsDir() {
		return f, nil
	}
	return &quotaFile{File: f, q: q, appendMode: flag&os.O_APPEND != 0}, nil
}

// Remove refunds only the named entry: the in-memory filesystem leaves the
// records of a removed directory's children allocated.
func (q *QuotaFs) Remove(name string) error {
	bytes, exists := q.entryUsage(name)
	if err := q.Fs.Remove(name); err != nil {
		return err
	}
	if exists {
		_ = q.reserve(-bytes, -1)
	}
	return nil
}

func (q *QuotaFs) RemoveAll(path string) error {
	files, bytes, _ := treeUsage(q.Fs, path)
	if err := q.Fs.RemoveAll(path); err != nil {
		return err
	}
	_ = q.reserve(-bytes, -files)
	return nil
}

// Rename recharges the moved entries for their new paths (a directory
// renames all its descendants) and refunds an entry it replaces.
func (q *QuotaFs) Rename(oldname, newname string) error {
	if cleanPath(oldname) == cleanPath(newname) {
		return q.Fs.Rename(oldname, newname)
	}
	moved, _, _ := treeUsage(q.Fs, oldname)
	delta := int64(moved) * int64(len(cleanPath(newname))-len(cleanPath(oldname)))
	dstBytes, dstExists := q.entryUsage(newname)
	if delta > 0 {
		if err := q.reserve(delta, 0); err != nil {
			return &os.LinkError{Op: "rename", Old: oldname, New: newname, Err: err}
		}
	}
	if err := q.Fs.Rename(oldname, newname); err != nil {
		if delta > 0 {
			_ = q.reserve(-delta, 0)
		}
		return err
	}
	if delta < 0 {
		_ = q.reserve(delta, 0)
	}
	if dstExists {
		_ = q.reserve(-dstBytes, -1)
	}
	return nil
}

func (q *QuotaFs) Chtimes(name string, atime, mtime time.Time) error {
	return q.Fs.Chtimes(name, atime, mtime)
}

// quotaFile charges writes that extend the file against the QuotaFs.
type quotaFile struct {
	afero.File
	q          *QuotaFs
	appendMode bool
	mu         sync.Mutex
}

// growth returns how many bytes writing n bytes at off would add.
func (f *quotaFile) growth(off int64, n int) (int64, error) {
	info, err := f.File.Stat()
	if err != nil {
		return 0, err
	}
	if end := off + int64(n); end > info.Size() {
		return end - info.Size(), nil
	}
	return 0, nil
}

func (f *quotaFile) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var off int64
	if f.appendMode {
		info, err := f.File.Stat()
		if err != nil {
			return 0, err
		}
		off = info.Size()
	} else {
		var err error
		if off, err = f.File.Seek(0, io.SeekCurrent); err != nil {
			return 0, err
		}
	}
	g, err := f.growth(off, len(p))
	if err != nil {
		return 0, err
	}
	if err := f.q.reserve(g, 0); err != nil {
		return 0, &os.PathError{Op: "write", Path: f.Name(), Err: err}
	}
	n, werr := f.File.Write(p)
	if n < len(p) {
		// Refund the part that was reserved but not written.
		if g2, err := f.growth(off, n); err == nil {
			_ = f.q.reserve(g2-g, 0)
		}
	}
	return n, werr
}

func (f *quotaFile) WriteAt(p []byte, off int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	g, err := f.growth(off, len(p))
	if err != nil {
		return 0, err
	}
	if err := f.q.reserve(g, 0); err != nil {
		return 0, &os.PathError{Op: "write", Path: f.Name(), Err: err}
	}
	n, werr := f.File.WriteAt(p, off)
	if n < len(p) {
		if g2, err := f.growth(off, n); err == nil {
			_ = f.q.reserve(g2-g, 0)
		}
	}
	return n, werr
}

func (f *quotaFile) WriteString(s string) (int, error) {
	return f.Write([]byte(s))
}

func (f *quotaFile) Truncate(size int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	info, err := f.File.Stat()
	if err != nil {
		return err
	}
	delta := size - info.Size()
	if err := f.q.reserve(delta, 0); err != nil {
		return &os.PathError{Op: "truncate", Path: f.Name(), Err: err}
	}
	if err := f.File.Truncate(size); err != nil {
		_ = f.q.reserve(-delta, 0)
		return err
	}
	return nil
}
