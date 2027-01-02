package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const cqHelp string = `dmb-gate quality (alias: codequality) — standalone polyglot complexity backpressure engine
Usage:
dmb-gate quality [scan] [--root DIR] [--files | --functions] [--metrics LIST] [--top N] [--all] [--include-tests] [--no-receipt] [--json] [PATHS...]
dmb-gate quality diff [--root DIR] [--base REF] [--staged] [--files a,b] [--include-tests] [--no-receipt] [--markdown] [--brief] [--json]
dmb-gate quality ack --root DIR --fn <file::name> --reason "<tradeoff>" [--base REF] [--staged] [--files a,b] [--json]
dmb-gate quality verdict [--root DIR] [--base REF] [--staged] [--files a,b] [--require-receipt] [--include-tests] [--json]
dmb-gate quality hook-check --root DIR --event <pre-ship|stop> [--base REF] [--staged] [--dirty] [--require-receipt] [--json]`

type CqOptions struct {
	Cmd            string
	Root           string
	Help           bool
	Files          bool
	Functions      bool
	Metrics        []string
	All            bool
	Top            int
	IncludeTests   bool
	NoReceipt      bool
	JSON           bool
	Paths          []string
	Base           *string
	Explicit       []string
	Staged         bool
	Brief          bool
	Selector       string
	Reason         string
	Event          string
	RequireReceipt bool
	Dirty          bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *CqOptions) SetDefaults() {
	v.Cmd = "scan"
	v.Root = "."
	v.Top = 10
}

func cqPick(raw string) ([]string, error) {
	valid := []string{"cognitive", "cyclomatic", "nesting", "npath", "exits", "lines", "params", "fan_out"}
	var selected []string
	var bad []string
	for _, part := range rt.Split(raw, ",") {
		key := rt.Replace(rt.AsciiLower(rt.Trim(part)), "-", "_")
		if key == "" {
			continue
		}
		if slices.Contains(valid, key) {
			selected = append(selected, key)
		} else {
			bad = append(bad, key)
		}
	}
	if len(bad) > 0 {
		errorsValue := strings.Join(bad, ", ")
		choices := strings.Join(valid, ", ")
		return nil, DbError{Message: "unknown metric(s): " + errorsValue + " (valid: " + choices + ")"}
	}
	if len(selected) == 0 {
		return cqDefaults(), nil
	}
	return selected, nil
}

// Keep presence separate from the value. An explicitly empty --reason, for
// example, is checked by the acknowledgement command after parsing.
type CqArguments struct {
	Metrics     string
	HasSelector bool
	HasReason   bool
	HasEvent    bool
}

func cqScanSwitch(opts *CqOptions, key string) bool {
	switch key {
	case "--files":
		opts.Files = true
	case "--functions":
		opts.Functions = true
	case "--all":
		opts.All = true
	case "--no-receipt":
		opts.NoReceipt = true
	default:
		return false
	}
	return true
}

func cqSwitch(opts *CqOptions, key string) bool {
	if key == "--json" {
		opts.JSON = true
		return true
	}
	if key == "--include-tests" && opts.Cmd != "hook-check" && opts.Cmd != "ack" {
		opts.IncludeTests = true
		return true
	}
	if opts.Cmd == "scan" {
		return cqScanSwitch(opts, key)
	}
	if key == "--staged" {
		opts.Staged = true
		return true
	}
	switch opts.Cmd {
	case "diff":
		switch key {
		case "--markdown":
		case "--brief":
			opts.Brief = true
		case "--no-receipt":
			opts.NoReceipt = true
		default:
			return false
		}
	case "verdict":
		switch key {
		case "--strict":
		case "--require-receipt":
			opts.RequireReceipt = true
		default:
			return false
		}
	case "hook-check":
		switch key {
		case "--require-receipt":
			opts.RequireReceipt = true
		case "--no-require-receipt":
			opts.RequireReceipt = false
		case "--dirty":
			opts.Dirty = true
		default:
			return false
		}
	default:
		return false
	}
	return true
}

func cqTakesValue(cmd, key string) bool {
	switch key {
	case "--root":
		return true
	case "--base":
		return cmd != "scan"
	case "--metrics", "--top":
		return cmd == "scan"
	case "--files":
		return cmd != "hook-check" && cmd != "scan"
	case "--fn", "--reason":
		return cmd == "ack"
	case "--event":
		return cmd == "hook-check"
	default:
		return false
	}
}

func cqApplyValue(opts *CqOptions, pending *CqArguments, key, value string) error {
	switch key {
	case "--root":
		opts.Root = value
	case "--base":
		opts.Base = new(value)
	case "--metrics":
		pending.Metrics = value
	case "--top":
		v, err := rt.ParseCount(value)
		if err != nil {
			return DbError{Message: "invalid --top value: " + value}
		}
		opts.Top = v
	case "--fn":
		opts.Selector = value
		pending.HasSelector = true
	case "--reason":
		opts.Reason = value
		pending.HasReason = true
	case "--event":
		opts.Event = value
		pending.HasEvent = true
	default:
		for _, part := range rt.Split(value, ",") {
			if rt.Trim(part) != "" {
				opts.Explicit = append(opts.Explicit, rt.Trim(part))
			}
		}
	}
	return nil
}

