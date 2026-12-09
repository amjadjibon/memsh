package native

import (
	"errors"
	"math"
	"strconv"
	"strings"
	"time"
)

// parseDateString parses a GNU date -d string: "@EPOCH", or any mix of these
// items, in any order, following GNU's parse-datetime grammar:
//
//	calendar dates  2024-03-05  3/5/2024  2024/03/05  20240305
//	                5 Mar 2024  5-Mar-2024  Mar 5, 2024  March 5  (a bare
//	                year may come later, as in "Tue Mar 5 14:30 UTC 2024")
//	times of day    14:30  14:30:15.123  2pm  2:30 a.m.  1430 (after a date)
//	zones           UTC Z GMT EST CET ... DST, offsets +0200 -05:00 UTC+3
//	weekdays        Tue  Tuesday,  next friday  last mon
//	relative items  3 days  +2 weeks  1 hour ago  next month  yesterday
//	                today now tomorrow (and the extensions noon, midnight)
//
// Missing date fields come from now; with a date or weekday but no time the
// time is midnight, and with only relative items it is now's.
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
	toks, err := lexDate(s)
	if err != nil {
		return time.Time{}, err
	}
	p := &dateParser{toks: toks}
	for p.pos < len(p.toks) {
		if err := p.item(); err != nil {
			return time.Time{}, err
		}
	}
	return p.resolve(now, loc)
}

var errInvalidDate = errors.New("invalid date")

// dateToken is one lexeme: a number (kind 'n'), a word (kind 'w', lower-cased
// with dots removed), or a punctuation byte as its own kind.
type dateToken struct {
	kind   byte
	word   string
	num    int
	text   string // a number's digits, for fractions
	signed bool   // a number written with + or -
}

func lexDate(s string) ([]dateToken, error) {
	var toks []dateToken
	isDigit := func(c byte) bool { return c >= '0' && c <= '9' }
	isLetter := func(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n':
			i++
		case c == '(': // GNU allows comments in parentheses
			depth := 0
			for ; i < len(s); i++ {
				if s[i] == '(' {
					depth++
				} else if s[i] == ')' {
					if depth--; depth == 0 {
						i++
						break
					}
				}
			}
			if depth > 0 {
				return nil, errInvalidDate
			}
		case isDigit(c) || (c == '+' || c == '-') && i+1 < len(s) && isDigit(s[i+1]):
			sign, signed := 1, c == '+' || c == '-'
			if c == '-' {
				sign = -1
			}
			if signed {
				i++
			}
			start := i
			for i < len(s) && isDigit(s[i]) {
				i++
			}
			n, err := strconv.Atoi(s[start:i])
			if err != nil || i-start > 18 {
				return nil, errInvalidDate
			}
			toks = append(toks, dateToken{kind: 'n', num: sign * n, text: s[start:i], signed: signed})
		case isLetter(c):
			start := i
			for i < len(s) && (isLetter(s[i]) || s[i] == '.') {
				i++
			}
			w := strings.ToLower(strings.ReplaceAll(s[start:i], ".", ""))
			toks = append(toks, dateToken{kind: 'w', word: w})
		default:
			toks = append(toks, dateToken{kind: c})
			i++
		}
	}
	return toks, nil
}

type dateParser struct {
	toks []dateToken
	pos  int

	dates, times, days, zones, rels int

	year, month, day int
	yearDigits       int // 0 = no year given
	hour, min, sec   int
	nsec             int
	weekday          time.Weekday
	dayOrdinal       int
	zoneMinutes      int

	relYears, relMonths, relDays int
	relDur                       time.Duration
}

// tok returns the token k places ahead, or a zero token past the end.
func (p *dateParser) tok(k int) dateToken {
	if p.pos+k < len(p.toks) {
		return p.toks[p.pos+k]
	}
	return dateToken{}
}

func (t dateToken) unsigned() bool { return t.kind == 'n' && !t.signed }

// negative reports a number written with a leading '-', the form the second
// and third fields of 2024-03-05 lex as.
func (t dateToken) negative() bool { return t.kind == 'n' && t.signed && t.num < 0 }

func (p *dateParser) item() error {
	t := p.tok(0)
	switch t.kind {
	case ',':
		p.pos++
		return nil
	case 'n':
		return p.numberItem()
	case 'w':
		return p.wordItem()
	}
	return errInvalidDate
}

