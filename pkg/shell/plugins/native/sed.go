package native

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"

	"github.com/amjadjibon/memsh/pkg/shell/plugins"
	"github.com/spf13/afero"
	"mvdan.cc/sh/v3/interp"
)

type SedPlugin struct{}

func (SedPlugin) Name() string        { return "sed" }
func (SedPlugin) Description() string { return "stream editor for filtering and transforming text" }
func (SedPlugin) Usage() string {
	return "sed [-n] [-E|-r] [-s] [-i[SUFFIX]] [-e SCRIPT]... [-f FILE]... [SCRIPT] [FILE...]"
}
func (SedPlugin) Run(ctx context.Context, args []string) error { return runSed(ctx, args) }

var _ plugins.PluginInfo = SedPlugin{}

type sedOptions struct {
	quiet     bool
	extended  bool
	separate  bool
	inPlace   bool
	suffix    string
	scripts   []string
	haveExprs bool
	files     []string
}

func parseSedArgs(sc plugins.ShellContext, args []string) (*sedOptions, error) {
	o := &sedOptions{}
	addScriptFile := func(name string) error {
		data, err := afero.ReadFile(sc.FS, sc.ResolvePath(name))
		if err != nil {
			return fmt.Errorf("couldn't open file %s: %w", name, err)
		}
		o.scripts = append(o.scripts, strings.TrimSuffix(string(data), "\n"))
		o.haveExprs = true
		return nil
	}
	var positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if len(a) < 2 || a[0] != '-' {
			positional = append(positional, a)
			continue
		}
		if strings.HasPrefix(a, "--") {
			name, val, hasVal := strings.Cut(a[2:], "=")
			switch name {
			case "quiet", "silent":
				o.quiet = true
			case "regexp-extended":
				o.extended = true
			case "separate":
				o.separate = true
			case "in-place":
				o.inPlace, o.suffix = true, val
			case "expression", "file":
				if !hasVal {
					if i+1 >= len(args) {
						return nil, fmt.Errorf("option '--%s' requires an argument", name)
					}
					i++
					val = args[i]
				}
				if name == "file" {
					if err := addScriptFile(val); err != nil {
						return nil, err
					}
				} else {
					o.scripts, o.haveExprs = append(o.scripts, val), true
				}
			case "posix", "debug", "sandbox", "unbuffered", "follow-symlinks":
			default:
				return nil, fmt.Errorf("unknown option -- '%s'", name)
			}
			continue
		}
		for j := 1; j < len(a); j++ {
			switch c := a[j]; c {
			case 'n':
				o.quiet = true
			case 'E', 'r':
				o.extended = true
			case 's':
				o.separate = true
			case 'u':
			case 'i':
				o.inPlace, o.suffix = true, a[j+1:]
				j = len(a)
			case 'e', 'f':
				val := a[j+1:]
				if val == "" {
					if i+1 >= len(args) {
						return nil, fmt.Errorf("option requires an argument -- '%c'", c)
					}
					i++
					val = args[i]
				}
				if c == 'f' {
					if err := addScriptFile(val); err != nil {
						return nil, err
					}
				} else {
					o.scripts, o.haveExprs = append(o.scripts, val), true
				}
				j = len(a)
			default:
				return nil, fmt.Errorf("invalid option -- '%c'", c)
			}
		}
	}
	if !o.haveExprs {
		if len(positional) == 0 {
			return nil, errors.New("no script specified")
		}
		o.scripts, positional = []string{positional[0]}, positional[1:]
	}
	o.files = positional
	if o.inPlace {
		if len(o.files) == 0 {
			return nil, errors.New("no input files")
		}
		o.separate = true
	}
	return o, nil
}

