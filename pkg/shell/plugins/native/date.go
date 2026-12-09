package native

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/amjadjibon/memsh/pkg/shell/plugins"
	"mvdan.cc/sh/v3/interp"
)

type DatePlugin struct{}

func (DatePlugin) Name() string        { return "date" }
func (DatePlugin) Description() string { return "print or convert a date and time" }
func (DatePlugin) Usage() string {
	return "date [-u] [-d STRING | -r FILE] [-I[FMT] | -R | --rfc-3339=FMT | +FORMAT]"
}
func (DatePlugin) Run(ctx context.Context, args []string) error { return runDate(ctx, args) }

var _ plugins.PluginInfo = DatePlugin{}

const dateDefaultFormat = "%a %b %e %H:%M:%S %Z %Y"

var isoFormats = map[string]string{
	"date":    "%Y-%m-%d",
	"hours":   "%Y-%m-%dT%H%:z",
	"minutes": "%Y-%m-%dT%H:%M%:z",
	"seconds": "%Y-%m-%dT%H:%M:%S%:z",
	"ns":      "%Y-%m-%dT%H:%M:%S,%N%:z",
}

var rfc3339Formats = map[string]string{
	"date":    "%Y-%m-%d",
	"seconds": "%Y-%m-%d %H:%M:%S%:z",
	"ns":      "%Y-%m-%d %H:%M:%S.%N%:z",
}

func runDate(ctx context.Context, args []string) error {
	hc := interp.HandlerCtx(ctx)
	sc := plugins.ShellCtx(ctx)

	utc := false
	var dateStr, refFile, format string
	haveDate, haveRef := false, false
	setFormat := func(f string) error {
		if format != "" {
			return errors.New("multiple output formats specified")
		}
		format = f
		return nil
	}
	isoFormat := func(v string) error {
		if v == "" {
			v = "date"
		}
		f, ok := isoFormats[v]
		if !ok {
			return fmt.Errorf("invalid argument '%s' for '--iso-8601'", v)
		}
		return setFormat(f)
	}
	for i := 1; i < len(args); i++ {
		a := args[i]
		var err error
		switch {
		case strings.HasPrefix(a, "+"):
			err = setFormat(a[1:])
		case a == "-u" || a == "--utc" || a == "--universal":
			utc = true
		case a == "-R" || a == "--rfc-email" || a == "--rfc-2822":
			err = setFormat("%a, %d %b %Y %H:%M:%S %z")
		case a == "-I" || strings.HasPrefix(a, "-I"):
			err = isoFormat(a[2:])
		case a == "--iso-8601" || strings.HasPrefix(a, "--iso-8601="):
			_, v, _ := strings.Cut(a, "=")
			err = isoFormat(v)
		case strings.HasPrefix(a, "--rfc-3339="):
			v := strings.TrimPrefix(a, "--rfc-3339=")
			f, ok := rfc3339Formats[v]
			if !ok {
				err = fmt.Errorf("invalid argument '%s' for '--rfc-3339'", v)
			} else {
				err = setFormat(f)
			}
		case a == "-d" || a == "--date" || a == "-r" || a == "--reference":
			if i+1 >= len(args) {
				return fmt.Errorf("date: option requires an argument -- '%s'", strings.TrimLeft(a, "-"))
			}
			i++
			if a == "-d" || a == "--date" {
				dateStr, haveDate = args[i], true
			} else {
				refFile, haveRef = args[i], true
			}
		case strings.HasPrefix(a, "--date="):
			dateStr, haveDate = strings.TrimPrefix(a, "--date="), true
		case strings.HasPrefix(a, "-d") && len(a) > 2:
			dateStr, haveDate = a[2:], true
		case strings.HasPrefix(a, "--reference="):
			refFile, haveRef = strings.TrimPrefix(a, "--reference="), true
		case a == "-s" || strings.HasPrefix(a, "--set"):
			fmt.Fprintln(hc.Stderr, "date: cannot set date: Operation not permitted")
			return interp.ExitStatus(1)
		case strings.HasPrefix(a, "-") && len(a) > 1:
			return fmt.Errorf("date: invalid option -- '%s'", a[1:])
		default:
			return fmt.Errorf("date: invalid date '%s'", a)
		}
		if err != nil {
			return fmt.Errorf("date: %w", err)
		}
	}
	if haveDate && haveRef {
		return errors.New("date: the options to specify dates for printing are mutually exclusive")
	}

	loc := time.Local
	if utc {
		loc = time.UTC
	}
	t := time.Now().In(loc)
	switch {
	case haveDate:
		parsed, err := parseDateString(dateStr, t, loc)
		if err != nil {
			fmt.Fprintf(hc.Stderr, "date: invalid date '%s'\n", dateStr)
			return interp.ExitStatus(1)
		}
		t = parsed.In(loc)
	case haveRef:
		info, err := sc.FS.Stat(sc.ResolvePath(refFile))
		if err != nil {
			fmt.Fprintf(hc.Stderr, "date: %s: %s\n", refFile, sedErrText(err))
			return interp.ExitStatus(1)
		}
		t = info.ModTime().In(loc)
	}
	if format == "" {
		format = dateDefaultFormat
	}
	fmt.Fprintln(hc.Stdout, strftime(t, format))
	return nil
}