func (p *dateParser) numberItem() error {
	t, next := p.tok(0), p.tok(1)

	if t.unsigned() && next.kind == ':' {
		return p.timeItem()
	}
	if unit, ok := dateUnit(next.word); ok && next.kind == 'w' {
		p.pos += 2
		p.addRel(t.num, unit)
		return nil
	}
	if t.signed {
		return errInvalidDate
	}

	switch {
	case next.negative() && p.tok(2).negative(): // 2024-03-05
		day := -p.tok(2).num
		p.pos += 3
		return p.setDate(t.num, len(t.text), -next.num, day)

	case next.kind == '/' && p.tok(2).unsigned():
		a, b := t, p.tok(2)
		if p.tok(3).kind == '/' && p.tok(4).unsigned() {
			c := p.tok(4)
			p.pos += 5
			if len(a.text) >= 4 { // 2024/03/05
				return p.setDate(a.num, len(a.text), b.num, c.num)
			}
			return p.setDate(c.num, len(c.text), a.num, b.num) // 3/5/2024
		}
		p.pos += 3
		return p.setDate(0, 0, a.num, b.num) // 3/5

	case next.kind == 'w' && isMeridian(next.word): // 2pm
		p.pos += 2
		h, err := meridianHour(t.num, next.word)
		if err != nil {
			return err
		}
		return p.setTime(h, 0, 0, 0)
	}

	// 5 Mar [2024] and 5-Mar-2024
	k := 1
	if next.kind == '-' {
		k = 2
	}
	if m, ok := monthNumber(p.tok(k)); ok {
		p.pos += k + 1
		year, digits := 0, 0
		if y := p.tok(0); k == 2 && y.negative() {
			year, digits = -y.num, len(y.text)
			p.pos++
		} else if p.yearAhead() {
			year, digits = y.num, len(y.text)
			p.pos++
		}
		return p.setDate(year, digits, m, t.num)
	}

	p.pos++
	return p.bareNumber(t)
}

// bareNumber is GNU's rule for a number standing alone: the missing year of
// a date already given, a YYYYMMDD date, or an HH / HHMM time.
func (p *dateParser) bareNumber(t dateToken) error {
	digits := len(t.text)
	switch {
	case p.dates > 0 && p.yearDigits == 0 && p.rels == 0 && (p.times > 0 || digits > 2):
		p.year, p.yearDigits = t.num, digits
		return nil
	case digits > 4:
		return p.setDate(t.num/10000, digits-4, t.num/100%100, t.num%100)
	case digits <= 2:
		return p.setTime(t.num, 0, 0, 0)
	default:
		return p.setTime(t.num/100, t.num%100, 0, 0)
	}
}

// yearAhead reports whether the next token is a year following a day and
// month, rather than the start of a time or a relative item.
func (p *dateParser) yearAhead() bool {
	y, after := p.tok(0), p.tok(1)
	if !y.unsigned() || after.kind == ':' {
		return false
	}
	if after.kind == 'w' {
		if _, ok := dateUnit(after.word); ok || isMeridian(after.word) {
			return false
		}
	}
	return true
}

// timeItem parses H:M[:S[.frac]] [am|pm] [+-zone offset].
func (p *dateParser) timeItem() error {
	h := p.tok(0).num
	mt := p.tok(2)
	if !mt.unsigned() {
		return errInvalidDate
	}
	p.pos += 3
	sec, nsec := 0, 0
	if p.tok(0).kind == ':' && p.tok(1).unsigned() {
		sec = p.tok(1).num
		p.pos += 2
		if sep := p.tok(0).kind; (sep == '.' || sep == ',') && p.tok(1).unsigned() {
			frac := p.tok(1).text
			if len(frac) > 9 {
				frac = frac[:9]
			}
			nsec, _ = strconv.Atoi(frac + strings.Repeat("0", 9-len(frac)))
			p.pos += 2
		}
	}
	if w := p.tok(0); w.kind == 'w' && isMeridian(w.word) {
		p.pos++
		var err error
		if h, err = meridianHour(h, w.word); err != nil {
			return err
		}
	}
	if err := p.setTime(h, mt.num, sec, nsec); err != nil {
		return err
	}
	if p.tok(0).kind == 'n' && p.tok(0).signed {
		if _, isUnit := dateUnit(p.tok(1).word); !isUnit {
			off, err := p.zoneOffset()
			if err != nil {
				return err
			}
			return p.setZone(off)
		}
	}
	return nil
}

// zoneOffset parses a signed offset: +5, +0530, -05:00. It returns minutes.
func (p *dateParser) zoneOffset() (int, error) {
	t := p.tok(0)
	sign, n := 1, t.num
	if n < 0 {
		sign, n = -1, -n
	}
	var h, m int
	switch {
	case p.tok(1).kind == ':' && p.tok(2).unsigned():
		h, m = n, p.tok(2).num
		p.pos += 3
	case len(t.text) <= 2:
		h = n
		p.pos++
	default:
		h, m = n/100, n%100
		p.pos++
	}
	if h > 24 || m > 59 {
		return 0, errInvalidDate
	}
	return sign * (h*60 + m), nil
}

