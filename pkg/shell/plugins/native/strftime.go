package native

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// strftime formats t like GNU date's +FORMAT: the usual % conversions plus
// the -, _, 0 and ^ flags, a field width, and %:z / %::z.
func strftime(t time.Time, format string) string {
	var b strings.Builder
	for i := 0; i < len(format); i++ {
		c := format[i]
		if c != '%' || i+1 >= len(format) {
			b.WriteByte(c)
			continue
		}
		pct := i
		i++
		var flag byte
		for i < len(format) && strings.IndexByte("-_0^#", format[i]) >= 0 {
			flag = format[i]
			i++
		}
		width := -1
		start := i
		for i < len(format) && format[i] >= '0' && format[i] <= '9' {
			i++
		}
		if i > start {
			width, _ = strconv.Atoi(format[start:i])
		}
		colons := 0
		for i < len(format) && format[i] == ':' {
			colons++
			i++
		}
		if i >= len(format) {
			b.WriteString(format[pct:]) // incomplete conversion: print as is
			break
		}
		b.WriteString(strftimeConv(t, format[i], flag, width, colons))
	}
	return b.String()
}

// strftimePad formats a number with the default padding (pad char and width) unless
// a flag or explicit width overrides it.
func strftimePad(n int, defWidth int, defPad byte, flag byte, width int) string {
	s := strconv.Itoa(n)
	if width < 0 {
		width = defWidth
	}
	pad := defPad
	switch flag {
	case '-':
		return s
	case '_':
		pad = ' '
	case '0':
		pad = '0'
	}
	if len(s) < width {
		s = strings.Repeat(string(pad), width-len(s)) + s
	}
	return s
}

func strftimeConv(t time.Time, c byte, flag byte, width, colons int) string {
	num := func(n, w int) string { return strftimePad(n, w, '0', flag, width) }
	spaced := func(n, w int) string { return strftimePad(n, w, ' ', flag, width) }
	text := func(s string) string {
		if flag == '^' {
			s = strings.ToUpper(s)
		}
		if width > len(s) {
			s = strings.Repeat(" ", width-len(s)) + s
		}
		return s
	}
	hour12 := t.Hour() % 12
	if hour12 == 0 {
		hour12 = 12
	}
	isoYear, isoWeek := t.ISOWeek()
	switch c {
	case '%':
		return "%"
	case 'a':
		return text(t.Format("Mon"))
	case 'A':
		return text(t.Format("Monday"))
	case 'b', 'h':
		return text(t.Format("Jan"))
	case 'B':
		return text(t.Format("January"))
	case 'c':
		return text(strftime(t, "%a %b %e %H:%M:%S %Y"))
	case 'C':
		return num(t.Year()/100, 2)
	case 'd':
		return num(t.Day(), 2)
	case 'D':
		return text(strftime(t, "%m/%d/%y"))
	case 'e':
		return spaced(t.Day(), 2)
	case 'F':
		return text(strftime(t, "%Y-%m-%d"))
	case 'g':
		return num(isoYear%100, 2)
	case 'G':
		return num(isoYear, 4)
	case 'H':
		return num(t.Hour(), 2)
	case 'I':
		return num(hour12, 2)
	case 'j':
		return num(t.YearDay(), 3)
	case 'k':
		return spaced(t.Hour(), 2)
	case 'l':
		return spaced(hour12, 2)
	case 'm':
		return num(int(t.Month()), 2)
	case 'M':
		return num(t.Minute(), 2)
	case 'n':
		return "\n"
	case 'N':
		ns := fmt.Sprintf("%09d", t.Nanosecond())
		if width > 0 && width < 9 {
			ns = ns[:width]
		}
		return ns
	case 'p':
		if flag == '#' {
			return strings.ToLower(t.Format("PM"))
		}
		return t.Format("PM")
	case 'P':
		return strings.ToLower(t.Format("PM"))
	case 'r':
		return text(strftime(t, "%I:%M:%S %p"))
	case 'R':
		return text(strftime(t, "%H:%M"))
	case 's':
		return strconv.FormatInt(t.Unix(), 10)
	case 'S':
		return num(t.Second(), 2)
	case 't':
		return "\t"
	case 'T':
		return text(strftime(t, "%H:%M:%S"))
	case 'u':
		wd := int(t.Weekday())
		if wd == 0 {
			wd = 7
		}
		return num(wd, 1)
	case 'U':
		return num((t.YearDay()+6-int(t.Weekday()))/7, 2)
	case 'V':
		return num(isoWeek, 2)
	case 'w':
		return num(int(t.Weekday()), 1)
	case 'W':
		return num((t.YearDay()+6-(int(t.Weekday())+6)%7)/7, 2)
	case 'x':
		return text(strftime(t, "%m/%d/%y"))
	case 'X':
		return text(strftime(t, "%H:%M:%S"))
	case 'y':
		return num(t.Year()%100, 2)
	case 'Y':
		return num(t.Year(), 4)
	case 'z':
		switch colons {
		case 1:
			return t.Format("-07:00")
		case 2:
			return t.Format("-07:00:00")
		}
		return t.Format("-0700")
	case 'Z':
		return text(t.Format("MST"))
	}
	return "%" + string(c)
}
