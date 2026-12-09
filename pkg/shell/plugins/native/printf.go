package native

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/amjadjibon/memsh/pkg/shell/plugins"
	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/interp"
	"mvdan.cc/sh/v3/syntax"
)

type PrintfPlugin struct{}

func (PrintfPlugin) Name() string        { return "printf" }
func (PrintfPlugin) Description() string { return "format and print data" }
func (PrintfPlugin) Usage() string       { return "printf [-v VAR] FORMAT [ARGUMENT...]" }

// Run implements printf(1) as bash does: flags, width and precision (including
// "*"), the d i o u x X e E f F g G s b c q conversions, and reuse of FORMAT
// until every argument is consumed. The shell routes "printf" here instead of
// mvdan.cc/sh's builtin, which lacks precision and floating point.
func (PrintfPlugin) Run(ctx context.Context, args []string) error {
	hc := interp.HandlerCtx(ctx)
	args = args[1:]
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	if len(args) > 0 && args[0] == "-v" {
		// The shell turns a valid "printf -v NAME ..." into an assignment
		// before it gets here (plugins cannot set shell variables), so only
		// the error cases remain.
		if len(args) < 2 {
			fmt.Fprintln(hc.Stderr, "printf: -v: option requires an argument")
		} else if len(args) > 2 {
			fmt.Fprintf(hc.Stderr, "printf: `%s': not a valid identifier\n", args[1])
			return interp.ExitStatus(2)
		}
		args = nil
	}
	if len(args) == 0 {
		fmt.Fprintln(hc.Stderr, "printf: usage: printf [-v var] format [arguments]")
		return interp.ExitStatus(2)
	}

	out, status := Sprintf(hc.Stderr, args[0], args[1:])
	if _, err := io.WriteString(hc.Stdout, out); err != nil {
		return err
	}
	if status != 0 {
		return interp.ExitStatus(status)
	}
	return nil
}

// Sprintf formats like printf(1): format is reused until every argument is
// consumed. Problems are reported on stderr, and status is printf's exit
// status (1 after an invalid number or a bad format).
func Sprintf(stderr io.Writer, format string, args []string) (string, int) {
	p := &printfState{stderr: stderr}
	var out strings.Builder
	for {
		used, err := p.format(&out, format, args)
		if err != nil {
			fmt.Fprintf(stderr, "printf: %v\n", err)
			return out.String(), 1
		}
		args = args[used:]
		if used == 0 || len(args) == 0 || p.stop {
			break
		}
	}
	if p.badNumber {
		return out.String(), 1
	}
	return out.String(), 0
}

type printfState struct {
	stderr    io.Writer
	badNumber bool // an argument was not a valid number: status 1, keep going
	stop      bool // %b met \c: print nothing more
}

