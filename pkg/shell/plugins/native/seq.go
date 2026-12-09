package native

import (
	"bufio"
	"context"
	"fmt"
	"math/big"
	"strconv"
	"strings"

	"github.com/amjadjibon/memsh/pkg/shell/plugins"
	"mvdan.cc/sh/v3/interp"
)

type SeqPlugin struct{}

func (SeqPlugin) Name() string        { return "seq" }
func (SeqPlugin) Description() string { return "print a sequence of numbers" }
func (SeqPlugin) Usage() string {
	return "seq [-w] [-s SEP] [-f FORMAT] [FIRST [INCREMENT]] LAST"
}
func (SeqPlugin) Run(ctx context.Context, args []string) error { return runSeq(ctx, args) }

var _ plugins.PluginInfo = SeqPlugin{}

// isSeqNumber reports whether a looks like a number rather than an option,
// so "seq -1 1" works.
func isSeqNumber(a string) bool {
	_, err := strconv.ParseFloat(a, 64)
	return err == nil
}

func runSeq(ctx context.Context, args []string) error {
	hc := interp.HandlerCtx(ctx)

	sep, format, equalWidth := "\n", "", false
	var operands []string
	for i := 1; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			operands = append(operands, args[i+1:]...)
			break
		}
		if len(a) < 2 || a[0] != '-' || isSeqNumber(a) {
			operands = append(operands, a)
			continue
		}
		if strings.HasPrefix(a, "--") {
			name, val, hasVal := strings.Cut(a[2:], "=")
			switch name {
			case "equal-width":
				equalWidth = true
				continue
			case "separator", "format":
				if !hasVal {
					if i+1 >= len(args) {
						return fmt.Errorf("seq: option '--%s' requires an argument", name)
					}
					i++
					val = args[i]
				}
				if name == "separator" {
					sep = val
				} else {
					format = val
				}
				continue
			}
			return fmt.Errorf("seq: unrecognized option '%s'", a)
		}
		for j := 1; j < len(a); j++ {
			switch c := a[j]; c {
			case 'w':
				equalWidth = true
			case 's', 'f':
				v := a[j+1:]
				if v == "" {
					if i+1 >= len(args) {
						return fmt.Errorf("seq: option requires an argument -- '%c'", c)
					}
					i++
					v = args[i]
				}
				if c == 's' {
					sep = v
				} else {
					format = v
				}
				j = len(a)
			default:
				return fmt.Errorf("seq: invalid option -- '%c'", c)
			}
		}
	}
	if format != "" && equalWidth {
		return fmt.Errorf("seq: format string may not be specified when printing equal width strings")
	}

	var first, step, last string
	switch len(operands) {
	case 0:
		return fmt.Errorf("seq: missing operand")
	case 1:
		first, step, last = "1", "1", operands[0]
	case 2:
		first, step, last = operands[0], "1", operands[1]
	case 3:
		first, step, last = operands[0], operands[1], operands[2]
	default:
		return fmt.Errorf("seq: extra operand '%s'", operands[3])
	}
	nums := make([]*big.Rat, 3)
	for i, s := range []string{first, step, last} {
		r, ok := new(big.Rat).SetString(s)
		if !ok || strings.ContainsAny(s, "/") {
			return fmt.Errorf("seq: invalid floating point argument: '%s'", s)
		}
		nums[i] = r
	}
	if nums[1].Sign() == 0 {
		return fmt.Errorf("seq: invalid Zero increment value: '%s'", step)
	}

	// Decimal places shown: the most among FIRST and INCREMENT (and LAST
	// for -w), as GNU seq does.
	prec := max(decimalPlaces(first), decimalPlaces(step))
	if equalWidth {
		prec = max(prec, decimalPlaces(last))
	}
	render := func(v *big.Rat) string {
		if format != "" {
			f, _ := v.Float64()
			return fmt.Sprintf(format, f)
		}
		return v.FloatString(prec)
	}
	width := 0
	if equalWidth {
		width = max(len(render(nums[0])), len(render(nums[2])))
	}

	out := bufio.NewWriter(hc.Stdout)
	defer out.Flush()
	cur := new(big.Rat).Set(nums[0])
	up := nums[1].Sign() > 0
	for n := 0; ; n++ {
		if c := cur.Cmp(nums[2]); up && c > 0 || !up && c < 0 {
			break
		}
		if n%4096 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if n > 0 {
			out.WriteString(sep)
		}
		s := render(cur)
		if pad := width - len(s); pad > 0 {
			if strings.HasPrefix(s, "-") {
				s = "-" + strings.Repeat("0", pad) + s[1:]
			} else {
				s = strings.Repeat("0", pad) + s
			}
		}
		out.WriteString(s)
		cur.Add(cur, nums[1])
	}
	if cur.Cmp(nums[0]) != 0 {
		out.WriteByte('\n')
	}
	return nil
}

// decimalPlaces counts the digits after the decimal point in a number as
// written; exponent notation is taken as having none.
func decimalPlaces(s string) int {
	if strings.ContainsAny(s, "eE") {
		return 0
	}
	if _, frac, ok := strings.Cut(s, "."); ok {
		return len(frac)
	}
	return 0
}
