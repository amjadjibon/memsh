// Package plugins defines the Plugin interface and shell context helpers shared
// by the shell runtime and all native plugin implementations.
package plugins

import (
	"context"
	"errors"
	"net"

	"github.com/spf13/afero"
)

// ErrCommandNotFound is wrapped by the error for a command name that matches
// no builtin, plugin or (when allowed) host command.
var ErrCommandNotFound = errors.New("command not found")

// Plugin is the interface for registering native Go commands with memsh.
//
// Example — a minimal "hello" command:
//
//	type HelloPlugin struct{}
//
//	func (HelloPlugin) Name() string { return "hello" }
//	func (HelloPlugin) Run(ctx context.Context, args []string) error {
//	    hc := interp.HandlerCtx(ctx)          // per-invocation I/O (works in pipes)
//	    sc := plugins.ShellCtx(ctx)            // virtual FS + cwd
//	    fmt.Fprintln(hc.Stdout, "Hello!")
//	    return nil
//	}
//
//	sh, _ := shell.New(shell.WithPlugin(HelloPlugin{}))
type Plugin interface {
	// Name returns the command name used to invoke the plugin (e.g. "jq").
	Name() string
	// Run executes the command. Use interp.HandlerCtx(ctx) for per-invocation
	// stdin/stdout/stderr, and plugins.ShellCtx(ctx) for virtual FS access.
	Run(ctx context.Context, args []string) error
}

// PluginInfo optionally extends Plugin with metadata shown by `plugin list`.
type PluginInfo interface {
	Plugin
	// Description returns a one-line summary shown in `plugin list`.
	Description() string
	// Usage returns a usage string, e.g. "base64 [-d] [data...]".
	Usage() string
}

// CommandInfo describes a registered command for help/which style introspection.
type CommandInfo struct {
	Kind        string
	Description string
	Usage       string
}

// ShellContext provides access to shell-level state inside a Plugin.Run call.
// Retrieve it with ShellCtx(ctx).
type ShellContext struct {
	// FS is the virtual in-memory filesystem (afero.MemMapFs by default).
	FS afero.Fs
	// Cwd is the shell's current working directory.
	Cwd string
	// Env looks up a shell environment variable by key.
	Env func(key string) string
	// EnvAll returns a copy of the current shell environment.
	EnvAll func() map[string]string
	// SetEnv updates a shell environment variable.
	SetEnv func(key, value string)
	// ResolvePath converts a possibly-relative path to an absolute virtual path.
	ResolvePath func(path string) string
	// SetCwd changes the shell's working directory.
	SetCwd func(path string) error
	// Run executes a script in the current shell.
	Run func(ctx context.Context, script string) error
	// Exec executes a command argv through the shell command resolver. It
	// returns the command's own error unreported (wrapping ErrCommandNotFound
	// when nothing is named args[0]), so the caller decides how to report it.
	Exec func(ctx context.Context, args []string) error
	// Builtin invokes a shell-language builtin on the current interpreter.
	// Pass the command name as args[0], and return the result from Run.
	Builtin func(ctx context.Context, args []string) error
	// Exit requests shell termination.
	Exit func() error
	// AliasLookup resolves a shell alias by name.
	AliasLookup func(name string) (string, bool)
	// CommandInfo returns metadata for a known command.
	CommandInfo func(name string) (CommandInfo, bool)
	// CommandNames returns the known command names.
	CommandNames func() []string
	// SourceFile sources a path or URL in the current shell context.
	SourceFile func(ctx context.Context, path string) error
	// NetworkDialContext provides policy-enforced outbound dialing for plugins.
	NetworkDialContext func(ctx context.Context, network, address string) (net.Conn, error)
	// AllowHostListen permits plugins to bind real host ports (e.g. nc -l).
	// Default false — required for sandbox isolation in server mode.
	AllowHostListen bool
}

type ctxKey struct{}

// ShellCtx extracts the ShellContext injected by the shell's exec handler.
// Returns a zero ShellContext if called outside a shell invocation.
func ShellCtx(ctx context.Context) ShellContext {
	v, _ := ctx.Value(ctxKey{}).(ShellContext)
	return v
}

// WithShellContext returns a new context carrying sc.
// This is called by the shell's exec handler and is not typically needed
// by plugin authors.
func WithShellContext(ctx context.Context, sc ShellContext) context.Context {
	return context.WithValue(ctx, ctxKey{}, sc)
}