func runSed(ctx context.Context, args []string) error {
	hc := interp.HandlerCtx(ctx)
	sc := plugins.ShellCtx(ctx)

	o, err := parseSedArgs(sc, args[1:])
	if err != nil {
		return fmt.Errorf("sed: %w", err)
	}
	cmds, err := parseSedScript(strings.Join(o.scripts, "\n"), o.extended)
	if err != nil {
		return fmt.Errorf("sed: %w", err)
	}

	missing := false
	openFile := func(name string) io.Reader {
		if name == "-" {
			return hc.Stdin
		}
		f, err := sc.FS.Open(sc.ResolvePath(name))
		if err == nil {
			if info, statErr := f.Stat(); statErr == nil && info.IsDir() {
				f.Close()
				err = errors.New("Is a directory") //nolint:staticcheck // matches GNU sed
			}
		}
		if err != nil {
			fmt.Fprintf(hc.Stderr, "sed: can't read %s: %s\n", name, sedErrText(err))
			missing = true
			return nil
		}
		return f
	}

	var status int
	if o.inPlace {
		for _, name := range o.files {
			r := openFile(name)
			if r == nil {
				continue
			}
			var buf bytes.Buffer
			e := newSedExec(ctx, sc, cmds, o.quiet, &buf, []io.Reader{r})
			status, err = e.run()
			r.(io.Closer).Close()
			if err != nil {
				return fmt.Errorf("sed: %w", err)
			}
			if err := sedWriteInPlace(sc.FS, sc.ResolvePath(name), o.suffix, buf.Bytes()); err != nil {
				return fmt.Errorf("sed: %w", err)
			}
			if e.quit {
				break
			}
		}
	} else {
		var readers []io.Reader
		if len(o.files) == 0 {
			readers = []io.Reader{hc.Stdin}
		}
		for _, name := range o.files {
			if r := openFile(name); r != nil {
				readers = append(readers, r)
			}
		}
		out := bufio.NewWriter(hc.Stdout)
		if o.separate {
			for _, r := range readers {
				e := newSedExec(ctx, sc, cmds, o.quiet, out, []io.Reader{r})
				if status, err = e.run(); err != nil || e.quit {
					break
				}
			}
		} else {
			status, err = newSedExec(ctx, sc, cmds, o.quiet, out, readers).run()
		}
		for _, r := range readers {
			if c, ok := r.(io.Closer); ok && r != hc.Stdin {
				c.Close()
			}
		}
		if flushErr := out.Flush(); err == nil {
			err = flushErr
		}
		if err != nil {
			return fmt.Errorf("sed: %w", err)
		}
	}
	if status != 0 {
		return interp.ExitStatus(status)
	}
	if missing {
		return interp.ExitStatus(2)
	}
	return nil
}

func sedErrText(err error) string {
	if errors.Is(err, os.ErrNotExist) {
		return "No such file or directory"
	}
	return err.Error()
}

func sedWriteInPlace(fs afero.Fs, path, suffix string, data []byte) error {
	info, err := fs.Stat(path)
	if err != nil {
		return err
	}
	if suffix != "" {
		backup := path + suffix
		if strings.Contains(suffix, "*") {
			dir, base := path[:strings.LastIndex(path, "/")+1], path[strings.LastIndex(path, "/")+1:]
			backup = dir + strings.ReplaceAll(suffix, "*", base)
		}
		old, err := afero.ReadFile(fs, path)
		if err != nil {
			return err
		}
		if err := afero.WriteFile(fs, backup, old, info.Mode().Perm()); err != nil {
			return err
		}
	}
	return afero.WriteFile(fs, path, data, info.Mode().Perm())
}

// sedExec runs a compiled script over one input stream.
type sedExec struct {
	ctx   context.Context
	sc    plugins.ShellContext
	cmds  []*sedCmd
	quiet bool
	out   io.Writer

	in      *sedInput
	lineNum int

	pattern, hold string
	lastRe        *sedRegex
	appendQueue   []string // a and r output, written at the end of the cycle
	substituted   bool     // for t and T
	quit          bool
}

func newSedExec(ctx context.Context, sc plugins.ShellContext, cmds []*sedCmd, quiet bool, out io.Writer, readers []io.Reader) *sedExec {
	for _, c := range cmds { // range state must not leak between files with -s/-i
		c.inRange = false
	}
	return &sedExec{ctx: ctx, sc: sc, cmds: cmds, quiet: quiet, out: out, in: newSedInput(ctx, readers)}
}

// sedInput yields lines across readers with one line of lookahead, so "$"
// is known without reading the whole input.
type sedInput struct {
	ctx     context.Context
	readers []*bufio.Reader
	next    string
	nextNL  bool
	hasNext bool
	err     error
}

func newSedInput(ctx context.Context, readers []io.Reader) *sedInput {
	in := &sedInput{ctx: ctx}
	for _, r := range readers {
		in.readers = append(in.readers, bufio.NewReader(&contextReader{ctx: ctx, r: r}))
	}
	in.advance()
	return in
}

func (in *sedInput) advance() {
	in.hasNext = false
	for len(in.readers) > 0 {
		line, err := in.readers[0].ReadString('\n')
		if err != nil && err != io.EOF {
			in.err = err
			return
		}
		if line != "" {
			in.next, in.nextNL, in.hasNext = strings.TrimSuffix(line, "\n"), strings.HasSuffix(line, "\n"), true
			if err == io.EOF {
				in.readers = in.readers[1:]
			}
			return
		}
		in.readers = in.readers[1:]
	}
}

// read returns the next line and whether it ended with a newline.
func (in *sedInput) read() (string, bool, bool) {
	if !in.hasNext {
		return "", false, false
	}
	line, nl := in.next, in.nextNL
	in.advance()
	return line, nl, true
}

