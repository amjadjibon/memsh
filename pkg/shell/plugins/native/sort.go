package native

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/amjadjibon/memsh/pkg/shell/plugins"
	"github.com/spf13/afero"
	"mvdan.cc/sh/v3/interp"
)

type SortPlugin struct{}

func (SortPlugin) Name() string        { return "sort" }
func (SortPlugin) Description() string { return "sort lines of text" }
func (SortPlugin) Usage() string {
	return "sort [-bdfghnrsuVcC] [-k KEYDEF]... [-t SEP] [-o FILE] [file...]"
}
func (SortPlugin) Run(ctx context.Context, args []string) error { return runSort(ctx, args) }

var _ plugins.PluginInfo = SortPlugin{}

// sortOrder holds the ordering options that can be global or per key.
type sortOrder struct {
	blanks, dictionary, fold, reverse bool
	numeric, general, human, version  bool
}

func (o sortOrder) isSet() bool { return o != sortOrder{} }

// sortKey is one -k KEYDEF: fields and characters are 1-based; endChar 0
// means the end of endField, and endField 0 means the end of the line.
type sortKey struct {
	startField, startChar int
	endField, endChar     int
	startBlanks           bool // b on the start position
	endBlanks             bool // b on the end position
	order                 sortOrder
}

type sortConfig struct {
	global     sortOrder
	keys       []sortKey
	sep        string // -t; "" means runs of blanks
	stable     bool
	unique     bool
	check      bool
	checkQuiet bool
	output     string
	hasOutput  bool
	files      []string
}

func parseSortArgs(args []string) (*sortConfig, error) {
	c := &sortConfig{}
	setOrder := func(o *sortOrder, ch rune) bool {
		switch ch {
		case 'b':
			o.blanks = true
		case 'd':
			o.dictionary = true
		case 'f':
			o.fold = true
		case 'g':
			o.general = true
		case 'h':
			o.human = true
		case 'n':
			o.numeric = true
		case 'r':
			o.reverse = true
		case 'V':
			o.version = true
		default:
			return false
		}
		return true
	}
	addKey := func(def string) error {
		k, err := parseSortKey(def, setOrder)
		if err != nil {
			return err
		}
		c.keys = append(c.keys, k)
		return nil
	}
	setSep := func(v string) error {
		if v == `\0` {
			v = "\x00"
		}
		if len([]rune(v)) != 1 {
			return fmt.Errorf("multi-character tab '%s'", v)
		}
		c.sep = v
		return nil
	}

	longOrder := map[string]rune{
		"ignore-leading-blanks": 'b', "dictionary-order": 'd', "ignore-case": 'f',
		"general-numeric-sort": 'g', "human-numeric-sort": 'h', "numeric-sort": 'n',
		"reverse": 'r', "version-sort": 'V',
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			c.files = append(c.files, args[i+1:]...)
			break
		}
		if len(a) < 2 || a[0] != '-' {
			c.files = append(c.files, a)
			continue
		}
		if strings.HasPrefix(a, "--") {
			name, val, hasVal := strings.Cut(a[2:], "=")
			needVal := func() (string, error) {
				if hasVal {
					return val, nil
				}
				if i+1 >= len(args) {
					return "", fmt.Errorf("option '--%s' requires an argument", name)
				}
				i++
				return args[i], nil
			}
			if ch, ok := longOrder[name]; ok {
				setOrder(&c.global, ch)
				continue
			}
			switch name {
			case "unique":
				c.unique = true
			case "stable":
				c.stable = true
			case "check":
				c.check = true
				c.checkQuiet = val == "quiet" || val == "silent"
			case "key", "field-separator", "output":
				v, err := needVal()
				if err != nil {
					return nil, err
				}
				switch name {
				case "key":
					err = addKey(v)
				case "field-separator":
					err = setSep(v)
				default:
					c.output, c.hasOutput = v, true
				}
				if err != nil {
					return nil, err
				}
			default:
				return nil, fmt.Errorf("unrecognized option '--%s'", name)
			}
			continue
		}
		for j := 1; j < len(a); j++ {
			ch := rune(a[j])
			if setOrder(&c.global, ch) {
				continue
			}
			switch ch {
			case 'u':
				c.unique = true
			case 's':
				c.stable = true
			case 'c':
				c.check = true
			case 'C':
				c.check, c.checkQuiet = true, true
			case 'm': // inputs are sorted together anyway
			case 'z':
				return nil, errors.New("-z is not supported")
			case 'k', 't', 'o':
				v := a[j+1:]
				if v == "" {
					if i+1 >= len(args) {
						return nil, fmt.Errorf("option requires an argument -- '%c'", ch)
					}
					i++
					v = args[i]
				}
				var err error
				switch ch {
				case 'k':
					err = addKey(v)
				case 't':
					err = setSep(v)
				default:
					c.output, c.hasOutput = v, true
				}
				if err != nil {
					return nil, err
				}
				j = len(a)
			default:
				return nil, fmt.Errorf("invalid option -- '%c'", ch)
			}
		}
	}
	return c, nil
}

