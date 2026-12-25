package native

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/amjadjibon/memsh/pkg/shell/internal/vpath"
	"github.com/amjadjibon/memsh/pkg/shell/plugins"
	"github.com/spf13/afero"
	"golang.org/x/term"
	"mvdan.cc/sh/v3/interp"
)

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (cr *contextReader) Read(p []byte) (int, error) {
	select {
	case <-cr.ctx.Done():
		return 0, cr.ctx.Err()
	default:
		return cr.r.Read(p)
	}
}

// defaultFileMode is the mode of a newly created regular file, as with the
// usual umask of 022.
const defaultFileMode os.FileMode = 0o644

// createFile creates or truncates name like os.Create. Use it instead of
// fs.Create: afero.MemMapFs.Create gives new files mode 0.
func createFile(fs afero.Fs, name string) (afero.File, error) {
	return fs.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_TRUNC, defaultFileMode)
}

// resolveOutputPath validates the raw operand before opening it for writing.
// MemMapFs permits opening a directory with O_TRUNC.
func resolveOutputPath(sc plugins.ShellContext, name string) (string, error) {
	abs, info, err := vpath.Resolve(sc.FS, sc.Cwd, name, vpath.CreateFile)
	if err != nil {
		return "", err
	}
	if info != nil && info.IsDir() {
		return "", syscall.EISDIR
	}
	return abs, nil
}

func copyWithContext(ctx context.Context, dst io.Writer, src io.Reader) (int64, error) {
	isTerminal := false
	if f, ok := src.(*os.File); ok {
		isTerminal = term.IsTerminal(int(f.Fd()))
	}

	if !isTerminal {
		buf := make([]byte, 32*1024)
		var written int64
		for {
			select {
			case <-ctx.Done():
				return written, ctx.Err()
			default:
			}

			nr, err := src.Read(buf)
			if nr > 0 {
				nw, errw := dst.Write(buf[:nr])
				if nw > 0 {
					written += int64(nw)
				}
				if errw != nil {
					return written, errw
				}
				if nr != nw {
					return written, io.ErrShortWrite
				}
			}
			if err != nil {
				if err == io.EOF {
					return written, nil
				}
				return written, err
			}
		}
	}

	type result struct {
		n   int64
		err error
	}

	resCh := make(chan result, 1)
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT)

	go func() {
		n, err := io.Copy(dst, src)
		resCh <- result{n: n, err: err}
	}()

	select {
	case res := <-resCh:
		signal.Stop(sigCh)
		return res.n, res.err
	case <-sigCh:
		signal.Stop(sigCh)
		return 0, nil
	case <-ctx.Done():
		signal.Stop(sigCh)
		return 0, ctx.Err()
	}
}

func scanWithContext(ctx context.Context, r io.Reader) *bufio.Scanner {
	return bufio.NewScanner(&contextReader{ctx: ctx, r: r})
}

func readLines(ctx context.Context, hc interp.HandlerContext, sc plugins.ShellContext, files []string) ([]string, error) {
	var lines []string
	if len(files) == 0 {
		scanner := scanWithContext(ctx, hc.Stdin)
		for scanner.Scan() {
			lines = append(lines, scanner.Text())
		}
		return lines, scanner.Err()
	}

	for _, f := range files {
		r, err := sc.FS.Open(sc.ResolvePath(f))
		if err != nil {
			return nil, fmt.Errorf("%w", err)
		}
		scanner := bufio.NewScanner(r)
		for scanner.Scan() {
			lines = append(lines, scanner.Text())
		}
		r.Close()
		if err := scanner.Err(); err != nil {
			return nil, err
		}
	}
	return lines, nil
}