func (in *sedInput) last() bool { return !in.hasNext }

func (e *sedExec) run() (int, error) {
	var lastNL bool
	for !e.quit {
		line, nl, ok := e.in.read()
		if !ok {
			break
		}
		e.lineNum++
		e.pattern, lastNL = line, nl
		e.substituted = false
		code, err := e.cycle(&lastNL)
		if err != nil {
			return 0, err
		}
		if e.quit {
			return code, e.in.err
		}
	}
	if e.in.err != nil {
		return 0, e.in.err
	}
	return 0, e.ctx.Err()
}

// cycle runs the script over the pattern space and does the end-of-cycle
// output. newline reports whether the current line had a trailing newline;
// the last line keeps its absence, as GNU sed does.
func (e *sedExec) cycle(newline *bool) (int, error) {
	autoprint := !e.quiet
	for pc := 0; pc < len(e.cmds); {
		if err := e.ctx.Err(); err != nil {
			return 0, err
		}
		c := e.cmds[pc]
		if !e.selected(c) {
			if c.name == '{' {
				pc = c.block
			} else {
				pc++
			}
			continue
		}
		pc++
		switch c.name {
		case '{', '}', ':':
		case '=':
			fmt.Fprintf(e.out, "%d\n", e.lineNum)
		case 'a':
			e.appendQueue = append(e.appendQueue, c.text+"\n")
		case 'i':
			io.WriteString(e.out, c.text+"\n")
		case 'c':
			// With a range, print the text once at its end.
			if c.addr2.kind == sedAddrNone || !c.inRange || c.negate {
				io.WriteString(e.out, c.text+"\n")
			}
			e.flushAppends()
			return 0, nil
		case 'r':
			if data, err := afero.ReadFile(e.sc.FS, e.sc.ResolvePath(c.text)); err == nil {
				s := string(data)
				if s != "" && !strings.HasSuffix(s, "\n") {
					s += "\n"
				}
				e.appendQueue = append(e.appendQueue, s)
			}
		case 'd':
			e.flushAppends()
			return 0, nil
		case 'D':
			i := strings.IndexByte(e.pattern, '\n')
			if i < 0 {
				e.flushAppends()
				return 0, nil
			}
			e.pattern = e.pattern[i+1:]
			e.flushAppends()
			pc = 0 // restart the cycle without reading input
			e.substituted = false
			continue
		case 'p':
			e.print(e.pattern, true)
		case 'P':
			first, _, _ := strings.Cut(e.pattern, "\n")
			e.print(first, true)
		case 'n':
			if e.in.last() {
				// GNU: no next line, so autoprint and stop.
				e.quit = true
				break
			}
			if autoprint {
				e.print(e.pattern, *newline)
			}
			e.flushAppends()
			line, nl, _ := e.in.read()
			e.lineNum++
			e.pattern, *newline = line, nl
		case 'N':
			if e.in.last() {
				e.quit = true
				break
			}
			e.flushAppends()
			line, nl, _ := e.in.read()
			e.lineNum++
			e.pattern += "\n" + line
			*newline = nl
		case 'g':
			e.pattern = e.hold
		case 'G':
			e.pattern += "\n" + e.hold
		case 'h':
			e.hold = e.pattern
		case 'H':
			e.hold += "\n" + e.pattern
		case 'x':
			e.pattern, e.hold = e.hold, e.pattern
		case 'z':
			e.pattern = ""
		case 'b':
			pc = e.target(c)
		case 't':
			if e.substituted {
				e.substituted = false
				pc = e.target(c)
			}
		case 'T':
			if !e.substituted {
				pc = e.target(c)
			} else {
				e.substituted = false
			}
		case 'q':
			e.quit = true
			if autoprint {
				e.print(e.pattern, *newline)
			}
			e.flushAppends()
			return c.code, nil
		case 'Q':
			e.quit = true
			return c.code, nil
		case 's':
			ok, err := e.substitute(c.sub)
			if err != nil {
				return 0, err
			}
			if ok {
				e.substituted = true
				if c.sub.print {
					e.print(e.pattern, true)
				}
			}
		case 'y':
			e.pattern = strings.Map(func(r rune) rune {
				for i, s := range c.ySrc {
					if r == s {
						return c.yDst[i]
					}
				}
				return r
			}, e.pattern)
		}
		if e.quit {
			break
		}
	}
	if autoprint {
		e.print(e.pattern, *newline)
	}
	e.flushAppends()
	return 0, nil
}

func (e *sedExec) target(c *sedCmd) int {
	if c.jump < 0 {
		return len(e.cmds)
	}
	return c.jump
}