// parseSortKey parses F[.C][OPTS][,F[.C][OPTS]].
func parseSortKey(def string, setOrder func(*sortOrder, rune) bool) (sortKey, error) {
	var k sortKey
	bad := func() error { return fmt.Errorf("invalid field specification '%s'", def) }
	pos := func(s string, isEnd bool) (field, char int, blanks bool, rest string, err error) {
		i := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == 0 {
			return 0, 0, false, "", bad()
		}
		field, _ = strconv.Atoi(s[:i])
		s = s[i:]
		hasChar := strings.HasPrefix(s, ".")
		if hasChar {
			j := 1
			for j < len(s) && s[j] >= '0' && s[j] <= '9' {
				j++
			}
			if j == 1 {
				return 0, 0, false, "", bad()
			}
			char, _ = strconv.Atoi(s[1:j])
			s = s[j:]
		}
		if field == 0 || (!isEnd && hasChar && char == 0) {
			return 0, 0, false, "", fmt.Errorf("field number is zero: invalid field specification '%s'", def)
		}
		for s != "" && s[0] != ',' {
			if s[0] == 'b' {
				blanks = true
			} else if !setOrder(&k.order, rune(s[0])) {
				return 0, 0, false, "", bad()
			}
			s = s[1:]
		}
		return field, char, blanks, s, nil
	}
	var rest string
	var err error
	if k.startField, k.startChar, k.startBlanks, rest, err = pos(def, false); err != nil {
		return k, err
	}
	if k.startChar == 0 {
		k.startChar = 1
	}
	if strings.HasPrefix(rest, ",") {
		if k.endField, k.endChar, k.endBlanks, rest, err = pos(rest[1:], true); err != nil {
			return k, err
		}
	}
	if rest != "" {
		return k, bad()
	}
	return k, nil
}

func runSort(ctx context.Context, args []string) error {
	hc := interp.HandlerCtx(ctx)
	sc := plugins.ShellCtx(ctx)

	cfg, err := parseSortArgs(args[1:])
	if err != nil {
		return fmt.Errorf("sort: %w", err)
	}
	// Keys without their own ordering options inherit the global ones.
	for i := range cfg.keys {
		if !cfg.keys[i].order.isSet() && !cfg.keys[i].startBlanks && !cfg.keys[i].endBlanks {
			cfg.keys[i].order = cfg.global
			cfg.keys[i].startBlanks = cfg.global.blanks
			cfg.keys[i].endBlanks = cfg.global.blanks
		}
	}

	files := cfg.files
	if len(files) == 0 {
		files = []string{"-"}
	}
	if cfg.check && len(files) > 1 {
		return fmt.Errorf("sort: extra operand '%s' not allowed with -c", files[1])
	}
	var lines []string
	for _, name := range files {
		var r io.Reader = hc.Stdin
		if name != "-" {
			f, err := sc.FS.Open(sc.ResolvePath(name))
			if err != nil {
				fmt.Fprintf(hc.Stderr, "sort: cannot read: %s: %s\n", name, sedErrText(err))
				return interp.ExitStatus(2)
			}
			defer f.Close()
			r = f
		}
		got, err := readAllLines(ctx, r)
		if err != nil {
			return fmt.Errorf("sort: %w", err)
		}
		if cfg.check {
			return checkSorted(hc.Stderr, cfg, name, got)
		}
		lines = append(lines, got...)
	}

	if cfg.stable || cfg.unique {
		slices.SortStableFunc(lines, cfg.compare)
	} else {
		slices.SortStableFunc(lines, cfg.compareFull)
	}
	if cfg.unique {
		lines = slices.CompactFunc(lines, func(a, b string) bool { return cfg.compare(a, b) == 0 })
	}

	var out bytes.Buffer
	for _, line := range lines {
		out.WriteString(line)
		out.WriteByte('\n')
	}
	if cfg.hasOutput {
		path := sc.ResolvePath(cfg.output)
		mode := defaultFileMode
		if info, err := sc.FS.Stat(path); err == nil {
			mode = info.Mode().Perm()
		}
		if err := afero.WriteFile(sc.FS, path, out.Bytes(), mode); err != nil {
			return fmt.Errorf("sort: open failed: %s: %w", cfg.output, err)
		}
		return nil
	}
	_, err = hc.Stdout.Write(out.Bytes())
	return err
}