func headLines(r io.Reader, w io.Writer, n int64) error {
	reader := bufio.NewReader(r)
	for i := int64(0); i < n; i++ {
		line, err := reader.ReadString('\n')
		if _, writeErr := io.WriteString(w, line); writeErr != nil {
			return writeErr
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func tailLines(r io.Reader, w io.Writer, n int64) error {
	if n == 0 {
		return nil
	}
	reader := bufio.NewReader(r)
	var lines []string
	next := 0
	for {
		line, err := reader.ReadString('\n')
		if err != nil && err != io.EOF {
			return err
		}
		if line != "" {
			if int64(len(lines)) < n {
				lines = append(lines, line)
			} else {
				lines[next] = line
				next = (next + 1) % len(lines)
			}
		}
		if err == io.EOF {
			break
		}
	}
	for i := range lines {
		if _, err := io.WriteString(w, lines[(next+i)%len(lines)]); err != nil {
			return err
		}
	}
	return nil
}

// trClasses are the POSIX character classes tr accepts, in C locale order.
var trClasses = map[string]func(rune) bool{
	"alpha": func(r rune) bool { return r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' },
	"digit": func(r rune) bool { return r >= '0' && r <= '9' },
	"lower": func(r rune) bool { return r >= 'a' && r <= 'z' },
	"upper": func(r rune) bool { return r >= 'A' && r <= 'Z' },
	"space": func(r rune) bool { return r == ' ' || r >= '\t' && r <= '\r' },
	"blank": func(r rune) bool { return r == ' ' || r == '\t' },
	"alnum": func(r rune) bool { return r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' },
	"punct": func(r rune) bool {
		return r > ' ' && r < 127 && !(r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z')
	},
	"cntrl":  func(r rune) bool { return r < ' ' || r == 127 },
	"print":  func(r rune) bool { return r >= ' ' && r < 127 },
	"graph":  func(r rune) bool { return r > ' ' && r < 127 },
	"xdigit": func(r rune) bool { return r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F' },
}

// expandTrSet expands a tr SET: backslash escapes (\n \t \\ \NNN ...),
// [:class:] names and ranges such as a-z, read left to right so a '-' coming
// from a class or an escape is never taken as a range.
func expandTrSet(s string) []rune {
	type unit struct {
		r       rune
		class   []rune // set for [:class:]
		escaped bool   // from a backslash escape, so never a range dash
	}
	var units []unit
	runes := []rune(s)
	for i := 0; i < len(runes); i++ {
		c := runes[i]
		if c == '[' && i+1 < len(runes) && runes[i+1] == ':' {
			rest := string(runes[i+2:])
			if name, _, ok := strings.Cut(rest, ":]"); ok {
				if in, known := trClasses[name]; known {
					var cls []rune
					for r := rune(0); r < 128; r++ {
						if in(r) {
							cls = append(cls, r)
						}
					}
					units = append(units, unit{class: cls})
					i += 2 + len([]rune(name)) + 1 // past "[:name:]"
					continue
				}
			}
		}
		if c == '\\' && i+1 < len(runes) {
			i++
			switch e := runes[i]; e {
			case 'n':
				c = '\n'
			case 't':
				c = '\t'
			case 'r':
				c = '\r'
			case 'a':
				c = '\a'
			case 'b':
				c = '\b'
			case 'f':
				c = '\f'
			case 'v':
				c = '\v'
			default:
				if e >= '0' && e <= '7' {
					n := 0
					j := i
					for ; j < len(runes) && j < i+3 && runes[j] >= '0' && runes[j] <= '7'; j++ {
						n = n*8 + int(runes[j]-'0')
					}
					c, i = rune(n), j-1
				} else {
					c = e // \\, \-, and any other character stand for themselves
				}
			}
			units = append(units, unit{r: c, escaped: true})
			continue
		}
		units = append(units, unit{r: c})
	}

	var out []rune
	for i := 0; i < len(units); i++ {
		u := units[i]
		if u.class != nil {
			out = append(out, u.class...)
			continue
		}
		if i+2 < len(units) && units[i+1].class == nil && units[i+1].r == '-' && !units[i+1].escaped && units[i+2].class == nil && u.r <= units[i+2].r {
			for c := u.r; c <= units[i+2].r; c++ {
				out = append(out, c)
			}
			i += 2
			continue
		}
		out = append(out, u.r)
	}
	return out
}

func runeIndex(set []rune, r rune) int {
	for i, c := range set {
		if c == r {
			return i
		}
	}
	return -1
}

func parseDuration(s string) (time.Duration, error) {
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return time.Duration(f * float64(time.Second)), nil
	}
	return time.ParseDuration(s)
}

// Fixed identity reported by whoami, id, hostname and uname when the shell
// environment does not set USER/UID/GID/HOSTNAME. Host values are never used
// so a remote client cannot learn the account or machine memsh runs on.
const (
	VirtualUser     = "memsh"
	VirtualUID      = "1000"
	VirtualGID      = "1000"
	VirtualHostname = "memsh"
)

// isLegacyCount reports whether a is the historical "-N" count form accepted
// by head and tail (a dash followed only by digits).
func isLegacyCount(a string) bool {
	if len(a) < 2 || a[0] != '-' {
		return false
	}
	for _, c := range a[1:] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// fsErrText is the message GNU tools print for a file error: the C library's
// wording for the common cases, without Go's "open /path:" prefix.
func fsErrText(err error) string {
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "No such file or directory"
	case errors.Is(err, os.ErrPermission):
		return "Permission denied"
	case errors.Is(err, os.ErrExist):
		return "File exists"
	case errors.Is(err, syscall.ENOTDIR):
		return "Not a directory"
	case errors.Is(err, syscall.EISDIR):
		return "Is a directory"
	case errors.Is(err, syscall.ENOTEMPTY):
		return "Directory not empty"
	}
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

// modeString formats a file mode as ls -l and stat %A do: a type letter
// and nine permission characters. os.FileMode.String instead prefixes Go's
// own type letters, giving "Dcrw-rw-rw-" for /dev/null.
func modeString(m os.FileMode) string {
	t := "-"
	switch {
	case m.IsDir():
		t = "d"
	case m&os.ModeSymlink != 0:
		t = "l"
	case m&os.ModeCharDevice != 0:
		t = "c"
	case m&os.ModeDevice != 0:
		t = "b"
	case m&os.ModeNamedPipe != 0:
		t = "p"
	case m&os.ModeSocket != 0:
		t = "s"
	}
	return t + m.Perm().String()[1:]
}
