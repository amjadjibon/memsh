package shell

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"

	"github.com/amjadjibon/memsh/pkg/network"
	"github.com/amjadjibon/memsh/pkg/shell/plugins"
	"github.com/amjadjibon/memsh/pkg/shell/plugins/native"
	"github.com/spf13/afero"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/interp"
	"mvdan.cc/sh/v3/syntax"
)

var ErrExit = errors.New("exit")

// maxSourceDepth limits recursive `source` calls to prevent stack overflow.
const maxSourceDepth = 16

type Shell struct {
	fs  afero.Fs
	cwd string
	env map[string]string

	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer

	runner        *interp.Runner
	plugins       pluginRegistry
	builtins      map[string]BuiltinFunc
	nativePlugins map[string]plugins.Plugin
	fds           map[uint32]afero.File
	nextFd        uint32
	freeFds       []uint32

	wasmEnabled       bool
	allowExternalCmds bool
	allowHostListen   bool
	inheritEnv        bool

	pluginFilter map[string]struct{}

	rt       wazero.Runtime
	compiled map[string]wazero.CompiledModule

	aliases map[string]string
	aliasMu sync.Mutex // calls run concurrently under & and process substitution

	procMu      sync.Mutex
	procSubsts  map[string]*procSubst // active process substitutions by path
	sourceDepth int
	realCwd     string
	startCwd    string // virtual cwd the runner was started in (see virtualDir)

	networkPolicy network.Policy
	networkLimits network.Limits
	networkUsage  network.Usage
	networkMeter  *network.Meter
	networkDialer *network.Dialer
}

type shellEnviron struct {
	env    map[string]string
	parent expand.Environ
}

func newShellEnviron(env map[string]string, inheritEnv bool) *shellEnviron {
	var parent expand.Environ
	if inheritEnv {
		parent = expand.ListEnviron(os.Environ()...)
	} else {
		parent = expand.ListEnviron()
	}
	return &shellEnviron{env: env, parent: parent}
}

func (e *shellEnviron) Get(name string) expand.Variable {
	if v, ok := e.env[name]; ok {
		return expand.Variable{Set: true, Exported: true, Kind: expand.String, Str: v}
	}
	return e.parent.Get(name)
}

func (e *shellEnviron) Each(fn func(name string, vr expand.Variable) bool) {
	// Yield each name once: shell-set values override inherited ones.
	stopped := false
	e.parent.Each(func(name string, vr expand.Variable) bool {
		if _, ok := e.env[name]; ok {
			return true
		}
		if !fn(name, vr) {
			stopped = true
			return false
		}
		return true
	})
	if stopped {
		return
	}
	for name, v := range e.env {
		if !fn(name, expand.Variable{Set: true, Exported: true, Kind: expand.String, Str: v}) {
			return
		}
	}
}

// exportedVar returns the value of name if it is exported in env.
func exportedVar(env expand.Environ, name string) string {
	if vr := env.Get(name); vr.Exported && vr.IsSet() {
		return vr.String()
	}
	return ""
}

// exportedVars returns every exported, set variable in env.
func exportedVars(env expand.Environ) map[string]string {
	out := make(map[string]string)
	env.Each(func(name string, vr expand.Variable) bool {
		if vr.Exported && vr.IsSet() {
			out[name] = vr.String()
		}
		return true
	})
	return out
}

// wasmMaxMemoryPages caps a WASM plugin's linear memory (64 KiB pages):
// 16384 pages = 1 GiB, enough for the Python/Ruby/PHP runtimes.
const wasmMaxMemoryPages = 16384