func readAllLines(ctx context.Context, r io.Reader) ([]string, error) {
	br := bufio.NewReader(&contextReader{ctx: ctx, r: r})
	var lines []string
	for {
		line, err := br.ReadString('\n')
		if line != "" {
			lines = append(lines, strings.TrimSuffix(line, "\n"))
		}
		if err == io.EOF {
			return lines, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

func checkSorted(stderr io.Writer, cfg *sortConfig, name string, lines []string) error {
	cmp := cfg.compareFull
	if cfg.stable || cfg.unique {
		cmp = cfg.compare
	}
	for i := 1; i < len(lines); i++ {
		c := cmp(lines[i-1], lines[i])
		if c > 0 || (cfg.unique && c == 0) {
			if !cfg.checkQuiet {
				fmt.Fprintf(stderr, "sort: %s:%d: disorder: %s\n", name, i+1, lines[i])
			}
			return interp.ExitStatus(1)
		}
	}
	return nil
}

// compareFull is compare plus GNU's last-resort byte comparison of whole
// lines, used unless -s or -u.
func (c *sortConfig) compareFull(a, b string) int {
	if r := c.compare(a, b); r != 0 {
		return r
	}
	r := strings.Compare(a, b)
	if c.global.reverse {
		r = -r
	}
	return r
}

func (c *sortConfig) compare(a, b string) int {
	if len(c.keys) == 0 {
		return compareSortKey(a, b, c.global)
	}
	for _, k := range c.keys {
		ka, kb := c.extract(a, k), c.extract(b, k)
		if r := compareSortKey(ka, kb, k.order); r != 0 {
			return r
		}
	}
	return 0
}

// fields returns the byte offsets where each field of line begins and ends. Without -t, a field is a run of blanks then non-blanks.
func (c *sortConfig) fields(line string) [][2]int {
	var out [][2]int
	if c.sep != "" {
		start := 0
		for {
			i := strings.Index(line[start:], c.sep)
			if i < 0 {
				return append(out, [2]int{start, len(line)})
			}
			out = append(out, [2]int{start, start + i})
			start += i + len(c.sep)
		}
	}
	i := 0
	for i < len(line) {
		start := i
		for i < len(line) && isSortBlank(line[i]) {
			i++
		}
		for i < len(line) && !isSortBlank(line[i]) {
			i++
		}
		out = append(out, [2]int{start, i})
	}
	if len(out) == 0 {
		out = append(out, [2]int{0, 0})
	}
	return out
}

func isSortBlank(b byte) bool { return b == ' ' || b == '\t' }

func skipSortBlanks(line string, i, limit int) int {
	for i < limit && isSortBlank(line[i]) {
		i++
	}
	return i
}

func (c *sortConfig) extract(line string, k sortKey) string {
	fields := c.fields(line)
	if k.startField > len(fields) {
		return ""
	}
	f := fields[k.startField-1]
	start := f[0]
	if k.startBlanks {
		start = skipSortBlanks(line, start, f[1])
	}
	// As in GNU sort, character offsets may run past the field (not the line).
	start = min(start+k.startChar-1, len(line))

	end := len(line)
	if k.endField > 0 && k.endField <= len(fields) {
		ef := fields[k.endField-1]
		end = ef[1]
		if k.endChar > 0 {
			s := ef[0]
			if k.endBlanks {
				s = skipSortBlanks(line, s, ef[1])
			}
			end = min(s+k.endChar, len(line))
		}
	}
	if end <= start {
		return ""
	}
	return line[start:end]
}

func compareSortKey(a, b string, o sortOrder) int {
	if o.blanks {
		a, b = strings.TrimLeft(a, " \t"), strings.TrimLeft(b, " \t")
	}
	var r int
	switch {
	case o.numeric:
		r = compareFloat(sortNumber(a), sortNumber(b))
	case o.general:
		r = compareFloat(sortGeneral(a), sortGeneral(b))
	case o.human:
		r = compareHuman(a, b)
	case o.version:
		r = compareVersion(a, b)
	default:
		if o.dictionary {
			a, b = dictionaryOnly(a), dictionaryOnly(b)
		}
		if o.fold {
			a, b = strings.ToUpper(a), strings.ToUpper(b)
		}
		r = strings.Compare(a, b)
	}
	if o.reverse {
		r = -r
	}
	return r
}

func compareFloat(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	case math.IsNaN(a) && !math.IsNaN(b):
		return -1
	case !math.IsNaN(a) && math.IsNaN(b):
		return 1
	}
	return 0
}

// sortNumber reads -n's leading number: blanks, an optional minus, digits
// and a decimal point. Anything else counts as zero.
func sortNumber(s string) float64 {
	s = strings.TrimLeft(s, " \t")
	i := 0
	if i < len(s) && s[i] == '-' {
		i++
	}
	digits := false
	for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.') {
		digits = digits || s[i] != '.'
		i++
	}
	if !digits {
		return 0
	}
	n, err := strconv.ParseFloat(strings.TrimSuffix(s[:i], "."), 64)
	if err != nil {
		return 0
	}
	return n
}

// sortGeneral reads -g's leading floating-point number; a non-number sorts
// before every number, as NaN.
func sortGeneral(s string) float64 {
	s = strings.TrimSpace(s)
	for end := len(s); end > 0; end-- {
		if n, err := strconv.ParseFloat(s[:end], 64); err == nil {
			return n
		}
	}
	return math.NaN()
}

func compareHuman(a, b string) int {
	ma, na := humanParts(a)
	mb, nb := humanParts(b)
	sa, sb := sign(na), sign(nb)
	if sa != sb {
		return compareFloat(float64(sa), float64(sb))
	}
	if ma != mb {
		r := compareFloat(float64(ma), float64(mb))
		if sa < 0 {
			r = -r
		}
		return r
	}
	return compareFloat(na, nb)
}

func sign(f float64) int {
	switch {
	case f < 0:
		return -1
	case f > 0:
		return 1
	}
	return 0
}

// humanParts splits "1.5K" into its suffix magnitude and number.
func humanParts(s string) (int, float64) {
	n := sortNumber(s)
	s = strings.TrimLeft(s, " \t-")
	i := 0
	for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.') {
		i++
	}
	if i < len(s) {
		if m := strings.IndexByte("KMGTPEZYRQ", s[i]); m >= 0 {
			return m + 1, n
		}
		if s[i] == 'k' {
			return 1, n
		}
	}
	return 0, n
}

