package native

import (
	"fmt"
	"os"
	"path"
	"strings"

	"github.com/amjadjibon/memsh/pkg/shell/internal/vpath"
	"github.com/amjadjibon/memsh/pkg/shell/plugins"
)

type transferPaths struct {
	from, to       string
	source, target os.FileInfo
}

// Resolve both operands before cp or mv can truncate or rename anything.
// If dst names a directory, check the actual target inside it too. A
// missing "new/" is valid only for a directory source.
func resolveTransfer(sc plugins.ShellContext, src, dst string, multiple bool) (transferPaths, error) {
	var p transferPaths
	var err error
	p.from, p.source, err = vpath.Resolve(sc.FS, sc.Cwd, src, vpath.Existing)
	if err != nil {
		return p, fmt.Errorf("cannot stat '%s': %s", src, fsErrText(err))
	}
	mode := vpath.CreateFile
	if p.source.IsDir() {
		mode = vpath.CreateDir
	}
	p.to, p.target, err = vpath.Resolve(sc.FS, sc.Cwd, dst, mode)
	if err != nil {
		return p, fmt.Errorf("cannot access '%s': %s", dst, fsErrText(err))
	}
	if p.target != nil && p.target.IsDir() {
		base := path.Base(p.from)
		if path.Base(src) == "." {
			base = "."
		}
		p.to, p.target, err = vpath.Resolve(sc.FS, p.to, base, mode)
		if err != nil {
			return p, fmt.Errorf("cannot access '%s': %s", path.Join(dst, base), fsErrText(err))
		}
	} else if multiple {
		return p, fmt.Errorf("target '%s' is not a directory", dst)
	}
	if p.from == p.to {
		return p, fmt.Errorf("'%s' and '%s' are the same file", src, dst)
	}
	if p.source.IsDir() && (p.from == "/" || strings.HasPrefix(p.to, p.from+"/")) {
		return p, fmt.Errorf("cannot place '%s' inside itself", src)
	}
	return p, checkTargetType(src, p.to, p.source, p.target)
}

func checkTargetType(src, dst string, source, target os.FileInfo) error {
	if target == nil || source.IsDir() == target.IsDir() {
		return nil
	}
	if target.IsDir() {
		return fmt.Errorf("cannot overwrite directory '%s' with non-directory '%s'", dst, src)
	}
	return fmt.Errorf("cannot overwrite non-directory '%s' with directory '%s'", dst, src)
}