func (p *dateParser) wordItem() error {
	w := p.tok(0).word
	if m, ok := monthNumber(p.tok(0)); ok { // Mar 5 [,] [2024]
		d := p.tok(1)
		if !d.unsigned() || p.tok(2).kind == ':' {
			return errInvalidDate
		}
		p.pos += 2
		year, digits := 0, 0
		if p.tok(0).kind == ',' && p.tok(1).unsigned() {
			p.pos++
		}
		if p.yearAhead() {
			year, digits = p.tok(0).num, len(p.tok(0).text)
			p.pos++
		}
		return p.setDate(year, digits, m, d.num)
	}
	if wd, ok := weekdayNumber(w); ok {
		p.pos++
		return p.setWeekday(wd, 0)
	}
	if n, ok := dateOrdinals[w]; ok { // next friday, last month, third day
		next := p.tok(1)
		if wd, ok := weekdayNumber(next.word); ok && next.kind == 'w' {
			p.pos += 2
			return p.setWeekday(wd, n)
		}
		if unit, ok := dateUnit(next.word); ok && next.kind == 'w' {
			p.pos += 2
			p.addRel(n, unit)
			return nil
		}
		return errInvalidDate
	}
	if unit, ok := dateUnit(w); ok { // "day" alone is one day
		p.pos++
		p.addRel(1, unit)
		return nil
	}
	if mins, ok := dateZones[w]; ok {
		p.pos++
		if p.tok(0).kind == 'w' && p.tok(0).word == "dst" {
			mins += 60
			p.pos++
		}
		if p.tok(0).kind == 'n' && p.tok(0).signed { // UTC+3
			off, err := p.zoneOffset()
			if err != nil {
				return err
			}
			mins += off
		}
		return p.setZone(mins)
	}
	p.pos++
	switch w {
	case "t": // the ISO 8601 date/time separator
		if p.dates == 0 || !p.tok(0).unsigned() {
			return errInvalidDate
		}
	case "now", "today":
		p.rels++
	case "yesterday":
		p.addRel(-1, dateUnitDay)
	case "tomorrow":
		p.addRel(1, dateUnitDay)
	case "midnight":
		return p.setTime(0, 0, 0, 0)
	case "noon":
		return p.setTime(12, 0, 0, 0)
	default:
		return errInvalidDate
	}
	return nil
}

func (p *dateParser) setDate(year, yearDigits, month, day int) error {
	if p.dates++; p.dates > 1 || month < 1 || month > 12 || day < 1 || day > 31 {
		return errInvalidDate
	}
	p.year, p.yearDigits, p.month, p.day = year, yearDigits, month, day
	return nil
}

func (p *dateParser) setTime(h, m, s, ns int) error {
	if p.times++; p.times > 1 || h > 23 || m > 59 || s > 60 {
		return errInvalidDate
	}
	p.hour, p.min, p.sec, p.nsec = h, m, s, ns
	return nil
}

func (p *dateParser) setZone(minutes int) error {
	if p.zones++; p.zones > 1 {
		return errInvalidDate
	}
	p.zoneMinutes = minutes
	return nil
}

func (p *dateParser) setWeekday(wd time.Weekday, ordinal int) error {
	if p.days++; p.days > 1 {
		return errInvalidDate
	}
	if p.tok(0).kind == ',' {
		p.pos++
	}
	p.weekday, p.dayOrdinal = wd, ordinal
	return nil
}

// addRel adds n units, negated by a following "ago".
func (p *dateParser) addRel(n int, unit dateRelUnit) {
	if t := p.tok(0); t.kind == 'w' && t.word == "ago" {
		n = -n
		p.pos++
	}
	p.rels++
	p.relYears += n * unit.years
	p.relMonths += n * unit.months
	p.relDays += n * unit.days
	p.relDur += time.Duration(n) * unit.dur
}

