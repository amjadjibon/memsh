package native

import (
	"bufio"
	"context"
	"io"

	"github.com/amjadjibon/memsh/pkg/shell/plugins"
)

type HeadPlugin struct{}

func (HeadPlugin) Name() string        { return "head" }
func (HeadPlugin) Description() string { return "print the first lines or bytes of files" }
func (HeadPlugin) Usage() string {
	return "head [-qv] [-n [-]N] [-c [-]N] [file...]"
}
func (HeadPlugin) Run(ctx context.Context, args []string) error {
	return runHeadTail(ctx, "head", '-', args, emitHead)
}

var _ plugins.PluginInfo = HeadPlugin{}

// emitHead prints the first count lines or bytes, or with a leading "-" all
// but the last count.
func emitHead(r io.Reader, w io.Writer, spec *headTailSpec) error {
	switch {
	case spec.bytes && spec.signed:
		data, err := io.ReadAll(r)
		if err != nil {
			return err
		}
		_, err = w.Write(data[:max(0, int64(len(data))-spec.count)])
		return err
	case spec.bytes:
		_, err := io.CopyN(w, r, spec.count)
		if err == io.EOF {
			return nil
		}
		return err
	case spec.signed:
		return headAllButLines(r, w, spec.count)
	}
	return headLines(r, w, spec.count)
}

// headAllButLines prints every line except the last n, holding back only n.
func headAllButLines(r io.Reader, w io.Writer, n int64) error {
	br := bufio.NewReader(r)
	var held []string
	for {
		line, err := br.ReadString('\n')
		if line != "" {
			held = append(held, line)
			if int64(len(held)) > n {
				if _, werr := io.WriteString(w, held[0]); werr != nil {
					return werr
				}
				held = held[1:]
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