func New(opts ...Option) (*Shell, error) {
	s := &Shell{
		fs:            afero.NewMemMapFs(),
		cwd:           "/",
		env:           make(map[string]string),
		stdin:         os.Stdin,
		stdout:        os.Stdout,
		stderr:        os.Stderr,
		plugins:       make(pluginRegistry),
		builtins:      make(map[string]BuiltinFunc),
		nativePlugins: make(map[string]plugins.Plugin),
		fds:           make(map[uint32]afero.File),
		nextFd:        3,
		compiled:      make(map[string]wazero.CompiledModule),
		aliases:       make(map[string]string),
		wasmEnabled:   true,
		inheritEnv:    true,
		realCwd:       "/",
		networkPolicy: network.DefaultPolicy(),
		networkLimits: network.Limits{},
		networkUsage:  network.Usage{},
	}

	for _, p := range defaultNativePlugins() {
		s.Register(p)
	}

	for _, opt := range opts {
		opt(s)
	}
	if s.networkMeter == nil {
		s.networkMeter = network.NewMeterFromUsage(s.networkLimits, s.networkUsage)
	}
	if s.networkDialer == nil {
		s.networkDialer = network.NewDialer(network.DialerConfig{
			Policy: s.networkPolicy,
			Meter:  s.networkMeter,
		})
	}

	s.startCwd = s.cwd
	realCwd := s.cwd
	if _, err := os.Stat(realCwd); err != nil {
		tmp, err := os.MkdirTemp("", "memsh-cwd-*")
		if err != nil {
			return nil, fmt.Errorf("memsh: create temp cwd: %w", err)
		}
		s.realCwd = tmp
	} else {
		s.realCwd = realCwd
	}

	shellEnv := newShellEnviron(s.env, s.inheritEnv)

	runner, err := interp.New(
		interp.StdIO(s.stdin, s.stdout, s.stderr),
		interp.Env(shellEnv),
		interp.Dir(s.realCwd),
		interp.OpenHandler(s.openHandler),
		interp.ReadDirHandler2(s.readDirHandler),
		interp.StatHandler(s.statHandler),
		interp.AccessHandler(s.accessHandler),
		interp.CallHandler(s.callHandler),
		interp.ProcSubstHandler(s.procSubstHandler),
		interp.ExecHandlers(s.execHandler),
		interp.Interactive(true), // enable alias expansion
	)
	if err != nil {
		return nil, err
	}
	s.runner = runner

	if s.wasmEnabled {
		if err := s.loadPlugins(); err != nil {
			return nil, err
		}

		if len(s.plugins) > 0 {
			initCtx := context.Background()
			// CloseOnContextDone lets a request timeout terminate a running
			// module (otherwise a guest busy loop never returns), and the
			// page limit caps guest linear memory at wasmMaxMemoryPages*64KiB.
			s.rt = wazero.NewRuntimeWithConfig(initCtx, wazero.NewRuntimeConfig().
				WithCloseOnContextDone(true).
				WithMemoryLimitPages(wasmMaxMemoryPages))
			wasi_snapshot_preview1.MustInstantiate(initCtx, s.rt)

			for name, wasm := range s.plugins {
				cm, err := s.rt.CompileModule(initCtx, wasm.Bytes)
				if err != nil {
					_ = s.rt.Close(initCtx)
					return nil, fmt.Errorf("plugin %s: compile: %w", name, err)
				}
				s.compiled[name] = cm
			}
		}
	}

	// Pre-seed aliases from WithAliases option by running alias commands.
	if len(s.aliases) > 0 {
		var initScript strings.Builder
		for name, value := range s.aliases {
			// Use single-quote wrapping; escape any single quotes in value.
			escaped := strings.ReplaceAll(value, "'", `'\''`)
			fmt.Fprintf(&initScript, "alias %s='%s'\n", name, escaped)
		}
		if initErr := s.Run(context.Background(), initScript.String()); initErr != nil {
			return nil, fmt.Errorf("WithAliases init: %w", initErr)
		}
	}

	return s, nil
}

func (s *Shell) Close() error {
	if s.rt != nil {
		return s.rt.Close(context.Background())
	}
	return nil
}

// pluginBuiltins are mvdan.cc/sh builtins that memsh replaces with its own
// more complete plugin of the same name.
var pluginBuiltins = map[string]bool{"printf": true}

// pluginCallPrefix marks a call rewritten by callHandler. A shell word cannot
// contain a NUL byte, so no script can name such a command itself.
const pluginCallPrefix = "\x00plugin:"