func cqValidateOptions(h *Host, opts *CqOptions, pending CqArguments) error {
	if opts.Files && opts.Functions {
		return DbError{Message: "--files and --functions are mutually exclusive"}
	}
	if opts.Cmd == "ack" {
		if !pending.HasSelector {
			return DbError{Message: "--fn is required"}
		}
		if !pending.HasReason {
			return DbError{Message: "--reason is required"}
		}
	}
	if opts.Cmd == "hook-check" {
		if !pending.HasEvent {
			return DbError{Message: "--event is required (pre-ship or stop)"}
		}
		if opts.Event != "pre-ship" && opts.Event != "stop" {
			return DbError{Message: "invalid --event " + jsonx.Encode(opts.Event) + " (expected pre-ship or stop)"}
		}
	}
	v, err := cqPick(pending.Metrics)
	if err != nil {
		return err
	}
	opts.Metrics = v
	resolved := wsReal(h, opts.Root)
	v2, _ := h.Fs.Exists(resolved)
	if !v2 {
		return DbError{Message: "root does not exist: " + resolved}
	}
	opts.Root = resolved
	return nil
}

func cqOptions(h *Host, args []string) (CqOptions, error) {
	opts := CqOptions{Cmd: "scan", Root: ".", Top: 10}
	pending := CqArguments{}
	first, _ := rt.At(args, 0)
	i := 0
	switch first {
	case "help":
		opts.Help = true
		return opts, nil
	case "scan", "diff", "ack", "verdict", "hook-check":
		opts.Cmd = first
		i = 1
	default:
	}
	opts.RequireReceipt = opts.Cmd == "hook-check"
	for i < len(args) {
		raw := args[i]
		i++
		parts := rt.SplitN(raw, "=", 2)
		key := parts[0]
		if key == "--help" || key == "-h" {
			opts.Help = true
			return opts, nil
		}
		if cqSwitch(&opts, key) {
			continue
		}
		if !cqTakesValue(opts.Cmd, key) {
			if opts.Cmd != "scan" {
				return CqOptions{}, DbError{Message: "unknown argument: " + key}
			}
			if strings.HasPrefix(key, "-") {
				return CqOptions{}, DbError{Message: "unknown flag: " + key}
			}
			opts.Paths = append(opts.Paths, raw)
			continue
		}
		var value string
		if len(parts) > 1 {
			value = parts[1]
		} else {
			next, ok2 := rt.At(args, i)
			if !ok2 {
				return CqOptions{}, DbError{Message: "missing value for " + key}
			}
			i++
			value = next
		}
		if err := cqApplyValue(&opts, &pending, key, value); err != nil {
			return CqOptions{}, err
		}
	}
	if err := cqValidateOptions(h, &opts, pending); err != nil {
		return CqOptions{}, err
	}
	return opts, nil
}

func cqCLI(h *Host, args []string) (byte, error) {
	v3, err := func() (byte, error) {
		opts, err := cqOptions(h, args)
		if err != nil {
			return 0, err
		}
		if opts.Help {
			if err := h.Stdio.Write([]byte(cqHelp + "\n")); err != nil {
				return 0, err
			}
			return 0, nil
		}
		if opts.Cmd == "ack" {
			v, err := cqAckCLI(h, opts)
			if err != nil {
				return 0, err
			}
			return v, nil
		}
		if opts.Cmd == "verdict" || opts.Cmd == "hook-check" {
			v2, err := cqGateCLI(h, opts)
			if err != nil {
				return 0, err
			}
			return v2, nil
		}
		if opts.Cmd == "diff" {
			delta, err := cqDiffText(h, opts)
			if err != nil {
				return 0, err
			}
			if err := h.Stdio.Write([]byte(delta + "\n")); err != nil {
				return 0, err
			}
			return 0, nil
		}
		report := cqScan(h, opts.Root, opts.Paths, opts.IncludeTests)
		if !opts.NoReceipt {
			cqScanReceipt(h, opts.Root, report, opts.Paths)
		}
		var text string
		if opts.JSON {
			text = prettyJSON(jsonx.Encode(report))
		} else if opts.Functions {
			text = cqFormatFunctions(report, opts.Metrics, opts.All, opts.Top)
		} else if opts.Files {
			text = cqFormatFiles(report, opts.All, opts.Top)
		} else {
			text = cqFormatOverview(report, opts.Metrics)
		}
		if err := h.Stdio.Write([]byte(text + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}()
	if err != nil {
		switch failure := err.(type) {
		case DbError:
			h.Stdio.Eprintln("error: " + failure.Message)
			v3 = 2
		default:
			return 0, err
		}
	}
	return v3, nil
}
