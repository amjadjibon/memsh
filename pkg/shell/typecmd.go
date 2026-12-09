package shell

import (
	"context"
	"fmt"
	"strings"

	"mvdan.cc/sh/v3/interp"
	"mvdan.cc/sh/v3/syntax"
)

// mvdan.cc/sh answers "type" and "command -v/-V" from the host's PATH, which
// is wrong for memsh: its commands are plugins with no file behind them, and
// a host path is reported for programs the shell will refuse to run. memsh
// answers them itself, in bash's order: alias, keyword, function, builtin,
// then plugin (reported as a builtin, since it runs in-process), and only
// with external commands allowed, a file on the host PATH.

// isCommandQuery reports whether a "command" call only describes its
// arguments (-v or -V) rather than running them.
func isCommandQuery(args []string) bool {
	for _, a := range args[1:] {
		if a == "--" || !strings.HasPrefix(a, "-") || a == "-" {
			return false
		}
		if strings.ContainsAny(a, "vV") {
			return true
		}
	}
	return false
}

// commandKind is how one name resolves.
type commandKind struct {
	kind string // alias, keyword, function, builtin or file
	text string // the alias value or the file's path
}

// lookupCommand lists every way name resolves, highest priority first.
func (s *Shell) lookupCommand(ctx context.Context, name string) []commandKind {
	var kinds []commandKind
	if v, ok := s.lookupAlias(name); ok {
		kinds = append(kinds, commandKind{kind: "alias", text: v})
	}
	if syntax.IsKeyword(name) {
		kinds = append(kinds, commandKind{kind: "keyword"})
	}
	if s.runner.Funcs[name] != nil {
		kinds = append(kinds, commandKind{kind: "function"})
	}
	if _, isPlugin := s.commandInfo(name); interp.IsBuiltin(name) || isPlugin {
		kinds = append(kinds, commandKind{kind: "builtin"})
	}
	if path, ok := s.hostPath(ctx, name); ok {
		kinds = append(kinds, commandKind{kind: "file", text: path})
	}
	return kinds
}

// hostPath finds name on the host PATH, only when host commands may run.
func (s *Shell) hostPath(ctx context.Context, name string) (string, bool) {
	if !s.allowExternalCmds {
		return "", false
	}
	hc := interp.HandlerCtx(ctx)
	path, err := interp.LookPathDir(hc.Dir, hc.Env, name)
	return path, err == nil
}

func describeCommand(name string, k commandKind) string {
	switch k.kind {
	case "alias":
		return fmt.Sprintf("%s is aliased to `%s'", name, k.text)
	case "keyword":
		return name + " is a shell keyword"
	case "function":
		return name + " is a function"
	case "builtin":
		return name + " is a shell builtin"
	}
	return name + " is " + k.text
}

// runType implements bash's type [-afptP] name...
func (s *Shell) runType(ctx context.Context, args []string) error {
	hc := interp.HandlerCtx(ctx)
	all, mode := false, ""
	names := args[1:]
	for len(names) > 0 && strings.HasPrefix(names[0], "-") && names[0] != "-" {
		flag := names[0]
		names = names[1:]
		if flag == "--" {
			break
		}
		for _, c := range flag[1:] {
			switch c {
			case 'a':
				all = true
			case 'f': // skip functions; not tracked separately here
			case 'p', 'P', 't':
				mode = string(c)
			default:
				fmt.Fprintf(hc.Stderr, "type: -%c: invalid option\n", c)
				return interp.ExitStatus(2)
			}
		}
	}

	status := 0
	for _, name := range names {
		kinds := s.lookupCommand(ctx, name)
		if mode == "P" { // only a file counts
			kinds = filterKinds(kinds, "file")
		}
		if len(kinds) == 0 {
			if mode == "" {
				fmt.Fprintf(hc.Stderr, "type: %s: not found\n", name)
			}
			status = 1
			continue
		}
		if !all {
			kinds = kinds[:1]
		}
		for _, k := range kinds {
			switch mode {
			case "t":
				fmt.Fprintln(hc.Stdout, k.kind)
			case "p", "P":
				if k.kind == "file" {
					fmt.Fprintln(hc.Stdout, k.text)
				}
			default:
				fmt.Fprintln(hc.Stdout, describeCommand(name, k))
			}
		}
	}
	if status != 0 {
		return interp.ExitStatus(status)
	}
	return nil
}

// runCommandQuery implements "command -v name..." and "command -V name...".
// The status is that of the last name, as in bash.
func (s *Shell) runCommandQuery(ctx context.Context, args []string) error {
	hc := interp.HandlerCtx(ctx)
	verbose := false
	names := args[1:]
	for len(names) > 0 && strings.HasPrefix(names[0], "-") && names[0] != "-" {
		flag := names[0]
		names = names[1:]
		if flag == "--" {
			break
		}
		for _, c := range flag[1:] {
			switch c {
			case 'v':
			case 'V':
				verbose = true
			case 'p':
			default:
				fmt.Fprintf(hc.Stderr, "command: -%c: invalid option\n", c)
				return interp.ExitStatus(2)
			}
		}
	}

	status := 0
	for _, name := range names {
		status = 0
		kinds := s.lookupCommand(ctx, name)
		if len(kinds) == 0 {
			if verbose {
				fmt.Fprintf(hc.Stderr, "command: %s: not found\n", name)
			}
			status = 1
			continue
		}
		k := kinds[0]
		switch {
		case verbose:
			fmt.Fprintln(hc.Stdout, describeCommand(name, k))
		case k.kind == "alias":
			fmt.Fprintf(hc.Stdout, "alias %s='%s'\n", name, strings.ReplaceAll(k.text, "'", `'\''`))
		case k.kind == "file":
			fmt.Fprintln(hc.Stdout, k.text)
		default:
			fmt.Fprintln(hc.Stdout, name)
		}
	}
	if status != 0 {
		return interp.ExitStatus(status)
	}
	return nil
}

func filterKinds(kinds []commandKind, kind string) []commandKind {
	var out []commandKind
	for _, k := range kinds {
		if k.kind == kind {
			out = append(out, k)
		}
	}
	return out
}

// trackAliases mirrors alias and unalias calls into s.aliases, so type,
// command -v and which see aliases defined while the shell runs. mvdan.cc/sh
// keeps its own table private.
func (s *Shell) trackAliases(args []string) {
	s.aliasMu.Lock()
	defer s.aliasMu.Unlock()
	switch args[0] {
	case "alias":
		for _, a := range args[1:] {
			if name, value, ok := strings.Cut(a, "="); ok && name != "" && !strings.HasPrefix(name, "-") {
				s.aliases[name] = value
			}
		}
	case "unalias":
		for _, a := range args[1:] {
			if a == "-a" {
				clear(s.aliases)
				continue
			}
			delete(s.aliases, a)
		}
	}
}

func (s *Shell) lookupAlias(name string) (string, bool) {
	s.aliasMu.Lock()
	defer s.aliasMu.Unlock()
	v, ok := s.aliases[name]
	return v, ok
}