func (e *sedExec) print(s string, newline bool) {
	io.WriteString(e.out, s)
	if newline || !e.in.last() {
		io.WriteString(e.out, "\n")
	}
}

func (e *sedExec) flushAppends() {
	for _, s := range e.appendQueue {
		io.WriteString(e.out, s)
	}
	e.appendQueue = e.appendQueue[:0]
}

func (e *sedExec) regex(r *sedRegex) (*sedRegex, error) {
	if r.re == nil {
		if e.lastRe == nil {
			return nil, errors.New("no previous regular expression")
		}
		return e.lastRe, nil
	}
	e.lastRe = r
	return r, nil
}

func (e *sedExec) matches(r *sedRegex) bool {
	re, err := e.regex(r)
	return err == nil && re.re.MatchString(e.pattern)
}

func (e *sedExec) addrMatches(a sedAddr) bool {
	switch a.kind {
	case sedAddrLine:
		return e.lineNum == a.line
	case sedAddrLast:
		return e.in.last()
	case sedAddrRegex:
		return e.matches(a.regex)
	case sedAddrStep:
		if a.step <= 0 {
			return e.lineNum == a.line
		}
		return e.lineNum >= a.line && (e.lineNum-a.line)%a.step == 0
	}
	return false
}

// selected reports whether c applies to the current line, tracking ranges.
func (e *sedExec) selected(c *sedCmd) bool {
	var match bool
	switch {
	case c.addr1.kind == sedAddrNone:
		match = true
	case c.addr2.kind == sedAddrNone:
		match = e.addrMatches(c.addr1)
	case c.inRange:
		match = true
		switch c.addr2.kind {
		case sedAddrLine, sedAddrPlus:
			if e.lineNum >= c.rangeEnd {
				c.inRange = false
			}
		default:
			if e.addrMatches(c.addr2) {
				c.inRange = false
			}
		}
	default:
		// 0,/re/ lets the regex end the range on the first line.
		zeroStart := c.addr1.kind == sedAddrLine && c.addr1.line == 0
		if zeroStart && e.lineNum == 1 || e.addrMatches(c.addr1) {
			match = true
			switch c.addr2.kind {
			case sedAddrLine:
				c.rangeEnd = c.addr2.line
				c.inRange = c.addr2.line > e.lineNum
			case sedAddrPlus:
				c.rangeEnd = e.lineNum + c.addr2.line
				c.inRange = c.addr2.line > 0
			case sedAddrLast:
				c.inRange = !e.in.last()
			default:
				c.inRange = !(zeroStart && e.addrMatches(c.addr2))
			}
		}
	}
	return match != c.negate
}

func (e *sedExec) substitute(s *sedSubst) (bool, error) {
	r, err := e.regex(s.regex)
	if err != nil {
		return false, err
	}
	matches := r.re.FindAllStringSubmatchIndex(e.pattern, -1)
	if len(matches) == 0 {
		return false, nil
	}
	nth := s.occurrence
	if nth == 0 {
		nth = 1
	}
	var b strings.Builder
	last, replaced := 0, false
	for i, m := range matches {
		n := i + 1
		if n < nth || (n > nth && !s.global) {
			continue
		}
		b.WriteString(e.pattern[last:m[0]])
		expandSedReplacement(&b, s.repl, e.pattern, m)
		last = m[1]
		replaced = true
	}
	if !replaced {
		return false, nil
	}
	b.WriteString(e.pattern[last:])
	e.pattern = b.String()
	return true, nil
}

func expandSedReplacement(b *strings.Builder, parts []sedReplPart, src string, m []int) {
	var caseMode, oneShot byte // 'U'/'L' for the rest, 'u'/'l' for one char
	write := func(s string) {
		for _, r := range s {
			switch {
			case oneShot == 'u':
				r, oneShot = unicode.ToUpper(r), 0
			case oneShot == 'l':
				r, oneShot = unicode.ToLower(r), 0
			case caseMode == 'U':
				r = unicode.ToUpper(r)
			case caseMode == 'L':
				r = unicode.ToLower(r)
			}
			b.WriteRune(r)
		}
	}
	for _, p := range parts {
		switch {
		case p.caseOp == 'U' || p.caseOp == 'L':
			caseMode, oneShot = p.caseOp, 0
		case p.caseOp == 'E':
			caseMode, oneShot = 0, 0
		case p.caseOp != 0:
			oneShot = p.caseOp
		case p.group >= 0:
			if 2*p.group+1 < len(m) && m[2*p.group] >= 0 {
				write(src[m[2*p.group]:m[2*p.group+1]])
			}
		default:
			write(p.literal)
		}
	}
}
