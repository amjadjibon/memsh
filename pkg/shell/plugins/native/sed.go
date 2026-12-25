package native

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/amjadjibon/memsh/pkg/shell/internal/vpath"
	"github.com/amjadjibon/memsh/pkg/shell/plugins"
	"github.com/spf13/afero"
	"mvdan.cc/sh/v3/interp"
)

type SedPlugin struct{}

func (SedPlugin) Name() string        { return "sed" }
func (SedPlugin) Description() string { return "stream editor for filtering and transforming text" }
func (SedPlugin) Usage() string {
	return "sed [-n] [-E|-r] [-s] [-i[SUFFIX]] [-l N] [-e SCRIPT]... [-f FILE]... [SCRIPT] [FILE...]"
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
	lineLen   int // l wrap width
}

// Script files and r/R inputs can also affect what gets written by -i.
func sedInputPath(sc plugins.ShellContext, name string, inPlace bool) (string, error) {
	abs, info, err := vpath.Resolve(sc.FS, sc.Cwd, name, vpath.Existing)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", syscall.EISDIR
	}
	if inPlace && !info.Mode().IsRegular() {
		return "", errors.New("not a regular file")
	}
	return abs, nil
}

func parseSedArgs(sc plugins.ShellContext, args []string) (*sedOptions, error) {
	o := &sedOptions{lineLen: 70}
	setLineLen := func(val string) error {
		n, err := strconv.Atoi(val)
		if err != nil || n < 0 {
			return fmt.Errorf("invalid line length: %s", val)
		}
		o.lineLen = n
		return nil
	}
	addScriptFile := func(name string) error {
		abs, err := sedInputPath(sc, name, false)
		if err != nil {
			return fmt.Errorf("couldn't open file %s: %s", name, fsErrText(err))
		}
		data, err := afero.ReadFile(sc.FS, abs)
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
			case "line-length":
				if !hasVal {
					return nil, fmt.Errorf("option '--%s' requires an argument", name)
				}
				if err := setLineLen(val); err != nil {
					return nil, err
				}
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
			case 'e', 'f', 'l':
				val := a[j+1:]
				if val == "" {
					if i+1 >= len(args) {
						return nil, fmt.Errorf("option requires an argument -- '%c'", c)
					}
					i++
					val = args[i]
				}
				switch c {
				case 'f':
					if err := addScriptFile(val); err != nil {
						return nil, err
					}
				case 'l':
					if err := setLineLen(val); err != nil {
						return nil, err
					}
				default:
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
	prog := &sedProgram{sc: sc, cmds: cmds, quiet: o.quiet, lineLen: o.lineLen, stderr: hc.Stderr}
	defer prog.close()
	if err := prog.openWriteFiles(); err != nil {
		return fmt.Errorf("sed: %w", err)
	}

	missing := false
	openFile := func(name string) (afero.File, string) {
		abs, err := sedInputPath(sc, name, o.inPlace)
		var f afero.File
		if err == nil {
			f, err = sc.FS.Open(abs)
		}
		if err != nil {
			fmt.Fprintf(hc.Stderr, "sed: can't read %s: %s\n", name, fsErrText(err))
			missing = true
			return nil, ""
		}
		return f, abs
	}

	var status int
	if o.inPlace {
		for _, name := range o.files {
			r, abs := openFile(name)
			if r == nil {
				continue
			}
			var buf bytes.Buffer
			e := newSedExec(ctx, prog, &buf, []io.Reader{r})
			status, err = e.run()
			r.Close()
			if err != nil {
				return fmt.Errorf("sed: %w", err)
			}
			if err := sedWriteInPlace(sc, name, abs, o.suffix, buf.Bytes()); err != nil {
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
			// With -i, "-" is a literal filename, never the stdin stream.
			if name == "-" {
				readers = append(readers, hc.Stdin)
			} else if r, _ := openFile(name); r != nil {
				readers = append(readers, r)
			}
		}
		out := bufio.NewWriter(hc.Stdout)
		if o.separate {
			for _, r := range readers {
				e := newSedExec(ctx, prog, out, []io.Reader{r})
				if status, err = e.run(); err != nil || e.quit {
					break
				}
			}
		} else {
			status, err = newSedExec(ctx, prog, out, readers).run()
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

func sedWriteInPlace(sc plugins.ShellContext, name, abs, suffix string, data []byte) error {
	info, err := sc.FS.Stat(abs)
	if err != nil {
		return err
	}
	if suffix != "" && suffix != "*" {
		// GNU sed substitutes the original operand for each '*'. Validate
		// the expanded name before opening either file for writing.
		backup := name + suffix
		if strings.Contains(suffix, "*") {
			backup = strings.ReplaceAll(suffix, "*", name)
		}
		dst, existing, err := vpath.Resolve(sc.FS, sc.Cwd, backup, vpath.CreateFile)
		if err != nil {
			return fmt.Errorf("cannot back up %s to %s: %s", name, backup, fsErrText(err))
		}
		if existing != nil && !existing.Mode().IsRegular() {
			return fmt.Errorf("cannot back up %s to %s: not a regular file", name, backup)
		}
		old, err := afero.ReadFile(sc.FS, abs)
		if err != nil {
			return err
		}
		if err := afero.WriteFile(sc.FS, dst, old, info.Mode().Perm()); err != nil {
			return err
		}
	}
	return afero.WriteFile(sc.FS, abs, data, info.Mode().Perm())
}

// sedProgram is the compiled script and what it shares across inputs (with
// -s or -i each file gets its own sedExec): options, and the files that w and
// R keep open for the whole run.
type sedProgram struct {
	sc      plugins.ShellContext
	cmds    []*sedCmd
	quiet   bool
	lineLen int
	stderr  io.Writer

	wfiles map[string]afero.File    // w, W and s///w targets
	rfiles map[string]*bufio.Reader // R sources, read a line at a time
	opened []io.Closer
}

// openWriteFiles creates (truncating) every file a w, W or s///w names before
// any input is read, as GNU sed does, even if the command never runs.
func (p *sedProgram) openWriteFiles() error {
	p.wfiles = make(map[string]afero.File)
	for _, c := range p.cmds {
		name := ""
		switch {
		case c.name == 'w' || c.name == 'W':
			name = c.text
		case c.sub != nil:
			name = c.sub.wfile
		}
		if name == "" || name == "/dev/stdout" || name == "/dev/stderr" || p.wfiles[name] != nil {
			continue
		}
		abs, err := resolveOutputPath(p.sc, name)
		var f afero.File
		if err == nil {
			f, err = createFile(p.sc.FS, abs)
		}
		if err != nil {
			return fmt.Errorf("couldn't open file %s: %s", name, fsErrText(err))
		}
		p.wfiles[name] = f
		p.opened = append(p.opened, f)
	}
	return nil
}

func (p *sedProgram) close() {
	for _, c := range p.opened {
		c.Close()
	}
}

// write appends s and a newline to a w file; /dev/stdout is the current
// output (the file being rewritten, under -i).
func (p *sedProgram) write(name, s string, out io.Writer) {
	var w io.Writer
	switch name {
	case "/dev/stdout":
		w = out
	case "/dev/stderr":
		w = p.stderr
	default:
		w = p.wfiles[name]
	}
	io.WriteString(w, s+"\n")
}

// readLine returns the next line of an R file, or false once it is exhausted
// or cannot be read.
func (p *sedProgram) readLine(name string) (string, bool) {
	if p.rfiles == nil {
		p.rfiles = make(map[string]*bufio.Reader)
	}
	r, ok := p.rfiles[name]
	if !ok {
		if abs, err := sedInputPath(p.sc, name, false); err == nil {
			if f, err := p.sc.FS.Open(abs); err == nil {
				r = bufio.NewReader(f)
				p.opened = append(p.opened, f)
			}
		}
		p.rfiles[name] = r
	}
	if r == nil {
		return "", false
	}
	line, err := r.ReadString('\n')
	if line == "" && err != nil {
		return "", false
	}
	return strings.TrimSuffix(line, "\n"), true
}

// sedExec runs a compiled script over one input stream.
type sedExec struct {
	*sedProgram
	ctx context.Context
	out io.Writer

	in      *sedInput
	lineNum int

	pattern, hold string
	lastRe        *sedRegex
	appendQueue   []string // a and r output, written at the end of the cycle
	substituted   bool     // for t and T
	quit          bool
}

func newSedExec(ctx context.Context, prog *sedProgram, out io.Writer, readers []io.Reader) *sedExec {
	for _, c := range prog.cmds { // range state must not leak between files with -s/-i
		c.inRange = false
	}
	return &sedExec{sedProgram: prog, ctx: ctx, out: out, in: newSedInput(ctx, readers)}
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
			abs, err := sedInputPath(e.sc, c.text, false)
			if err != nil {
				break // sed silently ignores unreadable r files
			}
			if data, err := afero.ReadFile(e.sc.FS, abs); err == nil {
				s := string(data)
				if s != "" && !strings.HasSuffix(s, "\n") {
					s += "\n"
				}
				e.appendQueue = append(e.appendQueue, s)
			}
		case 'R':
			if line, ok := e.readLine(c.text); ok {
				e.appendQueue = append(e.appendQueue, line+"\n")
			}
		case 'w':
			e.write(c.text, e.pattern, e.out)
		case 'W':
			first, _, _ := strings.Cut(e.pattern, "\n")
			e.write(c.text, first, e.out)
		case 'l':
			n := c.lineLen
			if n < 0 {
				n = e.lineLen
			}
			io.WriteString(e.out, sedList(e.pattern, n))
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
				if c.sub.wfile != "" {
					e.write(c.sub.wfile, e.pattern, e.out)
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

// sedList renders s for the l command: C escapes for \\ and control
// characters, octal for other unprintable bytes, lines wrapped with a trailing
// backslash so none is longer than width (0 or 1 = no wrapping), and a final $.
func sedList(s string, width int) string {
	var b strings.Builder
	col := 0
	emit := func(piece string) {
		n := utf8.RuneCountInString(piece)
		if width > 1 && col+n > width-1 {
			b.WriteString("\\\n")
			col = 0
		}
		b.WriteString(piece)
		col += n
	}
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == '\\':
			emit(`\\`)
		case r == '\a':
			emit(`\a`)
		case r == '\b':
			emit(`\b`)
		case r == '\f':
			emit(`\f`)
		case r == '\n':
			emit(`\n`)
		case r == '\r':
			emit(`\r`)
		case r == '\t':
			emit(`\t`)
		case r == '\v':
			emit(`\v`)
		case r == utf8.RuneError && size <= 1, !unicode.IsPrint(r):
			for _, c := range []byte(s[i : i+size]) {
				emit(fmt.Sprintf("\\%03o", c))
			}
		default:
			emit(s[i : i+size])
		}
		i += size
	}
	b.WriteString("$\n")
	return b.String()
}