// compareVersion is gnulib's filevercmp without its file-suffix handling:
// runs of digits compare numerically, and other characters order as
// ~ < end of string < letters < everything else.
func compareVersion(a, b string) int {
	if r := verrevcmp(a, b); r != 0 {
		return r
	}
	return strings.Compare(a, b)
}

func versionOrder(c byte) int {
	switch {
	case isDigit(c):
		return 0
	case c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
		return int(c)
	case c == '~':
		return -1
	}
	return int(c) + 256
}

func verrevcmp(a, b string) int {
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		firstDiff := 0
		for i < len(a) && !isDigit(a[i]) || j < len(b) && !isDigit(b[j]) {
			ca, cb := 0, 0
			if i < len(a) {
				ca = versionOrder(a[i])
			}
			if j < len(b) {
				cb = versionOrder(b[j])
			}
			if ca != cb {
				return compareInt(ca, cb)
			}
			i++
			j++
		}
		for i < len(a) && a[i] == '0' {
			i++
		}
		for j < len(b) && b[j] == '0' {
			j++
		}
		for i < len(a) && isDigit(a[i]) && j < len(b) && isDigit(b[j]) {
			if firstDiff == 0 {
				firstDiff = int(a[i]) - int(b[j])
			}
			i++
			j++
		}
		if i < len(a) && isDigit(a[i]) {
			return 1
		}
		if j < len(b) && isDigit(b[j]) {
			return -1
		}
		if firstDiff != 0 {
			return compareInt(firstDiff, 0)
		}
	}
	return 0
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

func compareInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func dictionaryOnly(s string) string {
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == '\t' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r > 127 {
			return r
		}
		return -1
	}, s)
}
