package native

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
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

// dateLayouts are the absolute date and time forms -d accepts.
var dateLayouts = []string{
	time.RFC3339Nano,
	"2006-01-02T15:04:05",
	"2006-01-02T15:04",
	"2006-01-02 15:04:05.999999999 -0700",
	"2006-01-02 15:04:05 -0700",
	"2006-01-02 15:04:05 MST",
	"2006-01-02 15:04:05Z07:00",
	"2006-01-02 15:04:05.999999999",
	"2006-01-02 15:04:05",
	"2006-01-02 15:04",
	"2006-01-02",
	"2006/01/02 15:04:05",
	"2006/01/02",
	"01/02/2006 15:04:05",
	"01/02/2006",
	"20060102",
	time.RFC1123Z,
	time.RFC1123,
	"Mon Jan _2 15:04:05 MST 2006",
	"Mon Jan _2 15:04:05 2006",
	"Jan 2 2006 15:04:05",
	"Jan 2 2006",
	"Jan 2, 2006",
	"January 2 2006",
	"January 2, 2006",
	"2 Jan 2006",
	"2 January 2006",
}

var timeLayouts = []string{"15:04:05", "15:04", "3:04pm", "3pm"}

var dateUnits = map[string]time.Duration{
	"sec": time.Second, "secs": time.Second, "second": time.Second, "seconds": time.Second,
	"min": time.Minute, "mins": time.Minute, "minute": time.Minute, "minutes": time.Minute,
	"hour": time.Hour, "hours": time.Hour,
}

// parseDateString handles the common forms of GNU date -d: "@EPOCH", an
// absolute date and/or time, the words now/today/yesterday/tomorrow/
// midnight/noon, weekday names with next/last, and relative items such as
// "3 days", "+2 weeks", "1 hour ago" or "next month", in any combination.
func parseDateString(s string, now time.Time, loc *time.Location) (time.Time, error) {
	s = strings.TrimSpace(s)
	if rest, ok := strings.CutPrefix(s, "@"); ok {
		f, err := strconv.ParseFloat(rest, 64)
		if err != nil {
			return time.Time{}, err
		}
		sec, frac := math.Modf(f)
		return time.Unix(int64(sec), int64(frac*1e9)), nil
	}

	words := strings.Fields(s)
	var abs []string // words that are not relative items
	years, months, days := 0, 0, 0
	var dur time.Duration
	var weekday *time.Weekday
	weekdayDir := 0
	setClock := -1 // hour to set for midnight/noon
	for i := 0; i < len(words); i++ {
		w := strings.ToLower(strings.TrimSuffix(words[i], ","))
		n, isNum := 1, false
		if v, err := strconv.Atoi(w); err == nil && i+1 < len(words) && isDateUnit(words[i+1]) {
			n, isNum = v, true
			i++
			w = strings.ToLower(words[i])
		}
		dir := 0
		if !isNum && (w == "next" || w == "last" || w == "this") && i+1 < len(words) {
			dir = map[string]int{"next": 1, "last": -1, "this": 0}[w]
			n = dir
			i++
			w = strings.ToLower(words[i])
		}
		if wd, ok := parseWeekday(w); ok {
			weekday, weekdayDir = &wd, dir
			continue
		}
		if !isDateUnit(w) {
			switch w {
			case "now", "today":
				continue
			case "yesterday":
				days--
				continue
			case "tomorrow":
				days++
				continue
			case "midnight":
				setClock = 0
				continue
			case "noon":
				setClock = 12
				continue
			}
			abs = append(abs, words[i])
			continue
		}
		if i+1 < len(words) && strings.EqualFold(words[i+1], "ago") {
			n = -n
			i++
		}
		unit := strings.TrimSuffix(w, "s")
		switch unit {
		case "year":
			years += n
		case "month":
			months += n
		case "fortnight":
			days += 14 * n
		case "week":
			days += 7 * n
		case "day":
			days += n
		default:
			dur += time.Duration(n) * dateUnits[w]
		}
	}

	base := now
	if len(abs) > 0 {
		t, err := parseAbsoluteDate(strings.Join(abs, " "), now, loc)
		if err != nil {
			return time.Time{}, err
		}
		base = t
	}
	if setClock >= 0 {
		y, m, d := base.Date()
		base = time.Date(y, m, d, setClock, 0, 0, 0, base.Location())
	}
	if weekday != nil {
		diff := (int(*weekday) - int(base.Weekday()) + 7) % 7
		switch {
		case weekdayDir > 0 && diff == 0:
			diff = 7
		case weekdayDir < 0:
			diff -= 7
			if diff == 0 {
				diff = -7
			}
		}
		y, m, d := base.Date()
		base = time.Date(y, m, d+diff, 0, 0, 0, 0, base.Location())
	}
	return base.AddDate(years, months, days).Add(dur), nil
}

func isDateUnit(w string) bool {
	w = strings.ToLower(w)
	if _, ok := dateUnits[w]; ok {
		return true
	}
	switch strings.TrimSuffix(w, "s") {
	case "year", "month", "fortnight", "week", "day":
		return true
	}
	return false
}

func parseWeekday(w string) (time.Weekday, bool) {
	for d := time.Sunday; d <= time.Saturday; d++ {
		name := strings.ToLower(d.String())
		if w == name || w == name[:3] {
			return d, true
		}
	}
	return 0, false
}

// parseAbsoluteDate parses a date and/or time. A time alone applies to the
// date of now; a date alone means its midnight.
func parseAbsoluteDate(s string, now time.Time, loc *time.Location) (time.Time, error) {
	for _, zone := range []string{" UTC", " GMT"} {
		if strings.HasSuffix(strings.ToUpper(s), zone) {
			s, loc = strings.TrimSpace(s[:len(s)-len(zone)]), time.UTC
			break
		}
	}
	for _, layout := range dateLayouts {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t, nil
		}
	}
	for _, layout := range timeLayouts {
		if t, err := time.ParseInLocation(layout, strings.ToLower(s), loc); err == nil {
			y, m, d := now.Date()
			return time.Date(y, m, d, t.Hour(), t.Minute(), t.Second(), 0, loc), nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid date %q", s)
}