// callHandler sends calls of a builtin listed in pluginBuiltins to its plugin,
// and type and command -v/-V to memsh's own versions (see typecmd.go):
// mvdan.cc/sh runs its own builtins without consulting the exec handler, so
// the name is rewritten for dispatch to map back. A shell function of that
// name still wins, as in bash. alias and unalias are also mirrored.
func (s *Shell) callHandler(_ context.Context, args []string) ([]string, error) {
	name := args[0]
	if s.runner.Funcs[name] != nil {
		return args, nil
	}
	switch {
	case name == "alias" || name == "unalias":
		s.trackAliases(args)
		return args, nil
	case name == "type" || name == "command" && isCommandQuery(args):
	case !pluginBuiltins[name]:
		return args, nil
	default:
		if _, ok := s.builtins[name]; !ok { // disabled by configuration
			return args, nil
		}
	}
	if name == "printf" {
		if assign, ok := printfToVar(args); ok {
			return assign, nil
		}
	}
	rewritten := make([]string, len(args))
	copy(rewritten, args)
	rewritten[0] = pluginCallPrefix + name
	return rewritten, nil
}

// printfVarRef is a name printf -v may assign: a variable or an array element
// with a plain subscript.
var printfVarRef = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\[[A-Za-z0-9_.:+-]+\])?$`)

// printfToVar handles "printf -v NAME FORMAT [ARG...]". mvdan.cc/sh's printf
// lacks -v and a plugin cannot set shell variables, so the output is formatted
// here and the call becomes an eval of a plain assignment, which (as bash's
// printf -v does) sets a local variable when one is in scope. Messages and
// the exit status are replayed after the assignment.
func printfToVar(args []string) ([]string, bool) {
	if len(args) < 4 || args[1] != "-v" || !printfVarRef.MatchString(args[2]) {
		return nil, false // the plugin reports the usage error
	}
	rest := args[3:]
	if rest[0] == "--" {
		rest = rest[1:]
	}
	if len(rest) == 0 {
		return nil, false
	}
	var stderr strings.Builder
	out, status := native.Sprintf(&stderr, rest[0], rest[1:])
	// A shell variable cannot hold NUL bytes; bash drops them too.
	script := args[2] + "=" + singleQuote(strings.ReplaceAll(out, "\x00", ""))
	if stderr.Len() > 0 {
		script += "; printf '%s' " + singleQuote(stderr.String()) + " >&2"
	}
	if status != 0 {
		script += fmt.Sprintf("; (exit %d)", status)
	}
	return []string{"eval", script}, true
}

func singleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Exit statuses bash uses for a command that cannot be run.
const (
	exitCommandFailed   = 1
	exitCommandNotFound = 127
	exitBrokenPipe      = 141
)

func (s *Shell) execHandler(next interp.ExecHandlerFunc) interp.ExecHandlerFunc {
	run := s.dispatch(next)
	return func(ctx context.Context, args []string) error {
		return commandStatus(ctx, args, run(ctx, args))
	}
}

// commandStatus turns a command's error into the exit status bash would give
// it, printing the message to the command's stderr. Returning any other error
// to mvdan.cc/sh aborts the whole script, which would break "||", "if" and
// "$?". Exit requests, explicit statuses and cancellation pass through
// unchanged so they still stop the run.
//
// Messages follow GNU tools, "cmd: message", adding the command's name when
// the plugin did not; a missing command reads as in bash, with the shell's
// name: "memsh: cmd: command not found".
func commandStatus(ctx context.Context, args []string, err error) error {
	if err == nil || errors.Is(err, ErrExit) || ctx.Err() != nil {
		return err
	}
	if errors.As(err, new(interp.ExitStatus)) {
		return err
	}
	if errors.Is(err, syscall.EPIPE) || errors.Is(err, io.ErrClosedPipe) {
		// The reader went away, as in "cmd | head -1": a real process would
		// die of SIGPIPE silently with status 128+13.
		return interp.ExitStatus(exitBrokenPipe)
	}
	status := interp.ExitStatus(exitCommandFailed)
	prefix := ""
	if errors.Is(err, plugins.ErrCommandNotFound) {
		status, prefix = exitCommandNotFound, "memsh: "
	} else if name := commandName(args); name != "" && !hasCommandPrefix(err.Error(), name) {
		prefix = name + ": "
	}
	fmt.Fprintf(interp.HandlerCtx(ctx).Stderr, "%s%v\n", prefix, err)
	return &CommandError{Err: err, Status: status}
}

// ReportRunError prints an error returned by [Shell.Run] to w, prefixed with
// "memsh: ". Errors that carry an exit status are skipped: the failing command
// already printed its message, and bash does not report a bare non-zero status.
func ReportRunError(w io.Writer, err error) {
	if err == nil {
		return
	}
	if errors.As(err, new(interp.ExitStatus)) {
		return
	}
	fmt.Fprintf(w, "memsh: %v\n", err)
}

// CommandError is a failed command whose message has already been printed to
// its stderr. It carries an [interp.ExitStatus], so the script keeps running
// and [Shell.Run] returns it when it was the last command, with the original
// message still available through Error and Unwrap.
type CommandError struct {
	Err    error
	Status interp.ExitStatus
}

func (e *CommandError) Error() string { return e.Err.Error() }

// Unwrap exposes both the command's error and its exit status to errors.Is
// and errors.As.
func (e *CommandError) Unwrap() []error { return []error{e.Err, e.Status} }

// dispatch resolves args[0] to a native builtin, a WASM plugin or (when
// allowed) a host command, and runs it with the shell context attached.
func (s *Shell) dispatch(next interp.ExecHandlerFunc) interp.ExecHandlerFunc {
	return func(ctx context.Context, args []string) error {
		if len(args) == 0 {
			return nil
		}
		if name, ok := strings.CutPrefix(args[0], pluginCallPrefix); ok {
			args = append([]string{name}, args[1:]...)
			switch name {
			case "type":
				return s.runType(ctx, args)
			case "command":
				return s.runCommandQuery(ctx, args)
			}
		}

		// Resolve against the directory this command runs in (after any cd
		// earlier in the same script, or inside a subshell), not s.cwd, which
		// only advances when Run returns.
		hc := interp.HandlerCtx(ctx)
		cwd := s.virtualDir(hc.Dir)
		resolve := func(p string) string {
			if filepath.IsAbs(p) {
				return p
			}
			return filepath.Join(cwd, p)
		}

		var vfs afero.Fs = s.fs
		if substs := s.activeProcSubsts(args); substs != nil {
			vfs = procSubstFs{Fs: s.fs, substs: substs}
		}

		ctx = plugins.WithShellContext(ctx, plugins.ShellContext{
			FS:  vfs,
			Cwd: cwd,
			// Read the environment this command was started with, so exported
			// variables and "VAR=x cmd" prefixes are visible, not just the
			// shell's starting environment.
			Env:         func(key string) string { return exportedVar(hc.Env, key) },
			EnvAll:      func() map[string]string { return exportedVars(hc.Env) },
			SetEnv:      func(key, value string) { s.env[key] = value },
			ResolvePath: resolve,
			SetCwd:      s.changeDir,
			Run:         s.Run,
			Exec:        s.execArgs,
			Exit:        func() error { return ErrExit },
			AliasLookup: func(name string) (string, bool) {
				return s.lookupAlias(name)
			},
			CommandInfo:  s.commandInfo,
			CommandNames: s.Commands,
			SourceFile:   s.sourceFile,
			NetworkDialContext: func(ctx context.Context, networkName, address string) (net.Conn, error) {
				if s.networkDialer == nil {
					return nil, fmt.Errorf("network dialer not configured")
				}
				return s.networkDialer.DialContext(ctx, networkName, address)
			},
			AllowHostListen: s.allowHostListen,
		})

		if fn, ok := s.builtins[args[0]]; ok {
			return fn(ctx, args)
		}
		if _, ok := s.plugins[args[0]]; ok {
			return s.runPlugin(ctx, args[0], args)
		}
		if s.allowExternalCmds {
			return next(ctx, args)
		}
		if isGatedInterpreter(args[0]) {
			return fmt.Errorf("%s: disabled by default because it can reach the host OS; "+
				"enable with --unsafe-interpreters (memsh) or WithUnsafeInterpreters(true) (library): %w", args[0], plugins.ErrCommandNotFound)
		}
		return fmt.Errorf("%s: %w", args[0], plugins.ErrCommandNotFound)
	}
}

// execArgs runs args as a command from inside a plugin (xargs, time, watch,
// ...). It returns the command's raw error rather than an exit status so the
// calling plugin decides how to report it.
func (s *Shell) execArgs(ctx context.Context, args []string) error {
	notFound := func(_ context.Context, args []string) error {
		return fmt.Errorf("%s: %w", args[0], plugins.ErrCommandNotFound)
	}
	return s.dispatch(notFound)(ctx, args)
}

func (s *Shell) changeDir(dir string) error {
	target := s.resolvePath(dir)

	info, err := s.fs.Stat(target)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("cd: %s: No such file or directory", dir)
		}
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("cd: %s: Not a directory", dir)
	}

	s.cwd = target
	s.runner.Dir = target
	return nil
}

func (s *Shell) sourceFile(ctx context.Context, path string) error {
	s.sourceDepth++
	defer func() { s.sourceDepth-- }()
	if s.sourceDepth > maxSourceDepth {
		return fmt.Errorf("source: maximum recursion depth (%d) exceeded", maxSourceDepth)
	}

	var data []byte
	var err error
	if strings.HasPrefix(path, "https://") || strings.HasPrefix(path, "http://") {
		data, err = sourceURL(ctx, path, s.networkDialer)
	} else {
		data, err = afero.ReadFile(s.fs, s.handlerPath(ctx, path))
	}
	if err != nil {
		return fmt.Errorf("source: %s: %w", path, err)
	}
	return s.Run(ctx, string(data))
}

// sourceURL fetches a script from a URL and returns its contents.
// The response body is capped at 10 MiB to prevent memory exhaustion.
func sourceURL(ctx context.Context, url string, dialer *network.Dialer) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "memsh/1.0")

	transport := http.DefaultTransport.(*http.Transport).Clone()
	// Never use the host's HTTP(S)_PROXY: the policy dialer would then only
	// see the proxy's address, and the proxy would fetch any destination,
	// private and metadata addresses included.
	transport.Proxy = nil
	if dialer != nil {
		transport.DialContext = dialer.DialContext
	}
	client := &http.Client{Transport: transport}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %s", resp.Status)
	}

	const maxSize = 10 << 20 // 10 MiB
	return io.ReadAll(io.LimitReader(resp.Body, maxSize))
}

func (s *Shell) Register(p plugins.Plugin) {
	s.builtins[p.Name()] = p.Run
	s.nativePlugins[p.Name()] = p
}

func (s *Shell) Cwd() string {
	return s.cwd
}

func (s *Shell) FS() afero.Fs {
	return s.fs
}

// NetworkUsage returns cumulative network usage tracked by this shell.
func (s *Shell) NetworkUsage() network.Usage {
	if s.networkMeter == nil {
		return network.Usage{}
	}
	return s.networkMeter.Snapshot()
}

// Commands returns all command names known to this shell instance:
// the static builtin list, registered native plugins, and loaded WASM plugins.
func (s *Shell) Commands() []string {
	seen := make(map[string]bool, len(s.builtins)+len(s.compiled))
	var names []string
	add := func(name string) {
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	for n := range s.builtins {
		add(n)
	}
	for n := range s.compiled {
		add(n)
	}
	sort.Strings(names)
	return names
}

// DefaultCommands returns all command names available in a default shell
// (static builtins + default native plugins) without creating a Shell instance.
func DefaultCommands() []string {
	seen := make(map[string]bool, len(defaultNativePlugins())+8)
	var names []string
	add := func(name string) {
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	for _, p := range defaultNativePlugins() {
		add(p.Name())
	}
	sort.Strings(names)
	return names
}

func (s *Shell) commandInfo(name string) (plugins.CommandInfo, bool) {
	if p, ok := s.nativePlugins[name]; ok {
		info := plugins.CommandInfo{Kind: "native plugin"}
		if pi, ok := p.(plugins.PluginInfo); ok {
			info.Description = pi.Description()
			info.Usage = pi.Usage()
		}
		return info, true
	}
	if _, ok := s.builtins[name]; ok {
		return plugins.CommandInfo{Kind: "native plugin"}, true
	}
	if _, ok := s.plugins[name]; ok {
		return plugins.CommandInfo{Kind: "WASM plugin"}, true
	}
	return plugins.CommandInfo{}, false
}

func (s *Shell) ListDir(path string) ([]string, error) {
	abs := s.resolvePath(path)
	f, err := s.fs.Open(abs)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.Readdirnames(-1)
}

// LoadMemshrc sources /.memshrc from the virtual filesystem if it exists.
// Errors are non-fatal — a missing file is silently ignored.
func (s *Shell) LoadMemshrc(ctx context.Context) error {
	data, err := afero.ReadFile(s.fs, "/.memshrc")
	if err != nil {
		return nil
	}
	return s.Run(ctx, string(data))
}

func (s *Shell) RegisteredPlugins() []string {
	names := make([]string, 0, len(s.plugins))
	for name := range s.plugins {
		names = append(names, name)
	}
	return names
}

func (s *Shell) Run(ctx context.Context, script string) error {
	file, err := syntax.NewParser().Parse(strings.NewReader(script), "")
	if err != nil {
		return err
	}
	err = s.runner.Run(ctx, file)
	s.cwd = s.virtualDir(s.runner.Dir)
	return err
}

// virtualDir maps a runner directory to the virtual cwd. When the virtual
// start directory does not exist on the host, the runner is started in a
// host temp dir (mvdan.cc/sh requires a real one); that dir stands for the
// virtual start directory and must never be reported or used as a path.
func (s *Shell) virtualDir(dir string) string {
	if dir == "" {
		return s.cwd
	}
	if dir == s.realCwd && s.startCwd != "" {
		return s.startCwd
	}
	return dir
}

func (s *Shell) readDirHandler(ctx context.Context, path string) ([]fs.DirEntry, error) {
	f, err := s.fs.Open(s.handlerPath(ctx, path))
	if err != nil {
		return nil, err
	}
	defer f.Close()

	infos, err := f.Readdir(-1)
	if err != nil {
		return nil, err
	}

	entries := make([]fs.DirEntry, len(infos))
	for i, info := range infos {
		entries[i] = fs.FileInfoToDirEntry(info)
	}
	return entries, nil
}

func (s *Shell) statHandler(ctx context.Context, name string, _ bool) (fs.FileInfo, error) {
	return s.fs.Stat(s.handlerPath(ctx, name))
}

func (s *Shell) accessHandler(ctx context.Context, path string, mode interp.AccessMode) error {
	info, err := s.fs.Stat(s.handlerPath(ctx, path))
	if err != nil {
		return err
	}

	m := info.Mode()
	if mode&interp.AccessExec != 0 && m&0o111 == 0 {
		return &os.PathError{Op: "access", Path: path, Err: fmt.Errorf("file is not executable")}
	}
	if mode&interp.AccessWrite != 0 && m&0o222 == 0 {
		return &os.PathError{Op: "access", Path: path, Err: fmt.Errorf("file is not writable")}
	}
	if mode&interp.AccessRead != 0 && m&0o444 == 0 {
		return &os.PathError{Op: "access", Path: path, Err: fmt.Errorf("file is not readable")}
	}
	return nil
}

// commandName is the name a command reports errors under: args[0] without a
// directory or the internal plugin-call prefix.
func commandName(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return filepath.Base(strings.TrimPrefix(args[0], pluginCallPrefix))
}

// hasCommandPrefix reports whether msg already names the command, as in
// "sed: ..." or "go run: ...".
func hasCommandPrefix(msg, name string) bool {
	rest, ok := strings.CutPrefix(msg, name)
	return ok && (strings.HasPrefix(rest, ":") || strings.HasPrefix(rest, " "))
}
