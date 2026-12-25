package shell

import (
	"github.com/amjadjibon/memsh/internal/sh/expand"
	"github.com/amjadjibon/memsh/internal/sh/interp"
)

// Keep the original read-only names available to scripts that use them.
// The interpreter resolves $$ and PPID directly, without rewriting source.
var pidVars = map[string]expand.Variable{
	"MEMSH_PID":  {Set: true, ReadOnly: true, Kind: expand.String, Str: interp.VirtualPID},
	"MEMSH_PPID": {Set: true, ReadOnly: true, Kind: expand.String, Str: interp.VirtualPPID},
}
