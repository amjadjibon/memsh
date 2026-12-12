package native

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	gawkinterp "github.com/benhoyt/goawk/interp"
	"github.com/benhoyt/goawk/lexer"
	"github.com/benhoyt/goawk/parser"
	"github.com/spf13/afero"
	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/interp"

	"github.com/amjadjibon/memsh/pkg/shell/plugins"
)

// AwkPlugin runs awk programs via the goawk interpreter.
//
//	awk [-F fs] [-v var=value]... 'program' [file | var=value]...
//	awk [-F fs] [-v var=value]... -f progfile... [file | var=value]...
type AwkPlugin struct{}

func (AwkPlugin) Name() string        { return "awk" }
func (AwkPlugin) Description() string { return "pattern scanning and processing language" }
func (AwkPlugin) Usage() string {
	return "awk [-F fs] [-v var=value]... 'prog' [file | var=value]...\n" +
		"       awk [-F fs] [-v var=value]... -f progfile... [file | var=value]..."
}

func (AwkPlugin) Run(ctx context.Context, args []string) error {
	hc := interp.HandlerCtx(ctx)
	sc := plugins.ShellCtx(ctx)

	// Options come before the program; anything after it, even "-x", is an
	// operand. Each option takes a value, attached ("-F:") or separate.
	var progFiles []string
	var vars []string // name, value pairs for goawk's Config.Vars
	i := 1
	for ; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			i++
			break
		}
		if len(arg) < 2 || arg[0] != '-' {
			break
		}
		opt, val := arg[1], arg[2:]
		if !strings.ContainsRune("Ffv", rune(opt)) {
			return fmt.Errorf("invalid option -- '%s'", arg[1:])
		}
		if val == "" {
			if i+1 >= len(args) {
				return fmt.Errorf("option requires an argument -- '%c'", opt)
			}
			i++
			val = args[i]
		}
		switch opt {
		case 'F':
			if val == "t" { // as in gawk and BWK awk
				val = "\t"
			}
			vars = append(vars, "FS", val)
		case 'f':
			progFiles = append(progFiles, val)
		case 'v':
			name, value, ok := strings.Cut(val, "=")
			if !ok {
				return fmt.Errorf("-v %q: not in var=value form", val)
			}
			// -v values have their escapes processed, like var=value operands.
			if unescaped, err := lexer.Unescape(value); err == nil {
				value = unescaped
			}
			vars = append(vars, name, value)
		}
	}

	var progSrc string
	if len(progFiles) > 0 {
		var src strings.Builder
		for _, f := range progFiles {
			data, err := afero.ReadFile(sc.FS, sc.ResolvePath(f))
			if err != nil {
				return fmt.Errorf("cannot read program file '%s': %v", f, err)
			}
			src.Write(data)
			src.WriteByte('\n')
		}
		progSrc = src.String()
	} else {
		if i >= len(args) {
			return fmt.Errorf("missing program")
		}
		progSrc = args[i]
		i++
	}
	files := args[i:]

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
		Vars:       vars,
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
