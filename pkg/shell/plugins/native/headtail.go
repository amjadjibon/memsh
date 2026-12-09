package native

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/amjadjibon/memsh/pkg/shell/plugins"
	"mvdan.cc/sh/v3/interp"
)

// headTailSpec is what head or tail should print.
type headTailSpec struct {
	count   int64
	bytes   bool
	signed  bool // head -n -N: all but the last N; tail -n +N: from the Nth on
	quiet   bool
	verbose bool
	files   []string
}

var sizeSuffixes = map[string]int64{
	"b": 512, "kB": 1000, "K": 1024, "KiB": 1024, "MB": 1000 * 1000, "M": 1 << 20, "MiB": 1 << 20,
	"GB": 1000 * 1000 * 1000, "G": 1 << 30, "GiB": 1 << 30, "TB": 1e12, "T": 1 << 40, "TiB": 1 << 40,
}

// parseHeadTailArgs parses the options head and tail share. sign is the
// prefix that selects the other end of the input: '-' for head, '+' for tail.
func parseHeadTailArgs(name string, sign byte, args []string) (*headTailSpec, error) {
	spec := &headTailSpec{count: 10}
	setCount := func(v string, bytes bool) error {
		what := "lines"
		if bytes {
			what = "bytes"
		}
		raw := v
		signed := false
		if v != "" && (v[0] == '+' || v[0] == '-') {
			signed = v[0] == sign
			v = v[1:]
		}
		i := 0
		for i < len(v) && v[i] >= '0' && v[i] <= '9' {
			i++
		}
		n, err := strconv.ParseInt(v[:i], 10, 64)
		mult, okSuffix := int64(1), true
		if suffix := v[i:]; suffix != "" {
			mult, okSuffix = sizeSuffixes[suffix]
		}
		if i == 0 || err != nil || !okSuffix {
			return fmt.Errorf("invalid number of %s: '%s'", what, raw)
		}
		if n > math.MaxInt64/mult {
			n = math.MaxInt64
		} else {
			n *= mult
		}
		spec.count, spec.bytes, spec.signed = n, bytes, signed
		return nil
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			spec.files = append(spec.files, args[i+1:]...)
			return spec, nil
		case a == "-" || a == "" || a[0] != '-':
			spec.files = append(spec.files, a)
		case strings.HasPrefix(a, "--"):
			opt, val, hasVal := strings.Cut(a[2:], "=")
			switch opt {
			case "lines", "bytes":
				if !hasVal {
					if i+1 >= len(args) {
						return nil, fmt.Errorf("option '--%s' requires an argument", opt)
					}
					i++
					val = args[i]
				}
				if err := setCount(val, opt == "bytes"); err != nil {
					return nil, err
				}
			case "quiet", "silent":
				spec.quiet, spec.verbose = true, false
			case "verbose":
				spec.verbose, spec.quiet = true, false
			case "follow", "retry":
				return nil, fmt.Errorf("--%s is not supported", opt)
			default:
				return nil, fmt.Errorf("unrecognized option '%s'", a)
			}
		case isLegacyCount(a):
			// Historical "-N" form, e.g. "head -5".
			if err := setCount(a[1:], false); err != nil {
				return nil, err
			}
		default:
			for j := 1; j < len(a); j++ {
				switch c := a[j]; c {
				case 'q':
					spec.quiet, spec.verbose = true, false
				case 'v':
					spec.verbose, spec.quiet = true, false
				case 'n', 'c':
					v := a[j+1:]
					if v == "" {
						if i+1 >= len(args) {
							return nil, fmt.Errorf("option requires an argument -- '%c'", c)
						}
						i++
						v = args[i]
					}
					if err := setCount(v, c == 'c'); err != nil {
						return nil, err
					}
					j = len(a)
				case 'f', 'F':
					if name == "tail" {
						return nil, errors.New("-f is not supported: the virtual filesystem cannot be followed")
					}
					return nil, fmt.Errorf("invalid option -- '%c'", c)
				default:
					return nil, fmt.Errorf("invalid option -- '%c'", c)
				}
			}
		}
	}
	return spec, nil
}

// runHeadTail opens each operand, prints GNU-style "==> name <==" headers
// when there are several (or -v), and reports unreadable files without
// stopping.
func runHeadTail(ctx context.Context, name string, sign byte, args []string, emit func(io.Reader, io.Writer, *headTailSpec) error) error {
	hc := interp.HandlerCtx(ctx)
	sc := plugins.ShellCtx(ctx)

	spec, err := parseHeadTailArgs(name, sign, args[1:])
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	files := spec.files
	if len(files) == 0 {
		files = []string{"-"}
	}
	headers := spec.verbose || (len(files) > 1 && !spec.quiet)
	out := bufio.NewWriter(hc.Stdout)
	defer out.Flush()
	failed, first := false, true
	for _, f := range files {
		var r io.Reader = hc.Stdin
		label := "standard input"
		if f != "-" {
			out.Flush() // keep stdout and stderr in order
			file, err := sc.FS.Open(sc.ResolvePath(f))
			if err == nil {
				if info, statErr := file.Stat(); statErr == nil && info.IsDir() {
					file.Close()
					fmt.Fprintf(hc.Stderr, "%s: error reading '%s': Is a directory\n", name, f)
					failed = true
					continue
				}
			}
			if err != nil {
				fmt.Fprintf(hc.Stderr, "%s: cannot open '%s' for reading: %s\n", name, f, sedErrText(err))
				failed = true
				continue
			}
			defer file.Close()
			r, label = file, f
		}
		if headers {
			if !first {
				out.WriteByte('\n')
			}
			fmt.Fprintf(out, "==> %s <==\n", label)
		}
		first = false
		if err := emit(&contextReader{ctx: ctx, r: r}, out, spec); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	if failed {
		return interp.ExitStatus(1)
	}
	return nil
}
