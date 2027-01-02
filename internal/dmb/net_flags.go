package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func netValue(args []string, name string, values, switches []string, i *int, opts *rt.Map[string, string]) error {
	errorValue := "flag needs an argument: --" + name
	next, ok := rt.At(args, *i)
	if !ok {
		return UsageError{Message: errorValue}
	}
	if next == "-h" {
		return UsageError{Message: errorValue}
	}
	if strings.HasPrefix(next, "--") {
		key := rt.Split(next[2:len(next)], "=")[0]
		if key == "help" || slices.Contains(values, key) || slices.Contains(switches, key) {
			return UsageError{Message: errorValue}
		}
	}
	opts.Insert(name, next)
	*i++
	return nil
}

func netFlags(args []string, values, switches []string) (rt.Map[string, string], error) {
	var opts rt.Map[string, string]
	i := 0
	for i < len(args) {
		arg := args[i]
		i++
		if arg == "--" {
			break
		}
		if arg == "-h" || arg == "-help" || arg == "--help" {
			opts.Insert("help", "true")
			continue
		}
		if !strings.HasPrefix(arg, "-") {
			return rt.Map[string, string]{}, UsageError{Message: "unexpected positional argument: " + jsonx.Encode(arg)}
		}
		var start int
		if strings.HasPrefix(arg, "--") {
			start = 2
		} else {
			start = 1
		}
		parts := rt.SplitN(arg[start:len(arg)], "=", 2)
		name := parts[0]
		if slices.Contains(switches, name) {
			raw, ok := rt.At(parts, 1)
			if !ok {
				raw = "true"
			}
			var value string
			subject := rt.AsciiLower(raw)
			switch subject {
			case "1", "true", "t":
				value = "true"
			case "0", "false", "f":
				value = "false"
			default:
				return rt.Map[string, string]{}, UsageError{Message: "invalid boolean value " + jsonx.Encode(raw) + " for flag --" + name}
			}
			opts.Insert(name, value)
		} else if slices.Contains(values, name) {
			if len(parts) > 1 {
				opts.Insert(name, parts[1])
				continue
			}
			if err := netValue(args, name, values, switches, &i, &opts); err != nil {
				return rt.Map[string, string]{}, err
			}
		} else {
			return rt.Map[string, string]{}, UsageError{Message: "flag provided but not defined: --" + name}
		}
	}
	return opts, nil
}
