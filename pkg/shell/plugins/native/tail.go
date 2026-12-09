package native

import (
	"bufio"
	"context"
	"io"

	"github.com/amjadjibon/memsh/pkg/shell/plugins"
)

type TailPlugin struct{}

func (TailPlugin) Name() string        { return "tail" }
func (TailPlugin) Description() string { return "print the last lines or bytes of files" }
func (TailPlugin) Usage() string {
	return "tail [-qv] [-n [+]N] [-c [+]N] [file...]"
}
func (TailPlugin) Run(ctx context.Context, args []string) error {
	return runHeadTail(ctx, "tail", '+', args, emitTail)
}

var _ plugins.PluginInfo = TailPlugin{}

// emitTail prints the last count lines or bytes, or with a leading "+"
// everything from the count'th one on.
func emitTail(r io.Reader, w io.Writer, spec *headTailSpec) error {
	skip := max(spec.count-1, 0) // +0 and +1 both start at the beginning
	switch {
	case spec.bytes && spec.signed:
		if _, err := io.CopyN(io.Discard, r, skip); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		_, err := io.Copy(w, r)
		return err
	case spec.bytes:
		data, err := io.ReadAll(r)
		if err != nil {
			return err
		}
		_, err = w.Write(data[max(0, int64(len(data))-spec.count):])
		return err
	case spec.signed:
		br := bufio.NewReader(r)
		for ; skip > 0; skip-- {
			if _, err := br.ReadString('\n'); err != nil {
				if err == io.EOF {
					return nil
				}
				return err
			}
		}
		_, err := io.Copy(w, br)
		return err
	}
	return tailLines(r, w, spec.count)
}
