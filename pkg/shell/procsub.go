package shell

import (
	"context"
	"io"
	"io/fs"
	"os"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/afero"
	"mvdan.cc/sh/v3/interp"
	"mvdan.cc/sh/v3/syntax"
)

// memsh runs process substitutions, "<(cmd)" and ">(cmd)", over in-memory
// pipes named /dev/fd/N as in bash, instead of mvdan.cc/sh's default named
// pipes in the host's temp dir: nothing is created on the host. The shell's
// own redirections reach a pipe through OpenConsumer; plugins, which open
// files through sc.FS, get a procSubstFs serving the pipes in their arguments.

// procSubst is one active process substitution. For "<(cmd)" the subshell
// writes w and the consumer reads r; for ">(cmd)" the consumer writes w and
// the subshell reads r.
type procSubst struct {
	path   string
	op     syntax.ProcOperator
	r      *io.PipeReader
	w      *io.PipeWriter
	opened chan struct{} // closed once a consumer opens the path
	once   sync.Once
}

func (s *Shell) procSubstHandler(_ context.Context, op syntax.ProcOperator) (*interp.ProcSubstFile, error) {
	pr, pw := io.Pipe()
	p := &procSubst{op: op, r: pr, w: pw, opened: make(chan struct{})}

	s.procMu.Lock()
	if s.procSubsts == nil {
		s.procSubsts = make(map[string]*procSubst)
	}
	for n := 63; ; n++ { // bash starts at 63 too
		if path := "/dev/fd/" + strconv.Itoa(n); s.procSubsts[path] == nil {
			p.path = path
			break
		}
	}
	s.procSubsts[p.path] = p
	s.procMu.Unlock()

	return &interp.ProcSubstFile{
		Path:         p.path,
		OpenSubshell: p.openSubshell,
		OpenConsumer: func(context.Context, int) (io.ReadWriteCloser, error) {
			return p.openConsumer(), nil
		},
		Cleanup: func() error {
			s.procMu.Lock()
			delete(s.procSubsts, p.path)
			s.procMu.Unlock()
			return nil
		},
	}, nil
}

// openSubshell returns the subshell's end once a consumer has opened the
// path. If none does before the statement ends (ctx), the pipe is closed so
// the subshell sees a broken pipe or end of input instead of blocking.
func (p *procSubst) openSubshell(ctx context.Context) (io.ReadWriteCloser, error) {
	select {
	case <-p.opened:
	case <-ctx.Done():
		if p.op == syntax.CmdIn {
			p.r.Close()
		} else {
			p.w.Close()
		}
	}
	if p.op == syntax.CmdIn {
		return pipeEnd{w: p.w}, nil
	}
	return pipeEnd{r: p.r}, nil
}

func (p *procSubst) openConsumer() *pipeFile {
	p.once.Do(func() { close(p.opened) })
	if p.op == syntax.CmdIn {
		return &pipeFile{name: p.path, pipeEnd: pipeEnd{r: p.r}}
	}
	return &pipeFile{name: p.path, pipeEnd: pipeEnd{w: p.w}}
}

// activeProcSubsts returns the active process substitutions named in args.
func (s *Shell) activeProcSubsts(args []string) map[string]*procSubst {
	s.procMu.Lock()
	defer s.procMu.Unlock()
	var found map[string]*procSubst
	for _, arg := range args[1:] {
		if p := s.procSubsts[arg]; p != nil {
			if found == nil {
				found = make(map[string]*procSubst)
			}
			found[arg] = p
		}
	}
	return found
}

// procSubstFs is the virtual FS plus the process substitutions a command
// was handed. Everything else goes to the virtual FS.
type procSubstFs struct {
	afero.Fs
	substs map[string]*procSubst
}

func (f procSubstFs) Open(name string) (afero.File, error) {
	if p := f.substs[name]; p != nil {
		return p.openConsumer(), nil
	}
	return f.Fs.Open(name)
}

func (f procSubstFs) OpenFile(name string, flag int, perm os.FileMode) (afero.File, error) {
	if p := f.substs[name]; p != nil {
		return p.openConsumer(), nil
	}
	return f.Fs.OpenFile(name, flag, perm)
}

func (f procSubstFs) Create(name string) (afero.File, error) {
	return f.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o666)
}

func (f procSubstFs) Stat(name string) (os.FileInfo, error) {
	if p := f.substs[name]; p != nil {
		return pipeInfo{name: p.path}, nil
	}
	return f.Fs.Stat(name)
}

// pipeEnd is one end of a process substitution's pipe: reading or writing.
type pipeEnd struct {
	r *io.PipeReader
	w *io.PipeWriter
}

func (e pipeEnd) Read(b []byte) (int, error) {
	if e.r == nil {
		return 0, syscall.EBADF
	}
	return e.r.Read(b)
}

func (e pipeEnd) Write(b []byte) (int, error) {
	if e.w == nil {
		return 0, syscall.EBADF
	}
	return e.w.Write(b)
}

// Close closes this end, so the other sees end of input or a broken pipe.
func (e pipeEnd) Close() error {
	if e.r != nil {
		return e.r.Close()
	}
	return e.w.Close()
}

// pipeFile is a pipe end as an afero.File. Like a real pipe it cannot seek
// or be read at an offset.
type pipeFile struct {
	name string
	pipeEnd
}

func (f *pipeFile) Name() string                      { return f.name }
func (f *pipeFile) Stat() (os.FileInfo, error)        { return pipeInfo{name: f.name}, nil }
func (f *pipeFile) Sync() error                       { return nil }
func (f *pipeFile) WriteString(s string) (int, error) { return f.Write([]byte(s)) }
func (f *pipeFile) Seek(int64, int) (int64, error)    { return 0, syscall.ESPIPE }
func (f *pipeFile) ReadAt([]byte, int64) (int, error) { return 0, syscall.ESPIPE }
func (f *pipeFile) WriteAt([]byte, int64) (int, error) {
	return 0, syscall.ESPIPE
}
func (f *pipeFile) Truncate(int64) error               { return syscall.EINVAL }
func (f *pipeFile) Readdir(int) ([]os.FileInfo, error) { return nil, syscall.ENOTDIR }
func (f *pipeFile) Readdirnames(int) ([]string, error) { return nil, syscall.ENOTDIR }

type pipeInfo struct{ name string }

func (i pipeInfo) Name() string       { return i.name[len("/dev/fd/"):] }
func (i pipeInfo) Size() int64        { return 0 }
func (i pipeInfo) Mode() fs.FileMode  { return fs.ModeNamedPipe | 0o600 }
func (i pipeInfo) ModTime() time.Time { return time.Time{} }
func (i pipeInfo) IsDir() bool        { return false }
func (i pipeInfo) Sys() any           { return nil }
