package native

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	gawkinterp "github.com/benhoyt/goawk/interp"
	"github.com/benhoyt/goawk/parser"
	"github.com/spf13/afero"
	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/interp"

	"github.com/amjadjibon/memsh/pkg/shell/plugins"
)

// AwkPlugin runs awk programs via the goawk interpreter.
//
//	awk '<program>' [file...]
//	awk -f <progfile> [file...]
type AwkPlugin struct{}

func (AwkPlugin) Name() string        { return "awk" }
func (AwkPlugin) Description() string { return "pattern scanning and processing language" }
func (AwkPlugin) Usage() string       { return "awk '<prog>' [file...]\n       awk -f <progfile> [file...]" }

func (AwkPlugin) Run(ctx context.Context, args []string) error {
	hc := interp.HandlerCtx(ctx)
	sc := plugins.ShellCtx(ctx)

	var progSrc string
	var files []string
	var fieldSep string

	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "-f":
			if i+1 >= len(args) {
				return fmt.Errorf("awk: -f requires a file argument")
			}
			i++
			data, err := afero.ReadFile(sc.FS, sc.ResolvePath(args[i]))
			if err != nil {
				return fmt.Errorf("awk: cannot read program file '%s': %v", args[i], err)
			}
			progSrc = string(data)
		case "-F":
			if i+1 >= len(args) {
				return fmt.Errorf("awk: -F requires an argument")
			}
			i++
			fieldSep = args[i]
		default:
			// Handle -F<delim> form (e.g., -F:, -F,)
			if len(args[i]) > 2 && args[i][:2] == "-F" {
				fieldSep = args[i][2:]
			} else if progSrc == "" {
				progSrc = args[i]
			} else {
				files = append(files, args[i])
			}
		}
	}

	if progSrc == "" {
		return fmt.Errorf("awk: missing program")
	}

	// If -F was specified, prepend a BEGIN block to set FS
	if fieldSep != "" {
		// Escape special characters in fieldSep for awk string
		escapedFS := strings.ReplaceAll(fieldSep, "\\", "\\\\")
		escapedFS = strings.ReplaceAll(escapedFS, "\"", "\\\"")
		progSrc = "BEGIN{FS=\"" + escapedFS + "\"}" + progSrc
	}

	prog, err := parser.ParseProgram([]byte(progSrc), nil)
	if err != nil {
		return fmt.Errorf("awk: %v", err)
	}

	awk, err := gawkinterp.New(prog)
	if err != nil {
		return fmt.Errorf("awk: %w", err)
	}
	// goawk defaults to the host OS for system(), "cmd" | getline, files and
	// ENVIRON. Commands stay disabled; files (operands, getline <file,
	// print >file) go through the shell's virtual FS; ENVIRON comes from the
	// shell's env.
	fsys := &awkFS{fs: sc.FS, resolve: sc.ResolvePath}
	_, execErr := awk.ExecuteContext(ctx, &gawkinterp.Config{
		Stdin:      hc.Stdin,
		Output:     hc.Stdout,
		Error:      hc.Stderr,
		Args:       files,
		NoExec:     true,
		FileSystem: fsys,
		Environ:    awkEnviron(hc.Env),
	})
	if execErr == nil {
		execErr = fsys.writeErr
	}
	return execErr
}

// awkFS is the shell's virtual FS as goawk's [gawkinterp.WriteFS]. goawk
// cleans a name into an fs.FS path where it can ("./a" becomes "a") and
// passes absolute or "../" names through, so every name is resolved against
// the command's directory here. goawk buffers file output and ignores the
// errors from closing files when the program ends, so writeErr keeps the
// first failed write (a full session quota, say) for awk to exit with.
type awkFS struct {
	fs       afero.Fs
	resolve  func(string) string
	writeErr error
}

func (f *awkFS) Open(name string) (fs.File, error) {
	file, err := f.fs.Open(f.resolve(name))
	if err != nil {
		return nil, err
	}
	return file, nil
}

func (f *awkFS) Create(name string) (io.WriteCloser, error) {
	return f.openWrite(name, os.O_TRUNC)
}

func (f *awkFS) Append(name string) (io.WriteCloser, error) {
	return f.openWrite(name, os.O_APPEND)
}

func (f *awkFS) openWrite(name string, mode int) (io.WriteCloser, error) {
	file, err := f.fs.OpenFile(f.resolve(name), os.O_WRONLY|os.O_CREATE|mode, 0o644)
	if err != nil {
		return nil, err
	}
	return awkOutFile{file: file, fsys: f}, nil
}

func (f *awkFS) record(err error) error {
	if err != nil && f.writeErr == nil {
		f.writeErr = err
	}
	return err
}

// awkOutFile is a file awk writes, reporting its errors to awkFS.
type awkOutFile struct {
	file afero.File
	fsys *awkFS
}

func (w awkOutFile) Write(p []byte) (int, error) {
	n, err := w.file.Write(p)
	return n, w.fsys.record(err)
}

func (w awkOutFile) Close() error { return w.fsys.record(w.file.Close()) }

// awkEnviron flattens the shell's exported variables into goawk's
// [name, value, name, value, ...] form. A non-nil empty slice keeps goawk
// from falling back to os.Environ().
func awkEnviron(env expand.Environ) []string {
	out := []string{}
	if env == nil {
		return out
	}
	env.Each(func(name string, vr expand.Variable) bool {
		if vr.Exported && vr.IsSet() {
			out = append(out, name, vr.String())
		}
		return true
	})
	return out
}

var _ gawkinterp.WriteFS = (*awkFS)(nil)

// ensure AwkPlugin satisfies plugins.PluginInfo at compile time.
var _ plugins.PluginInfo = AwkPlugin{}
