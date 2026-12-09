package native

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// sedAddrKind is the kind of a sed address.
type sedAddrKind int

const (
	sedAddrNone  sedAddrKind = iota
	sedAddrLine              // N
	sedAddrLast              // $
	sedAddrRegex             // /re/
	sedAddrStep              // first~step (GNU)
	sedAddrPlus              // +N, only as the end of a range (GNU)
)

type sedAddr struct {
	kind  sedAddrKind
	line  int
	step  int
	regex *sedRegex
}

// sedRegex is a compiled address or s/// pattern. A nil re means the empty
// regex, which reuses the last regex applied.
type sedRegex struct {
	re *regexp.Regexp
}

type sedCmd struct {
	addr1, addr2 sedAddr
	negate       bool
	name         byte

	// Range state, per command.
	inRange  bool
	rangeEnd int // last line of a +N or numeric range once it started

	text    string // a, i, c text; b, t, T label; r, R, w, W filename
	block   int    // for '{': index just past the matching '}'
	jump    int    // for b, t, T: resolved target index (-1 = end of script)
	code    int    // q, Q exit code
	lineLen int    // l wrap width; -1 = the -l option's

	// s///
	sub *sedSubst

	// y///
	ySrc, yDst []rune
}

type sedSubst struct {
	regex       *sedRegex
	repl        []sedReplPart
	global      bool
	occurrence  int // replace only the Nth match (and later ones with g)
	print       bool
	insensitive bool
	wfile       string // w flag: also write the result here
}

// sedReplPart is a literal, a group reference (& is group 0), or a GNU case
// conversion (\U \L \E \u \l).
type sedReplPart struct {
	literal string
	group   int // -1 for a literal or case part
	caseOp  byte
}

type sedParser struct {
	src      string
	pos      int
	extended bool
	cmds     []*sedCmd
}

func (p *sedParser) errorf(format string, args ...any) error {
	return fmt.Errorf("-e expression #1, char %d: %s", p.pos, fmt.Sprintf(format, args...))
}

func (p *sedParser) eof() bool { return p.pos >= len(p.src) }

func (p *sedParser) peek() byte {
	if p.eof() {
		return 0
	}
	return p.src[p.pos]
}

func (p *sedParser) skipSpace() {
	for !p.eof() && (p.src[p.pos] == ' ' || p.src[p.pos] == '\t') {
		p.pos++
	}
}

// parseSedScript compiles a sed script into a flat command list. Blocks keep
// the index past their closing brace; branches are resolved to indexes.
func parseSedScript(script string, extended bool) ([]*sedCmd, error) {
	p := &sedParser{src: script, extended: extended}
	var open []int
	labels := map[string]int{}
	for {
		for !p.eof() && strings.IndexByte(" \t\n;", p.peek()) >= 0 {
			p.pos++
		}
		if p.eof() {
			break
		}
		if p.peek() == '#' {
			for !p.eof() && p.peek() != '\n' {
				p.pos++
			}
			continue
		}
		cmd := &sedCmd{jump: -1}
		var err error
		if cmd.addr1, err = p.parseAddr(); err != nil {
			return nil, err
		}
		if cmd.addr1.kind != sedAddrNone && p.peek() == ',' {
			p.pos++
			p.skipSpace()
			if cmd.addr2, err = p.parseAddr(); err != nil {
				return nil, err
			}
			if cmd.addr2.kind == sedAddrNone {
				return nil, p.errorf("unexpected `,'")
			}
		}
		if cmd.addr1.kind == sedAddrLine && cmd.addr1.line == 0 &&
			(cmd.addr2.kind != sedAddrRegex) {
			return nil, p.errorf("invalid usage of line address 0")
		}
		p.skipSpace()
		for p.peek() == '!' {
			cmd.negate = true
			p.pos++
			p.skipSpace()
		}
		if p.eof() {
			return nil, p.errorf("missing command")
		}
		cmd.name = p.src[p.pos]
		p.pos++
		if err := p.parseCmdArgs(cmd, labels); err != nil {
			return nil, err
		}
		switch cmd.name {
		case '{':
			open = append(open, len(p.cmds))
		case '}':
			if cmd.addr1.kind != sedAddrNone {
				return nil, p.errorf("} doesn't want any addresses")
			}
			if len(open) == 0 {
				return nil, p.errorf("unexpected `}'")
			}
			p.cmds[open[len(open)-1]].block = len(p.cmds) + 1
			open = open[:len(open)-1]
		}
		p.cmds = append(p.cmds, cmd)
	}
	if len(open) > 0 {
		return nil, p.errorf("unmatched `{'")
	}
	for _, c := range p.cmds {
		if (c.name == 'b' || c.name == 't' || c.name == 'T') && c.text != "" {
			idx, ok := labels[c.text]
			if !ok {
				return nil, fmt.Errorf("can't find label for jump to `%s'", c.text)
			}
			c.jump = idx
		}
	}
	return p.cmds, nil
}

