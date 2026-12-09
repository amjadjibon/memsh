package native

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/amjadjibon/memsh/pkg/shell/plugins"
	"mvdan.cc/sh/v3/interp"
)

type CutPlugin struct{}

func (CutPlugin) Name() string        { return "cut" }
func (CutPlugin) Description() string { return "extract fields, characters or bytes" }
func (CutPlugin) Usage() string {
	return "cut -f LIST [-d DELIM] [-s] [--complement] [--output-delimiter=STR] [file...]\n" +
		"       cut -c LIST | -b LIST [--complement] [file...]"
}
func (CutPlugin) Run(ctx context.Context, args []string) error { return runCut(ctx, args) }

var _ plugins.PluginInfo = CutPlugin{}

// cutRange is a 1-based inclusive range; hi is math.MaxInt for "N-".
type cutRange struct{ lo, hi int }

// cutList is a sorted, merged list of ranges.
type cutList []cutRange

// parseCutList parses LIST: comma-separated N, N-M, N- and -M.
func parseCutList(spec string) (cutList, error) {
	var list cutList
	for _, part := range strings.Split(spec, ",") {
		if part == "" {
			return nil, errors.New("fields and positions are numbered from 1")
		}
		lo, hi := 1, math.MaxInt
		num := func(s string) (int, error) {
			n, err := strconv.Atoi(s)
			if err != nil {
				return 0, fmt.Errorf("invalid field value '%s'", s)
			}
			if n < 1 {
				return 0, errors.New("fields and positions are numbered from 1")
			}
			return n, nil
		}
		var err error
		if a, b, isRange := strings.Cut(part, "-"); isRange {
			if a == "" && b == "" {
				return nil, errors.New("invalid range with no endpoint: -")
			}
			if a != "" {
				if lo, err = num(a); err != nil {
					return nil, err
				}
			}
			if b != "" {
				if hi, err = num(b); err != nil {
					return nil, err
				}
			}
			if lo > hi {
				return nil, errors.New("invalid decreasing range")
			}
		} else {
			if lo, err = num(part); err != nil {
				return nil, err
			}
			hi = lo
		}
		list = append(list, cutRange{lo, hi})
	}
	slices.SortFunc(list, func(a, b cutRange) int { return a.lo - b.lo })
	merged := list[:1]
	for _, r := range list[1:] {
		last := &merged[len(merged)-1]
		if last.hi != math.MaxInt && r.lo > last.hi+1 {
			merged = append(merged, r)
		} else if r.hi > last.hi {
			last.hi = r.hi
		}
	}
	return merged, nil
}

func (l cutList) contains(i int) bool {
	for _, r := range l {
		if i < r.lo {
			return false
		}
		if i <= r.hi {
			return true
		}
	}
	return false
}

type cutOptions struct {
	mode         byte // 'f', 'c' or 'b'
	list         cutList
	delim        string
	outDelim     string
	hasOutDelim  bool
	onlyDelim    bool
	complement   bool
	files        []string
	delimWasSet  bool
	listSpecSeen bool
}

