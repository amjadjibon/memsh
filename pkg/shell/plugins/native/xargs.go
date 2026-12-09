package native

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/amjadjibon/memsh/pkg/shell/plugins"
	"mvdan.cc/sh/v3/interp"
)

type XargsPlugin struct{}

func (XargsPlugin) Name() string        { return "xargs" }
func (XargsPlugin) Description() string { return "build and execute command lines from input" }
func (XargsPlugin) Usage() string {
	return "xargs [-0rt] [-d DELIM] [-n MAX-ARGS] [-L MAX-LINES] [-I REPLACE] [-a FILE] [-E EOF] [command [args...]]"
}
func (XargsPlugin) Run(ctx context.Context, args []string) error { return runXargs(ctx, args) }

var _ plugins.PluginInfo = XargsPlugin{}

type xargsOptions struct {
	delim     string // "" = blank-separated with quotes; otherwise exact
	hasDelim  bool
	maxArgs   int
	maxLines  int
	replace   string
	noEmpty   bool
	trace     bool
	argFile   string
	eofString string
	command   []string
}

func parseXargsArgs(args []string) (*xargsOptions, error) {
	o := &xargsOptions{}
	positiveInt := func(opt, v string) (int, error) {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return 0, fmt.Errorf("invalid number \"%s\" for -%s option", v, opt)
		}
		return n, nil
	}
	set := func(opt, v string) error {
		var err error
		switch opt {
		case "n", "max-args":
			o.maxArgs, err = positiveInt("n", v)
		case "L", "max-lines":
			o.maxLines, err = positiveInt("L", v)
		case "I", "replace":
			o.replace, o.maxLines = v, 1
		case "d", "delimiter":
			o.delim, err = parseXargsDelim(v)
			o.hasDelim = true
		case "a", "arg-file":
			o.argFile = v
		case "E", "eof":
			o.eofString = v
		case "P", "max-procs", "s", "max-chars":
			// Commands run one at a time and argument lists have no size
			// limit here, so these only need to be valid numbers.
			if _, convErr := strconv.Atoi(v); convErr != nil {
				err = fmt.Errorf("invalid number \"%s\" for -%s option", v, opt)
			}
		}
		return err
	}
	valued := "nLIdaEPs"
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			o.command = args[i+1:]
			break
		}
		if len(a) < 2 || a[0] != '-' {
			o.command = args[i:]
			break
		}
		if strings.HasPrefix(a, "--") {
			name, val, hasVal := strings.Cut(a[2:], "=")
			switch name {
			case "null":
				o.delim, o.hasDelim = "\x00", true
			case "no-run-if-empty":
				o.noEmpty = true
			case "verbose":
				o.trace = true
			case "exit", "interactive", "open-tty":
				if name != "exit" {
					return nil, fmt.Errorf("--%s is not supported", name)
				}
			case "replace":
				if !hasVal {
					val = "{}"
				}
				_ = set(name, val)
			case "max-args", "max-lines", "delimiter", "arg-file", "eof", "max-procs", "max-chars":
				if !hasVal {
					if i+1 >= len(args) {
						return nil, fmt.Errorf("option '--%s' requires an argument", name)
					}
					i++
					val = args[i]
				}
				if err := set(name, val); err != nil {
					return nil, err
				}
			default:
				return nil, fmt.Errorf("unrecognized option '--%s'", name)
			}
			continue
		}
		for j := 1; j < len(a); j++ {
			c := a[j]
			switch {
			case c == '0':
				o.delim, o.hasDelim = "\x00", true
			case c == 'r':
				o.noEmpty = true
			case c == 't':
				o.trace = true
			case c == 'x':
			case c == 'i': // -i[REPLACE], the old spelling of -I
				o.replace, o.maxLines = a[j+1:], 1
				if o.replace == "" {
					o.replace = "{}"
				}
				j = len(a)
			case c == 'e': // -e[EOF], the old spelling of -E
				o.eofString = a[j+1:]
				j = len(a)
			case c == 'l': // -l[N], the old spelling of -L
				n := 1
				if rest := a[j+1:]; rest != "" {
					var err error
					if n, err = positiveInt("l", rest); err != nil {
						return nil, err
					}
				}
				o.maxLines = n
				j = len(a)
			case strings.IndexByte(valued, c) >= 0:
				v := a[j+1:]
				if v == "" {
					if i+1 >= len(args) {
						return nil, fmt.Errorf("option requires an argument -- '%c'", c)
					}
					i++
					v = args[i]
				}
				if err := set(string(c), v); err != nil {
					return nil, err
				}
				j = len(a)
			default:
				return nil, fmt.Errorf("invalid option -- '%c'", c)
			}
		}
	}
	if len(o.command) == 0 {
		o.command = []string{"echo"}
	}
	return o, nil
}

