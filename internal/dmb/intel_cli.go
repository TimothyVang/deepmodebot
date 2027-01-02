package dmb

import (
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type IntelArgs struct {
	Task  string
	Root  string
	Depth int
	Limit int
	JSON  bool
}

func intelArgs(options WsOpts) (IntelArgs, error) {
	positional := options.Positionals
	depth := options.Depth
	limit := options.MaxBytes
	json := options.AsJSON
	task, ok := rt.At(positional, 0)
	if !ok {
		return IntelArgs{}, DbError{Message: "intel requires <task> [path]"}
	}
	if len(positional) > 2 {
		return IntelArgs{}, DbError{Message: "intel accepts <task> [path]"}
	}
	if rt.Trim(task) == "" {
		return IntelArgs{}, DbError{Message: "intel requires a nonempty task"}
	}
	if limit == 0 || limit > 65536 {
		return IntelArgs{}, DbError{Message: "intel --max-bytes must be 1..65536"}
	}
	if depth > 16 {
		return IntelArgs{}, DbError{Message: "intel --depth must be 0..16"}
	}
	v, ok2 := rt.At(positional, 1)
	if !ok2 {
		v = "."
	}
	return IntelArgs{Task: task, Root: v, Depth: depth, Limit: limit, JSON: json}, nil
}

func intelCLI(h *Host, args WsOpts) (byte, error) {
	opts, err := intelArgs(args)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("workspace-map: " + failure.Message)
		return 1, nil
	}
	result, err := buildIntel(h, opts.Root, opts.Task, opts.Limit, opts.Depth)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.Invalid {
			h.Stdio.Eprintln("workspace-map: intel requires a git repository")
			return 1, nil
		}
		if failure2, ok2 := err.(sys.IoError); ok2 {
			return 0, sys.IoError{Kind: failure2.Kind, Path: failure2.Path}
		}
	}
	if opts.JSON {
		raw := jsonx.Encode(result)
		v, err := jsonx.Pretty(raw)
		if err != nil {
			v = raw
		}
		if err := h.Stdio.Write([]byte(v + "\n")); err != nil {
			return 0, err
		}
	} else if err := h.Stdio.Write([]byte("Predicted risk: " + strconv.Itoa(result.RiskScore) + " / 100; reasoning effort: " + result.ReasoningEffort + "\n" + result.Context + "Coverage: " + jsonx.Encode(result.Coverage) + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
