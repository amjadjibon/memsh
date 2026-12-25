# Shell runtime

This directory tracks the runtime sources from `mvdan.cc/sh/v3` at the version
in the root Go module. The upstream BSD license is in `LICENSE`. The parser
and pattern matcher still come directly from the module. The interpreter
and expander share private Go types for expansion limits, errors and sparse
arrays, so they are refreshed together.

The upstream interpreter resolves process IDs before consulting its environment.
It also ignores errors writing builtin output. The local changes are in
`memsh.patch` and `interp/memsh.go`. They resolve virtual IDs where variables
are read and handle output failures before the shell evaluates command status.
This keeps source files, alias bodies, indirect variable references and
dynamically parsed strings on the same execution path.

Native plugins keep upstream handler I/O, environment and exit status types.
To delegate to an interpreter builtin, call `plugins.ShellCtx(ctx).Builtin(ctx, args)`.
Upstream's handler method depends on a private pointer to its own runner.

## Updating

1. Update `mvdan.cc/sh/v3` in the root module.
2. Run `bash internal/sh/sync.sh` from the repository root. The script copies
   non-test sources from Go's module cache, adjusts internal imports, and
   applies the patch in a temporary directory. It reuses the upstream
   `ValueKind` type and omits the redundant generated stringer.
3. Review upstream changes and resolve patch conflicts. Check for files
   removed upstream, which the script leaves in the checkout for review.
   Keep local helpers in `interp/memsh.go` and update the patch when editing
   a copied file.
4. Run `bash internal/sh/sync.sh --check`, `go mod tidy`, `go test ./...`
   and `make lint`. CI compares the checked-in files against a fresh copy.

Once upstream supports virtual process IDs and builtin write failures, switch
back to the module interpreter and retain the regression tests.