func (p *sedParser) parseAddr() (sedAddr, error) {
	c := p.peek()
	switch {
	case c >= '0' && c <= '9':
		n := p.readNumber()
		if p.peek() == '~' {
			p.pos++
			step := p.readNumber()
			return sedAddr{kind: sedAddrStep, line: n, step: step}, nil
		}
		return sedAddr{kind: sedAddrLine, line: n}, nil
	case c == '+':
		p.pos++
		return sedAddr{kind: sedAddrPlus, line: p.readNumber()}, nil
	case c == '$':
		p.pos++
		return sedAddr{kind: sedAddrLast}, nil
	case c == '/' || c == '\\':
		delim := byte('/')
		if c == '\\' {
			p.pos++
			if p.eof() {
				return sedAddr{}, p.errorf("unexpected end of script")
			}
			delim = p.peek()
		}
		p.pos++
		pat, err := p.readDelimited(delim, true)
		if err != nil {
			return sedAddr{}, err
		}
		insensitive := false
		for p.peek() == 'I' || p.peek() == 'M' {
			if p.peek() == 'I' {
				insensitive = true
			}
			p.pos++
		}
		re, err := compileSedRegex(pat, p.extended, insensitive)
		if err != nil {
			return sedAddr{}, p.errorf("%v", err)
		}
		return sedAddr{kind: sedAddrRegex, regex: re}, nil
	}
	return sedAddr{}, nil
}

func (p *sedParser) readNumber() int {
	start := p.pos
	for !p.eof() && p.peek() >= '0' && p.peek() <= '9' {
		p.pos++
	}
	n, _ := strconv.Atoi(p.src[start:p.pos])
	return n
}

// readDelimited reads up to an unescaped delim and consumes it. "\delim"
// becomes delim and a backslash-newline a newline; other escapes are kept for
// the regex or replacement parser. In a regex, delim inside [...] is literal.
func (p *sedParser) readDelimited(delim byte, inRegex bool) (string, error) {
	var b strings.Builder
	inBracket := false
	for !p.eof() {
		c := p.src[p.pos]
		switch {
		case c == '\\' && p.pos+1 < len(p.src):
			next := p.src[p.pos+1]
			switch {
			case next == delim && delim != '\n':
				b.WriteByte(delim)
			case next == '\n':
				b.WriteByte('\n')
			default:
				b.WriteByte('\\')
				b.WriteByte(next)
			}
			p.pos += 2
			continue
		case inRegex && c == '[' && !inBracket:
			inBracket = true
			b.WriteByte(c)
			p.pos++
			// A ] right after [ or [^ is literal.
			if p.peek() == '^' {
				b.WriteByte('^')
				p.pos++
			}
			if p.peek() == ']' {
				b.WriteByte(']')
				p.pos++
			}
			continue
		case inBracket && c == '[' && p.pos+1 < len(p.src) && strings.IndexByte(":.=", p.src[p.pos+1]) >= 0:
			// [:class:], [.coll.], [=equiv=]: copy through to the closer.
			end := strings.Index(p.src[p.pos+2:], string(p.src[p.pos+1])+"]")
			if end >= 0 {
				b.WriteString(p.src[p.pos : p.pos+2+end+2])
				p.pos += 2 + end + 2
				continue
			}
		case inBracket && c == ']':
			inBracket = false
		case c == delim && !inBracket:
			p.pos++
			return b.String(), nil
		case c == '\n' && !inBracket:
			return "", p.errorf("unterminated address regex")
		}
		b.WriteByte(c)
		p.pos++
	}
	return "", p.errorf("unterminated `%c' command", delim)
}

