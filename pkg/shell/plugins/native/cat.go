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

type CatPlugin struct{}

func (CatPlugin) Name() string        { return "cat" }
func (CatPlugin) Description() string { return "concatenate and print files" }
func (CatPlugin) Usage() string       { return "cat [-AbeEnstTuv] [file...]" }
func (CatPlugin) Run(ctx context.Context, args []string) error {
	return runCat(ctx, args)
}

var _ plugins.PluginInfo = CatPlugin{}

// catFormat holds cat's output options and the state that carries across
// files: GNU cat keeps numbering lines and squeezing blanks between them.
type catFormat struct {
	number, numberNonBlank, squeeze     bool
	showEnds, showTabs, showNonPrinting bool

	line      int
	prevBlank bool
}

func (f *catFormat) plain() bool {
	return !f.number && !f.numberNonBlank && !f.squeeze && !f.showEnds && !f.showTabs && !f.showNonPrinting
}

func parseCatArgs(args []string) (*catFormat, []string, error) {
	f := &catFormat{}
	long := map[string]string{
		"show-all": "A", "number-nonblank": "b", "show-ends": "E", "number": "n",
		"squeeze-blank": "s", "show-tabs": "T", "show-nonprinting": "v",
	}
	var files []string
	for i, a := range args {
		if a == "--" {
			files = append(files, args[i+1:]...)
			break
		}
		if len(a) < 2 || a[0] != '-' {
			files = append(files, a)
			continue
		}
		flags := a[1:]
		if strings.HasPrefix(a, "--") {
			short, ok := long[a[2:]]
			if !ok {
				return nil, nil, fmt.Errorf("unrecognized option '%s'", a)
			}
			flags = short
		}
		for _, c := range flags {
			switch c {
			case 'A':
				f.showNonPrinting, f.showEnds, f.showTabs = true, true, true
			case 'b':
				f.numberNonBlank = true
			case 'e':
				f.showNonPrinting, f.showEnds = true, true
			case 'E':
				f.showEnds = true
			case 'n':
				f.number = true
			case 's':
				f.squeeze = true
			case 't':
				f.showNonPrinting, f.showTabs = true, true
			case 'T':
				f.showTabs = true
			case 'u':
			case 'v':
				f.showNonPrinting = true
			default:
				return nil, nil, fmt.Errorf("invalid option -- '%c'", c)
			}
		}
	}
	return f, files, nil
}

func runCat(ctx context.Context, args []string) error {
	hc := interp.HandlerCtx(ctx)
	sc := plugins.ShellCtx(ctx)

	f, files, err := parseCatArgs(args[1:])
	if err != nil {
		return fmt.Errorf("cat: %w", err)
	}
	if len(files) == 0 {
		files = []string{"-"}
	}

	out := bufio.NewWriter(hc.Stdout)
	defer out.Flush()
	failed := false
	for _, target := range files {
		var r io.Reader = hc.Stdin
		if target != "-" {
			file, err := sc.FS.Open(sc.ResolvePath(target))
			if err == nil {
				if info, statErr := file.Stat(); statErr == nil && info.IsDir() {
					file.Close()
					fmt.Fprintf(hc.Stderr, "cat: %s: Is a directory\n", target)
					failed = true
					continue
				}
			}
			if err != nil {
				fmt.Fprintf(hc.Stderr, "cat: %s: No such file or directory\n", target)
				failed = true
				continue
			}
			defer file.Close()
			r = file
		}
		if f.plain() {
			if err := out.Flush(); err != nil {
				return err
			}
			_, err = copyWithContext(ctx, hc.Stdout, r)
		} else {
			err = f.copy(out, bufio.NewReader(&contextReader{ctx: ctx, r: r}))
		}
		if ctx.Err() != nil {
			return nil // interrupted, e.g. Ctrl-C on an interactive cat
		}
		if err != nil {
			return err
		}
	}
	if failed {
		return interp.ExitStatus(1)
	}
	return nil
}

func (f *catFormat) copy(w *bufio.Writer, r *bufio.Reader) error {
	for {
		line, err := r.ReadString('\n')
		if line != "" {
			f.writeLine(w, line)
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (f *catFormat) writeLine(w *bufio.Writer, line string) {
	body, hasNL := strings.CutSuffix(line, "\n")
	blank := body == "" && hasNL
	if f.squeeze && blank && f.prevBlank {
		return
	}
	f.prevBlank = blank
	if f.numberNonBlank && !blank || f.number && !f.numberNonBlank {
		f.line++
		fmt.Fprintf(w, "%6d\t", f.line)
	}
	for i := 0; i < len(body); i++ {
		f.writeByte(w, body[i])
	}
	if hasNL {
		if f.showEnds {
			w.WriteByte('$')
		}
		w.WriteByte('\n')
	}
}

// writeByte writes c in cat -v/-T notation: ^X for control characters, ^?
// for DEL, and M- for bytes with the high bit set.
func (f *catFormat) writeByte(w *bufio.Writer, c byte) {
	if c == '\t' {
		if f.showTabs {
			w.WriteString("^I")
		} else {
			w.WriteByte('\t')
		}
		return
	}
	if !f.showNonPrinting {
		w.WriteByte(c)
		return
	}
	if c >= 128 {
		w.WriteString("M-")
		c -= 128
	}
	switch {
	case c < 32:
		w.WriteByte('^')
		w.WriteByte(c + 64)
	case c == 127:
		w.WriteString("^?")
	default:
		w.WriteByte(c)
	}
}