func (p *dateParser) resolve(now time.Time, loc *time.Location) (time.Time, error) {
	zone := loc
	if p.zones > 0 {
		zone = time.FixedZone("", p.zoneMinutes*60)
	}
	local := now.In(loc)
	y, mon, d := local.Date()
	if p.dates > 0 {
		mon, d = time.Month(p.month), p.day
		if p.yearDigits > 0 {
			y = p.year
			if p.yearDigits == 2 {
				if y < 69 {
					y += 2000
				} else {
					y += 1900
				}
			}
		}
	}
	h, m, s, ns := 0, 0, 0, 0
	switch {
	case p.times > 0:
		h, m, s, ns = p.hour, p.min, p.sec, p.nsec
	case p.rels > 0 && p.dates == 0 && p.days == 0:
		h, m, s = local.Clock()
		ns = local.Nanosecond()
	}
	if t := time.Date(y, mon, d, 0, 0, 0, 0, time.UTC); t.Day() != d {
		return time.Time{}, errInvalidDate // e.g. Feb 30
	}
	if p.days > 0 && p.dates == 0 {
		// GNU: the weekday on or after the date, moved by whole weeks for
		// an ordinal; "next" skips today, "last" goes back.
		wd := int(time.Date(y, mon, d, 0, 0, 0, 0, time.UTC).Weekday())
		diff := (int(p.weekday) - wd + 7) % 7
		ord := p.dayOrdinal
		if ord > 0 && wd != int(p.weekday) {
			ord--
		}
		d += diff + 7*ord
	}
	t := time.Date(y, mon, d, h, m, s, ns, zone)
	return t.AddDate(p.relYears, p.relMonths, p.relDays).Add(p.relDur), nil
}

// dateRelUnit is one unit of a relative item. Calendar units are kept apart
// from clock time, since months and days vary in length.
type dateRelUnit struct {
	years, months, days int
	dur                 time.Duration
}

var dateUnitDay = dateRelUnit{days: 1}

// dateUnit maps a unit word, singular or plural, to its unit.
func dateUnit(w string) (dateRelUnit, bool) {
	switch strings.TrimSuffix(w, "s") {
	case "year":
		return dateRelUnit{years: 1}, true
	case "month":
		return dateRelUnit{months: 1}, true
	case "fortnight":
		return dateRelUnit{days: 14}, true
	case "week":
		return dateRelUnit{days: 7}, true
	case "day":
		return dateUnitDay, true
	case "hour":
		return dateRelUnit{dur: time.Hour}, true
	case "minute", "min":
		return dateRelUnit{dur: time.Minute}, true
	case "second", "sec":
		return dateRelUnit{dur: time.Second}, true
	}
	return dateRelUnit{}, false
}

var dateOrdinals = map[string]int{
	"last": -1, "this": 0, "next": 1, "first": 1, "third": 3, "fourth": 4,
	"fifth": 5, "sixth": 6, "seventh": 7, "eighth": 8, "ninth": 9, "tenth": 10,
	"eleventh": 11, "twelfth": 12,
}

// dateZones are the zone abbreviations GNU date knows, in minutes east of UTC.
var dateZones = map[string]int{
	"gmt": 0, "ut": 0, "utc": 0, "z": 0, "wet": 0, "west": 60, "bst": 60,
	"art": -180, "brt": -180, "brst": -120, "nst": -210, "ndt": -150,
	"ast": -240, "adt": -180, "est": -300, "edt": -240, "cst": -360,
	"cdt": -300, "mst": -420, "mdt": -360, "pst": -480, "pdt": -420,
	"akst": -540, "akdt": -480, "hst": -600, "hast": -600, "hadt": -540,
	"sst": -660, "wat": 60, "cet": 60, "cest": 120, "met": 60, "mest": 120,
	"mez": 60, "mesz": 120, "eet": 120, "eest": 180, "cat": 120, "sast": 120,
	"eat": 180, "msk": 180, "msd": 240, "ist": 330, "sgt": 480, "kst": 540,
	"jst": 540, "gst": 600, "nzst": 720, "nzdt": 780,
}

func monthNumber(t dateToken) (int, bool) {
	if t.kind != 'w' || len(t.word) < 3 {
		return 0, false
	}
	for m := time.January; m <= time.December; m++ {
		name := strings.ToLower(m.String())
		if t.word == name || t.word == name[:3] || (m == time.September && t.word == "sept") {
			return int(m), true
		}
	}
	return 0, false
}

func weekdayNumber(w string) (time.Weekday, bool) {
	for d := time.Sunday; d <= time.Saturday; d++ {
		name := strings.ToLower(d.String())
		if w == name || w == name[:3] {
			return d, true
		}
	}
	switch w { // GNU's other abbreviations
	case "tues":
		return time.Tuesday, true
	case "wednes", "wednesday":
		return time.Wednesday, true
	case "thur", "thurs":
		return time.Thursday, true
	}
	return 0, false
}

func isMeridian(w string) bool { return w == "am" || w == "pm" }

func meridianHour(h int, meridian string) (int, error) {
	if h < 1 || h > 12 {
		return 0, errInvalidDate
	}
	if h == 12 {
		h = 0
	}
	if meridian == "pm" {
		h += 12
	}
	return h, nil
}