func (p *sedParser) parseCmdArgs(cmd *sedCmd, labels map[string]int) error {
	switch cmd.name {
	case '{':
		return nil // commands may follow on the same line
	case '}', '=', 'd', 'D', 'g', 'G', 'h', 'H', 'n', 'N', 'p', 'P', 'x', 'z':
		return p.endCmd()
	case ':':
		if cmd.addr1.kind != sedAddrNone {
			return p.errorf(": doesn't want any addresses")
		}
		p.skipSpace()
		label := p.readLabel()
		if label == "" {
			return p.errorf("\":\" lacks a label")
		}
		labels[label] = len(p.cmds)
		return nil
	case 'b', 't', 'T':
		p.skipSpace()
		cmd.text = p.readLabel()
		return p.endCmd()
	case 'q', 'Q':
		p.skipSpace()
		cmd.code = p.readNumber()
		return p.endCmd()
	case 'a', 'i', 'c':
		cmd.text = p.readText()
		return nil
	case 'r', 'R', 'w', 'W':
		p.skipSpace()
		cmd.text = p.readToEOL()
		if cmd.text == "" {
			return p.errorf("missing filename in r/R/w/W commands")
		}
		return nil
	case 'l':
		p.skipSpace()
		cmd.lineLen = -1
		if !p.eof() && p.peek() >= '0' && p.peek() <= '9' {
			cmd.lineLen = p.readNumber()
		}
		return p.endCmd()
	case 'e':
		return p.errorf("the `e' command is not supported")
	case 's':
		return p.parseSubst(cmd)
	case 'y':
		return p.parseY(cmd)
	}
	return p.errorf("unknown command: `%c'", cmd.name)
}

// endCmd accepts what may follow a command: spaces, then ; } # or newline.
func (p *sedParser) endCmd() error {
	p.skipSpace()
	if p.eof() {
		return nil
	}
	switch p.peek() {
	case ';', '\n':
		p.pos++
		return nil
	case '}', '#':
		return nil
	}
	return p.errorf("extra characters after command")
}

// readLabel reads a label up to ; newline or }, so "/x/{s/a/b/;b}" works.
func (p *sedParser) readLabel() string {
	start := p.pos
	for !p.eof() && p.peek() != ';' && p.peek() != '\n' && p.peek() != '}' {
		p.pos++
	}
	return strings.TrimSpace(p.src[start:p.pos])
}

func (p *sedParser) readToEOL() string {
	start := p.pos
	for !p.eof() && p.peek() != '\n' {
		p.pos++
	}
	return p.src[start:p.pos]
}

// readText reads a, i, c text: GNU one-line "a text" or POSIX "a\<newline>text",
// where a backslash-newline continues the text onto the next line.
func (p *sedParser) readText() string {
	p.skipSpace()
	if p.peek() == '\\' {
		p.pos++
		if p.peek() == '\n' {
			p.pos++
		}
	}
	var b strings.Builder
	for !p.eof() {
		c := p.src[p.pos]
		if c == '\\' && p.pos+1 < len(p.src) {
			b.WriteByte(p.src[p.pos+1])
			p.pos += 2
			continue
		}
		if c == '\n' {
			p.pos++
			break
		}
		b.WriteByte(c)
		p.pos++
	}
	return b.String()
}

func (p *sedParser) parseSubst(cmd *sedCmd) error {
	if p.eof() || p.peek() == '\n' || p.peek() == '\\' {
		return p.errorf("unterminated `s' command")
	}
	delim := p.peek()
	p.pos++
	pat, err := p.readDelimited(delim, true)
	if err != nil {
		return p.errorf("unterminated `s' command")
	}
	repl, err := p.readDelimited(delim, false)
	if err != nil {
		return p.errorf("unterminated `s' command")
	}
	sub := &sedSubst{}
	for !p.eof() {
		c := p.peek()
		switch {
		case c == 'g':
			sub.global = true
		case c == 'p':
			sub.print = true
		case c == 'i' || c == 'I':
			sub.insensitive = true
		case c == 'm' || c == 'M':
		case c >= '1' && c <= '9':
			sub.occurrence = p.readNumber()
			continue
		case c == 'w':
			p.pos++
			p.skipSpace()
			if sub.wfile = p.readToEOL(); sub.wfile == "" {
				return p.errorf("missing filename in r/R/w/W commands")
			}
			goto done
		case c == 'e':
			return p.errorf("the `e' flag of the `s' command is not supported")
		default:
			goto done
		}
		p.pos++
	}
done:
	if err := p.endCmd(); err != nil {
		return p.errorf("unknown option to `s'")
	}
	if sub.regex, err = compileSedRegex(pat, p.extended, sub.insensitive); err != nil {
		return p.errorf("%v", err)
	}
	if sub.repl, err = parseSedReplacement(repl); err != nil {
		return p.errorf("%v", err)
	}
	cmd.sub = sub
	return nil
}

func (p *sedParser) parseY(cmd *sedCmd) error {
	if p.eof() {
		return p.errorf("unterminated `y' command")
	}
	delim := p.peek()
	p.pos++
	src, err := p.readDelimited(delim, false)
	if err != nil {
		return p.errorf("unterminated `y' command")
	}
	dst, err := p.readDelimited(delim, false)
	if err != nil {
		return p.errorf("unterminated `y' command")
	}
	cmd.ySrc, cmd.yDst = []rune(unescapeY(src)), []rune(unescapeY(dst))
	if len(cmd.ySrc) != len(cmd.yDst) {
		return p.errorf("strings for `y' command are different lengths")
	}
	return p.endCmd()
}