func parseCutArgs(args []string) (*cutOptions, error) {
	o := &cutOptions{delim: "\t"}
	setList := func(mode byte, spec string) error {
		if o.listSpecSeen {
			return errors.New("only one list may be specified")
		}
		list, err := parseCutList(spec)
		if err != nil {
			return err
		}
		o.mode, o.list, o.listSpecSeen = mode, list, true
		return nil
	}
	setDelim := func(d string) error {
		if len([]rune(d)) != 1 {
			return errors.New("the delimiter must be a single character")
		}
		o.delim, o.delimWasSet = d, true
		return nil
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			o.files = append(o.files, args[i+1:]...)
			break
		}
		if len(a) < 2 || a[0] != '-' {
			o.files = append(o.files, a)
			continue
		}
		if strings.HasPrefix(a, "--") {
			name, val, hasVal := strings.Cut(a[2:], "=")
			value := func() (string, error) {
				if hasVal {
					return val, nil
				}
				if i+1 >= len(args) {
					return "", fmt.Errorf("option '--%s' requires an argument", name)
				}
				i++
				return args[i], nil
			}
			var err error
			switch name {
			case "fields", "characters", "bytes", "delimiter", "output-delimiter":
				var v string
				if v, err = value(); err != nil {
					return nil, err
				}
				switch name {
				case "fields":
					err = setList('f', v)
				case "characters":
					err = setList('c', v)
				case "bytes":
					err = setList('b', v)
				case "delimiter":
					err = setDelim(v)
				default:
					o.outDelim, o.hasOutDelim = v, true
				}
			case "only-delimited":
				o.onlyDelim = true
			case "complement":
				o.complement = true
			default:
				return nil, fmt.Errorf("unrecognized option '--%s'", name)
			}
			if err != nil {
				return nil, err
			}
			continue
		}
		for j := 1; j < len(a); j++ {
			c := a[j]
			switch c {
			case 's':
				o.onlyDelim = true
			case 'n': // ignored, as in GNU
			case 'f', 'c', 'b', 'd':
				v := a[j+1:]
				if v == "" {
					if i+1 >= len(args) {
						return nil, fmt.Errorf("option requires an argument -- '%c'", c)
					}
					i++
					v = args[i]
				}
				var err error
				if c == 'd' {
					err = setDelim(v)
				} else {
					err = setList(c, v)
				}
				if err != nil {
					return nil, err
				}
				j = len(a)
			default:
				return nil, fmt.Errorf("invalid option -- '%c'", c)
			}
		}
	}
	if !o.listSpecSeen {
		return nil, errors.New("you must specify a list of bytes, characters, or fields")
	}
	if o.mode != 'f' && (o.delimWasSet || o.onlyDelim) {
		return nil, errors.New("an input delimiter may be specified only when operating on fields")
	}
	if !o.hasOutDelim {
		o.outDelim = o.delim
		if o.mode != 'f' {
			o.outDelim = ""
		}
	}
	return o, nil
}

func runCut(ctx context.Context, args []string) error {
	hc := interp.HandlerCtx(ctx)
	sc := plugins.ShellCtx(ctx)

	o, err := parseCutArgs(args[1:])
	if err != nil {
		return fmt.Errorf("cut: %w", err)
	}
	files := o.files
	if len(files) == 0 {
		files = []string{"-"}
	}
	out := bufio.NewWriter(hc.Stdout)
	defer out.Flush()
	failed := false
	for _, name := range files {
		var r io.Reader = hc.Stdin
		if name != "-" {
			f, err := sc.FS.Open(sc.ResolvePath(name))
			if err != nil {
				fmt.Fprintf(hc.Stderr, "cut: %s: %s\n", name, sedErrText(err))
				failed = true
				continue
			}
			defer f.Close()
			r = f
		}
		br := bufio.NewReader(&contextReader{ctx: ctx, r: r})
		for {
			line, err := br.ReadString('\n')
			if line != "" {
				o.cutLine(out, strings.TrimSuffix(line, "\n"))
			}
			if err == io.EOF {
				break
			}
			if err != nil {
				return fmt.Errorf("cut: %w", err)
			}
		}
	}
	if failed {
		return interp.ExitStatus(1)
	}
	return nil
}

func (o *cutOptions) selected(i int) bool { return o.list.contains(i) != o.complement }

func (o *cutOptions) cutLine(w *bufio.Writer, line string) {
	if o.mode == 'f' {
		if !strings.Contains(line, o.delim) {
			if !o.onlyDelim {
				w.WriteString(line)
				w.WriteByte('\n')
			}
			return
		}
		first := true
		for i, field := range strings.Split(line, o.delim) {
			if !o.selected(i + 1) {
				continue
			}
			if !first {
				w.WriteString(o.outDelim)
			}
			w.WriteString(field)
			first = false
		}
		w.WriteByte('\n')
		return
	}

	// -c counts characters (runes); -b counts bytes.
	var units []string
	if o.mode == 'c' {
		for _, r := range line {
			units = append(units, string(r))
		}
	} else {
		for i := 0; i < len(line); i++ {
			units = append(units, line[i:i+1])
		}
	}
	prev := -1
	for i, u := range units {
		if !o.selected(i + 1) {
			continue
		}
		// An output delimiter separates non-adjacent selected ranges.
		if prev >= 0 && i != prev+1 {
			w.WriteString(o.outDelim)
		}
		w.WriteString(u)
		prev = i
	}
	w.WriteByte('\n')
}
