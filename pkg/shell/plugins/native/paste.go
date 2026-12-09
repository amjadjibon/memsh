package native

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/amjadjibon/memsh/pkg/shell/plugins"
	"mvdan.cc/sh/v3/interp"
)

// PastePlugin implements `paste` — merge lines of files side by side.
//
//	paste [-s] [-d LIST] FILE...
//	paste -      read that column from stdin; "paste - -" pairs lines
type PastePlugin struct{}

func (PastePlugin) Name() string        { return "paste" }
func (PastePlugin) Description() string { return "merge lines of files" }
func (PastePlugin) Usage() string       { return "paste [-s] [-d LIST] [FILE...]" }

var _ plugins.PluginInfo = PastePlugin{}

// parsePasteDelims expands -d's LIST, which paste cycles through: \n, \t,
// \\ and \0 (no delimiter) are escapes.
func parsePasteDelims(list string) ([]string, error) {
	var out []string
	for i := 0; i < len(list); i++ {
		c := list[i]
		if c != '\\' {
			out = append(out, string(c))
			continue
		}
		if i+1 >= len(list) {
			return nil, fmt.Errorf("delimiter list ends with an unescaped backslash: %s", list)
		}
		i++
		switch list[i] {
		case 'n':
			out = append(out, "\n")
		case 't':
			out = append(out, "\t")
		case '0':
			out = append(out, "")
		default:
			out = append(out, string(list[i]))
		}
	}
	if len(out) == 0 {
		out = []string{""}
	}
	return out, nil
}

func (PastePlugin) Run(ctx context.Context, args []string) error {
	hc := interp.HandlerCtx(ctx)
	sc := plugins.ShellCtx(ctx)

	delimList, serial := "\t", false
	var files []string
	for i := 1; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			files = append(files, args[i+1:]...)
			break
		}
		if len(a) < 2 || a[0] != '-' {
			files = append(files, a)
			continue
		}
		if strings.HasPrefix(a, "--") {
			name, val, hasVal := strings.Cut(a[2:], "=")
			switch name {
			case "serial":
				serial = true
			case "delimiters":
				if !hasVal {
					if i+1 >= len(args) {
						return fmt.Errorf("paste: option '--delimiters' requires an argument")
					}
					i++
					val = args[i]
				}
				delimList = val
			default:
				return fmt.Errorf("paste: unrecognized option '%s'", a)
			}
			continue
		}
		for j := 1; j < len(a); j++ {
			switch c := a[j]; c {
			case 's':
				serial = true
			case 'd':
				v := a[j+1:]
				if v == "" {
					if i+1 >= len(args) {
						return fmt.Errorf("paste: option requires an argument -- 'd'")
					}
					i++
					v = args[i]
				}
				delimList = v
				j = len(a)
			default:
				return fmt.Errorf("paste: invalid option -- '%c'", c)
			}
		}
	}
	delims, err := parsePasteDelims(delimList)
	if err != nil {
		return fmt.Errorf("paste: %w", err)
	}
	if len(files) == 0 {
		files = []string{"-"}
	}

	// Every "-" shares one reader, so "paste - -" takes alternate lines.
	stdin := bufio.NewReader(&contextReader{ctx: ctx, r: hc.Stdin})
	readers := make([]*bufio.Reader, len(files))
	for i, f := range files {
		if f == "-" {
			readers[i] = stdin
			continue
		}
		fh, err := sc.FS.Open(sc.ResolvePath(f))
		if err != nil {
			fmt.Fprintf(hc.Stderr, "paste: %s: %s\n", f, sedErrText(err))
			return interp.ExitStatus(1)
		}
		defer fh.Close()
		readers[i] = bufio.NewReader(&contextReader{ctx: ctx, r: fh})
	}

	out := bufio.NewWriter(hc.Stdout)
	defer out.Flush()
	readLine := func(r *bufio.Reader) (string, bool, error) {
		line, err := r.ReadString('\n')
		if err != nil && err != io.EOF {
			return "", false, err
		}
		return strings.TrimSuffix(line, "\n"), line != "", nil
	}

	if serial {
		for _, r := range readers {
			for n := 0; ; n++ {
				line, ok, err := readLine(r)
				if err != nil {
					return fmt.Errorf("paste: %w", err)
				}
				if !ok {
					break
				}
				if n > 0 {
					out.WriteString(delims[(n-1)%len(delims)])
				}
				out.WriteString(line)
			}
			out.WriteByte('\n')
		}
		return nil
	}

	done := make([]bool, len(readers))
	for {
		var row strings.Builder
		alive := false
		for i, r := range readers {
			if i > 0 {
				row.WriteString(delims[(i-1)%len(delims)])
			}
			if done[i] {
				continue
			}
			line, ok, err := readLine(r)
			if err != nil {
				return fmt.Errorf("paste: %w", err)
			}
			if !ok {
				done[i] = true
				continue
			}
			row.WriteString(line)
			alive = true
		}
		if !alive {
			return nil
		}
		out.WriteString(row.String())
		out.WriteByte('\n')
	}
}