func unescapeY(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			default:
				b.WriteByte(s[i])
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func parseSedReplacement(s string) ([]sedReplPart, error) {
	var parts []sedReplPart
	var lit strings.Builder
	flush := func() {
		if lit.Len() > 0 {
			parts = append(parts, sedReplPart{literal: lit.String(), group: -1})
			lit.Reset()
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '&':
			flush()
			parts = append(parts, sedReplPart{group: 0})
		case c == '\\' && i+1 < len(s):
			i++
			n := s[i]
			switch {
			case n >= '0' && n <= '9':
				flush()
				parts = append(parts, sedReplPart{group: int(n - '0')})
			case n == 'n':
				lit.WriteByte('\n')
			case n == 't':
				lit.WriteByte('\t')
			case n == 'U' || n == 'L' || n == 'E' || n == 'u' || n == 'l':
				flush()
				parts = append(parts, sedReplPart{group: -1, caseOp: n})
			default:
				lit.WriteByte(n)
			}
		default:
			lit.WriteByte(c)
		}
	}
	flush()
	return parts, nil
}

// compileSedRegex translates a POSIX BRE (or ERE when extended) into Go RE2
// syntax. An empty pattern returns a regex with a nil re: reuse the last one.
func compileSedRegex(pat string, extended, insensitive bool) (*sedRegex, error) {
	if pat == "" {
		return &sedRegex{}, nil
	}
	translated, err := translateSedRegex(pat, extended)
	if err != nil {
		return nil, err
	}
	if insensitive {
		translated = "(?i)" + translated
	}
	re, err := regexp.Compile(translated)
	if err != nil {
		return nil, fmt.Errorf("invalid regex %q: %v", pat, err)
	}
	return &sedRegex{re: re}, nil
}

func translateSedRegex(pat string, extended bool) (string, error) {
	var b strings.Builder
	atStart := true // a BRE '*' here is literal
	for i := 0; i < len(pat); {
		c := pat[i]
		switch {
		case c == '[':
			end := sedBracketEnd(pat, i)
			if end < 0 {
				return "", fmt.Errorf("unterminated [")
			}
			b.WriteString(pat[i : end+1])
			i = end + 1
			atStart = false
			continue
		case c == '\\' && i+1 < len(pat):
			n := pat[i+1]
			i += 2
			switch {
			case n >= '1' && n <= '9':
				return "", fmt.Errorf("back-references in patterns are not supported")
			case n == 'n':
				b.WriteString(`\n`)
			case n == 't':
				b.WriteString(`\t`)
			case n == '<' || n == '>':
				b.WriteString(`\b`)
			case n == '`':
				b.WriteString(`\A`)
			case n == '\'':
				b.WriteString(`\z`)
			case !extended && strings.IndexByte("(){}+?|", n) >= 0:
				b.WriteByte(n) // BRE \( \) \{ \} \+ \? \| are operators
				atStart = n == '(' || n == '|'
				continue
			case strings.IndexByte(`wWsSbB.*[]^$\/&+?(){}|`, n) >= 0:
				b.WriteByte('\\')
				b.WriteByte(n)
			default:
				r, size := utf8.DecodeRuneInString(pat[i-1:])
				b.WriteString(regexp.QuoteMeta(string(r)))
				i += size - 1
			}
			atStart = false
			continue
		case !extended && strings.IndexByte("(){}+?|", c) >= 0:
			b.WriteByte('\\') // literal in a BRE
			b.WriteByte(c)
		case c == '*' && atStart:
			b.WriteString(`\*`)
		case c == '^' && !extended && !atStart:
			b.WriteString(`\^`) // only an anchor at the start of a BRE
		default:
			b.WriteByte(c)
		}
		atStart = extended && (c == '(' || c == '|') || (c == '^' && atStart)
		i++
	}
	return b.String(), nil
}

// sedBracketEnd returns the index of the ] closing the bracket expression
// that starts at pat[start], or -1.
func sedBracketEnd(pat string, start int) int {
	i := start + 1
	if i < len(pat) && pat[i] == '^' {
		i++
	}
	if i < len(pat) && pat[i] == ']' {
		i++
	}
	for i < len(pat) {
		switch {
		case pat[i] == '[' && i+1 < len(pat) && strings.IndexByte(":.=", pat[i+1]) >= 0:
			end := strings.Index(pat[i+2:], string(pat[i+1])+"]")
			if end < 0 {
				return -1
			}
			i += 2 + end + 2
		case pat[i] == ']':
			return i
		default:
			i++
		}
	}
	return -1
}