// parseXargsDelim reads -d's argument: one character or an escape such as
// \n, \t, \0, \\, \xHH or \ooo.
func parseXargsDelim(v string) (string, error) {
	if len(v) == 1 {
		return v, nil
	}
	if v[0] == '\\' && len(v) >= 2 {
		switch v[1] {
		case 'n':
			return "\n", nil
		case 't':
			return "\t", nil
		case '\\':
			return `\`, nil
		case 'x':
			if n, err := strconv.ParseUint(v[2:], 16, 8); err == nil {
				return string([]byte{byte(n)}), nil
			}
		default:
			if n, err := strconv.ParseUint(v[1:], 8, 8); err == nil {
				return string([]byte{byte(n)}), nil
			}
		}
	}
	return "", fmt.Errorf("invalid input delimiter specification %s: the delimiter must be either a single character or an escape sequence starting with \\", v)
}

// xargsItem is one input argument and the input line it ended on.
type xargsItem struct {
	text    string
	endLine bool
}

// readXargsItems splits input as GNU xargs does: with a delimiter, items are
// exact; otherwise blanks and newlines separate them, quotes group, and a
// backslash escapes the next character. -I takes whole lines instead.
func readXargsItems(r *bufio.Reader, o *xargsOptions) ([]xargsItem, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	s := string(data)
	var items []xargsItem
	if o.hasDelim {
		parts := strings.Split(s, o.delim)
		if len(parts) > 0 && parts[len(parts)-1] == "" {
			parts = parts[:len(parts)-1]
		}
		for _, p := range parts {
			items = append(items, xargsItem{text: p, endLine: true})
		}
		return items, nil
	}
	if o.replace != "" {
		for _, line := range strings.Split(strings.TrimSuffix(s, "\n"), "\n") {
			if line = strings.TrimLeft(line, " \t"); line != "" {
				items = append(items, xargsItem{text: line, endLine: true})
			}
		}
		return items, nil
	}
	var cur strings.Builder
	inItem := false
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			} else if c == '\n' {
				return nil, fmt.Errorf("unmatched %s quote; by default quotes are special to xargs unless you use the -0 option", quoteName(quote))
			} else {
				cur.WriteByte(c)
			}
		case c == '\'' || c == '"':
			quote, inItem = c, true
		case c == '\\' && i+1 < len(s):
			i++
			cur.WriteByte(s[i])
			inItem = true
		case c == ' ' || c == '\t' || c == '\n':
			if inItem {
				items = append(items, xargsItem{text: cur.String()})
				cur.Reset()
				inItem = false
			}
			if c == '\n' && len(items) > 0 {
				items[len(items)-1].endLine = true
			}
		default:
			cur.WriteByte(c)
			inItem = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unmatched %s quote; by default quotes are special to xargs unless you use the -0 option", quoteName(quote))
	}
	if inItem {
		items = append(items, xargsItem{text: cur.String(), endLine: true})
	}
	return items, nil
}

func quoteName(q byte) string {
	if q == '"' {
		return "double"
	}
	return "single"
}

func runXargs(ctx context.Context, args []string) error {
	hc := interp.HandlerCtx(ctx)
	sc := plugins.ShellCtx(ctx)

	o, err := parseXargsArgs(args[1:])
	if err != nil {
		return fmt.Errorf("xargs: %w", err)
	}
	var in io.Reader = hc.Stdin
	if o.argFile != "" {
		f, err := sc.FS.Open(sc.ResolvePath(o.argFile))
		if err != nil {
			return fmt.Errorf("xargs: %s: %s", o.argFile, sedErrText(err))
		}
		defer f.Close()
		in = f
	}
	items, err := readXargsItems(bufio.NewReader(&contextReader{ctx: ctx, r: in}), o)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("xargs: %w", err)
	}
	if o.eofString != "" {
		for i, it := range items {
			if it.text == o.eofString {
				items = items[:i]
				break
			}
		}
	}

	if len(items) == 0 {
		if o.noEmpty || o.replace != "" {
			return nil
		}
		return xargsStatus(runXargsCommand(ctx, hc, sc, o, o.command))
	}

	failed := false
	for len(items) > 0 {
		n := batchSize(items, o)
		batch := items[:n]
		items = items[n:]

		var argv []string
		if o.replace != "" {
			for _, a := range o.command {
				argv = append(argv, strings.ReplaceAll(a, o.replace, batch[0].text))
			}
		} else {
			argv = append([]string(nil), o.command...)
			for _, it := range batch {
				argv = append(argv, it.text)
			}
		}
		code := runXargsCommand(ctx, hc, sc, o, argv)
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case code == 255:
			fmt.Fprintf(hc.Stderr, "xargs: %s: exited with status 255; aborting\n", argv[0])
			return interp.ExitStatus(124)
		case code == 126 || code == 127:
			return interp.ExitStatus(uint8(code))
		case code != 0:
			failed = true
		}
	}
	if failed {
		return interp.ExitStatus(123)
	}
	return nil
}

// batchSize is how many items the next command takes under -n and -L.
func batchSize(items []xargsItem, o *xargsOptions) int {
	n := len(items)
	if o.maxLines > 0 {
		lines := 0
		for i, it := range items {
			if it.endLine {
				lines++
				if lines == o.maxLines {
					n = i + 1
					break
				}
			}
		}
	}
	if o.maxArgs > 0 && o.maxArgs < n {
		n = o.maxArgs
	}
	return n
}

// runXargsCommand runs argv and returns its exit status, reporting errors the
// command did not print itself.
func runXargsCommand(ctx context.Context, hc interp.HandlerContext, sc plugins.ShellContext, o *xargsOptions, argv []string) int {
	if o.trace {
		fmt.Fprintln(hc.Stderr, strings.Join(argv, " "))
	}
	err := sc.Exec(ctx, argv)
	if err == nil {
		return 0
	}
	var status interp.ExitStatus
	if errors.As(err, &status) {
		return int(status)
	}
	if errors.Is(err, plugins.ErrCommandNotFound) {
		fmt.Fprintf(hc.Stderr, "xargs: %s: No such file or directory\n", argv[0])
		return 127
	}
	if ctx.Err() == nil {
		fmt.Fprintln(hc.Stderr, err)
	}
	return 1
}

func xargsStatus(code int) error {
	switch {
	case code == 0:
		return nil
	case code == 126 || code == 127:
		return interp.ExitStatus(uint8(code))
	case code == 255:
		return interp.ExitStatus(124)
	}
	return interp.ExitStatus(123)
}