// format writes one pass of format to sb and reports how many args it used.
func (p *printfState) format(sb *strings.Builder, format string, args []string) (int, error) {
	used := 0
	next := func() (string, bool) {
		if used < len(args) {
			used++
			return args[used-1], true
		}
		return "", false
	}

	for i := 0; i < len(format) && !p.stop; {
		pct := strings.IndexByte(format[i:], '%')
		if pct < 0 {
			sb.WriteString(escapes(format[i:]))
			break
		}
		sb.WriteString(escapes(format[i : i+pct]))
		i += pct + 1
		if i >= len(format) {
			return used, fmt.Errorf("%%: missing format character")
		}
		if format[i] == '%' {
			sb.WriteByte('%')
			i++
			continue
		}

		// %[flags][width][.precision]conversion
		start := i
		for i < len(format) && strings.IndexByte("-+ #0", format[i]) >= 0 {
			i++
		}
		spec := "%" + format[start:i]
		readNum := func() {
			if i < len(format) && format[i] == '*' {
				arg, _ := next()
				spec += strconv.FormatInt(p.integer(arg), 10)
				i++
				return
			}
			for i < len(format) && format[i] >= '0' && format[i] <= '9' {
				spec += string(format[i])
				i++
			}
		}
		readNum()
		hasPrec := i < len(format) && format[i] == '.'
		if hasPrec {
			spec += "."
			i++
			readNum()
		}
		if i >= len(format) {
			return used, fmt.Errorf("%s: missing format character", format[start-1:])
		}
		conv := format[i]
		i++

		arg, _ := next()
		switch conv {
		case 'd', 'i':
			fmt.Fprintf(sb, spec+"d", p.integer(arg))
		case 'u':
			fmt.Fprintf(sb, spec+"d", uint64(p.integer(arg)))
		case 'o', 'x', 'X':
			fmt.Fprintf(sb, spec+string(conv), uint64(p.integer(arg)))
		case 'e', 'E', 'f', 'F', 'g', 'G':
			if !hasPrec && (conv == 'g' || conv == 'G') {
				spec += ".6" // C's default; Go's %g would print the shortest form
			}
			fmt.Fprintf(sb, spec+string(conv), p.float(arg))
		case 's':
			fmt.Fprintf(sb, spec+"s", arg)
		case 'b':
			s, stop := expandBackslashArg(arg)
			fmt.Fprintf(sb, spec+"s", s)
			p.stop = stop
		case 'c':
			c := ""
			if r, size := utf8.DecodeRuneInString(arg); size > 0 && r != utf8.RuneError {
				c = string(r)
			} else if arg != "" {
				c = arg[:1]
			}
			fmt.Fprintf(sb, spec+"s", c)
		case 'q':
			q, err := syntax.Quote(arg, syntax.LangBash)
			if err != nil {
				q = strconv.Quote(arg)
			}
			if arg == "" {
				q = "''"
			}
			fmt.Fprintf(sb, spec+"s", q)
		default:
			return used, fmt.Errorf("`%c': invalid format character", conv)
		}
	}
	return used, nil
}

// integer parses a numeric argument as bash does: decimal, 0x hex, leading-0
// octal, or 'c / "c for a character code. An invalid number is reported and
// treated as 0.
func (p *printfState) integer(arg string) int64 {
	s := strings.TrimSpace(arg)
	if s == "" {
		return 0
	}
	if s[0] == '\'' || s[0] == '"' {
		if len(s) == 1 {
			return 0
		}
		r, _ := utf8.DecodeRuneInString(s[1:])
		return int64(r)
	}
	if n, err := strconv.ParseInt(s, 0, 64); err == nil {
		return n
	}
	if n, err := strconv.ParseUint(s, 0, 64); err == nil {
		return int64(n) // wraps like bash for values above MaxInt64
	}
	p.invalid(arg)
	return 0
}

func (p *printfState) float(arg string) float64 {
	s := strings.TrimSpace(arg)
	if s == "" {
		return 0
	}
	if s[0] == '\'' || s[0] == '"' {
		return float64(p.integer(s))
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return f
	}
	if n, err := strconv.ParseInt(s, 0, 64); err == nil {
		return float64(n)
	}
	p.invalid(arg)
	return 0
}

func (p *printfState) invalid(arg string) {
	p.badNumber = true
	fmt.Fprintf(p.stderr, "printf: %s: invalid number\n", arg)
}

// escapes expands backslash escapes in a literal part of the format.
func escapes(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	// With nil args, expand.Format only expands escapes and leaves %
	// alone; s has no % here anyway.
	out, _, err := expand.Format(nil, s, nil)
	if err != nil {
		return s
	}
	return out
}

// expandBackslashArg expands escapes in a %b argument. \c ends all output,
// and \0NNN is an octal escape, as in echo -e.
func expandBackslashArg(s string) (string, bool) {
	stop := false
	if i := strings.Index(s, `\c`); i >= 0 {
		s, stop = s[:i], true
	}
	// Drop the 0 of \0NNN so expand.Format reads NNN as the octal escape;
	// a bare \0 stays NUL. Skip over \\ so an escaped backslash is kept.
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		b.WriteByte(s[i])
		if s[i] != '\\' || i+1 >= len(s) {
			continue
		}
		if s[i+1] == '0' && i+2 < len(s) && s[i+2] >= '0' && s[i+2] <= '7' {
			i++ // skip the 0
			continue
		}
		b.WriteByte(s[i+1])
		i++
	}
	return escapes(b.String()), stop
}

var _ plugins.PluginInfo = PrintfPlugin{}
