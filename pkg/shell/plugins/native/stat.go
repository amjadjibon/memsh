package native

import (
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/amjadjibon/memsh/pkg/shell/plugins"
	"mvdan.cc/sh/v3/interp"
)

type StatPlugin struct{}

func (StatPlugin) Name() string        { return "stat" }
func (StatPlugin) Description() string { return "show file status" }
func (StatPlugin) Usage() string {
	return "stat [-L] [-t] [-c FORMAT | --printf=FORMAT] FILE..."
}
func (StatPlugin) Run(ctx context.Context, args []string) error { return runStat(ctx, args) }

var _ plugins.PluginInfo = StatPlugin{}

// statDefaultFormat is GNU stat's default layout. The virtual FS has no
// devices, inodes or links, so those show fixed values; times are the
// modification time, the only one afero keeps.
const statDefaultFormat = "  File: %N\n" +
	"  Size: %-10s\tBlocks: %-10b IO Block: %-6o %F\n" +
	"Device: 0h/0d\tInode: %-11i Links: %h\n" +
	"Access: (%04a/%A)  Uid: (%5u/%8U)   Gid: (%5g/%8G)\n" +
	"Access: %x\n" +
	"Modify: %y\n" +
	"Change: %z\n" +
	" Birth: -\n"

const statTerseFormat = "%n %s %b %f %u %g 0 %i %h 0 0 %X %Y %Z 0 %o\n"

func runStat(ctx context.Context, args []string) error {
	hc := interp.HandlerCtx(ctx)
	sc := plugins.ShellCtx(ctx)

	format, printf := "", false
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
			case "format", "printf":
				if !hasVal {
					if i+1 >= len(args) {
						return fmt.Errorf("stat: option '--%s' requires an argument", name)
					}
					i++
					val = args[i]
				}
				format, printf = val, name == "printf"
				if !printf {
					format += "\n"
				}
			case "dereference":
			case "terse":
				format = statTerseFormat
			case "file-system":
				return fmt.Errorf("stat: --file-system is not supported")
			default:
				return fmt.Errorf("stat: unrecognized option '%s'", a)
			}
			continue
		}
		for j := 1; j < len(a); j++ {
			switch c := a[j]; c {
			case 'L':
			case 't':
				format = statTerseFormat
			case 'f':
				return fmt.Errorf("stat: -f is not supported")
			case 'c':
				v := a[j+1:]
				if v == "" {
					if i+1 >= len(args) {
						return fmt.Errorf("stat: option requires an argument -- 'c'")
					}
					i++
					v = args[i]
				}
				format, printf = v+"\n", false
				j = len(a)
			default:
				return fmt.Errorf("stat: invalid option -- '%c'", c)
			}
		}
	}
	if len(files) == 0 {
		return fmt.Errorf("stat: missing operand")
	}
	if format == "" {
		format = statDefaultFormat
	}
	if printf {
		format = escapes(format)
	}

	uid, gid, user, group := resolveIdentity(sc)
	failed := false
	for _, target := range files {
		info, err := sc.FS.Stat(sc.ResolvePath(target))
		if err != nil {
			fmt.Fprintf(hc.Stderr, "stat: cannot statx '%s': %s\n", target, fsErrText(err))
			failed = true
			continue
		}
		f := statFields{name: target, info: info, uid: uid, gid: gid, user: user, group: group}
		io.WriteString(hc.Stdout, f.format(format))
	}
	if failed {
		return interp.ExitStatus(1)
	}
	return nil
}

type statFields struct {
	name                  string
	info                  os.FileInfo
	uid, gid, user, group string
}

func (f statFields) fileType() string {
	switch {
	case f.info.IsDir():
		return "directory"
	case f.info.Mode()&os.ModeSymlink != 0:
		return "symbolic link"
	case f.info.Mode()&os.ModeCharDevice != 0:
		return "character special file"
	case f.info.Mode()&os.ModeDevice != 0:
		return "block special file"
	case f.info.Mode()&os.ModeNamedPipe != 0:
		return "fifo"
	case f.info.Mode()&os.ModeSocket != 0:
		return "socket"
	case f.info.Size() == 0:
		return "regular empty file"
	}
	return "regular file"
}

// format expands GNU stat's % directives, with printf-style flags and width
// (for example %-10s).
func (f statFields) format(format string) string {
	var b strings.Builder
	for i := 0; i < len(format); i++ {
		if format[i] != '%' || i+1 >= len(format) {
			b.WriteByte(format[i])
			continue
		}
		j := i + 1
		for j < len(format) && strings.IndexByte("-+ #0123456789.", format[j]) >= 0 {
			j++
		}
		if j >= len(format) {
			b.WriteString(format[i:])
			break
		}
		spec, conv := format[i+1:j], format[j]
		i = j
		if conv == '%' {
			b.WriteByte('%')
			continue
		}
		val, numeric, ok := f.directive(conv)
		if !ok {
			b.WriteByte('?')
			continue
		}
		if numeric {
			n, _ := strconv.ParseInt(val, 10, 64)
			b.WriteString(fmt.Sprintf("%"+spec+"d", n))
		} else {
			b.WriteString(fmt.Sprintf("%"+spec+"s", val))
		}
	}
	return b.String()
}

func (f statFields) directive(c byte) (string, bool, bool) {
	mode := f.info.Mode()
	mtime := f.info.ModTime()
	itoa := func(n int64) (string, bool, bool) { return strconv.FormatInt(n, 10), true, true }
	str := func(s string) (string, bool, bool) { return s, false, true }
	switch c {
	case 'n':
		return str(f.name)
	case 'N':
		return str("'" + f.name + "'")
	case 's':
		return itoa(f.info.Size())
	case 'b':
		return itoa((f.info.Size() + 511) / 512)
	case 'B':
		return itoa(512)
	case 'o':
		return itoa(4096)
	case 'a':
		// The octal digits, read as a decimal number so %04a zero-pads.
		n, _ := strconv.ParseInt(strconv.FormatUint(uint64(mode.Perm()), 8), 10, 64)
		return itoa(n)
	case 'A':
		return str(modeString(mode))
	case 'f':
		return str(strconv.FormatUint(uint64(mode.Perm())|unixFileType(mode), 16))
	case 'F':
		return str(f.fileType())
	case 'u':
		return str(f.uid)
	case 'U':
		return str(f.user)
	case 'g':
		return str(f.gid)
	case 'G':
		return str(f.group)
	case 'h':
		return itoa(1)
	case 'i', 'd', 'D', 't', 'T':
		return itoa(0)
	case 'm':
		return str("/")
	case 'x', 'y', 'z':
		return str(strftime(mtime, "%Y-%m-%d %H:%M:%S.%N %z"))
	case 'X', 'Y', 'Z':
		return itoa(mtime.Unix())
	case 'w':
		return str("-")
	case 'W':
		return itoa(0)
	}
	return "", false, false
}

// unixFileType is the S_IFMT bits of st_mode for a Go file mode, as %f
// prints them.
func unixFileType(m os.FileMode) uint64 {
	switch {
	case m.IsDir():
		return 0o040000
	case m&os.ModeSymlink != 0:
		return 0o120000
	case m&os.ModeCharDevice != 0:
		return 0o020000
	case m&os.ModeDevice != 0:
		return 0o060000
	case m&os.ModeNamedPipe != 0:
		return 0o010000
	case m&os.ModeSocket != 0:
		return 0o140000
	}
	return 0o100000
}
