package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type E2eOptions struct {
	Source         *string
	Output         *string
	Browser        string
	Skills         *string
	Votes          *string
	Seconds        int
	CommandSeconds int
	MaxFrames      int
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *E2eOptions) SetDefaults() {
	v.Browser = "agent-browser"
	v.Seconds = 300
	v.CommandSeconds = 30
	v.MaxFrames = 12
}

func e2eOptions(cmd string, args []string) (E2eOptions, error) {
	opts := E2eOptions{Browser: "agent-browser", Seconds: 300, CommandSeconds: 30, MaxFrames: 12}
	var flags []string
	switch cmd {
	case "design":
		flags = []string{"--bundle", "--out", "--json"}
	case "review":
		flags = []string{"--output", "--votes-dir", "--model", "--minutes", "--max-cost", "--json"}
	default:
		flags = []string{"--output", "--browser", "--browser-skills-dir", "--seconds", "--command-seconds", "--max-frames"}
	}
	i := 0
	for i < len(args) {
		key := args[i]
		i++
		if !slices.Contains(flags, key) {
			if cmd != "design" && !strings.HasPrefix(key, "--") && opts.Source == nil {
				opts.Source = new(key)
				continue
			}
			return E2eOptions{}, DbError{Message: "e2e " + cmd + ": unknown arg " + simDebug(key)}
		}
		if key == "--json" {
			continue
		}
		value, ok := rt.At(args, i)
		if !ok {
			return E2eOptions{}, DbError{Message: "missing value for " + key}
		}
		i++
		switch key {
		case "--bundle":
			opts.Source = new(value)
		case "--output", "--out":
			opts.Output = new(value)
		case "--browser":
			opts.Browser = value
		case "--browser-skills-dir":
			opts.Skills = new(value)
		case "--votes-dir":
			opts.Votes = new(value)
		case "--seconds", "--command-seconds", "--max-frames":
			n, err := rt.ParseCount(value)
			if err != nil {
				return E2eOptions{}, DbError{Message: "invalid " + key}
			}
			if key == "--seconds" {
				opts.Seconds = n
			} else if key == "--command-seconds" {
				opts.CommandSeconds = n
			} else {
				opts.MaxFrames = n
			}
		default:
		}
	}
	if opts.Source == nil || opts.Output == nil {
		var message string
		switch cmd {
		case "design":
			message = "e2e design requires --bundle and --out"
		case "review":
			message = "e2e review requires <bundle> and --output <dir>"
		default:
			message = "e2e record/replay requires <source> and --output <dir>"
		}
		return E2eOptions{}, DbError{Message: message}
	}
	return opts, nil
}

func e2eEvidence(h *Host, args []string) (byte, error) {
	sub, ok := rt.At(args, 0)
	if !ok {
		h.Stdio.Eprintln("usage: e2e evidence <verify|validate-scenario> <PATH> [--require-success]")
		return 2, nil
	}
	if sub == "validate-scenario" {
		path, ok2 := rt.At(args, 1)
		if !ok2 {
			h.Stdio.Eprintln("e2e evidence validate-scenario requires a JSON path")
			return 2, nil
		}
		v, err := e2eRead(h, path)
		if err != nil {
			failure := err.(DbError)
			h.Stdio.Eprintln("scenario invalid: " + failure.Message)
			return 1, nil
		}
		if err := e2eValidate(v); err != nil {
			failure := err.(DbError)
			h.Stdio.Eprintln("scenario invalid: " + failure.Message)
			return 1, nil
		}
		if err := h.Stdio.Write([]byte("{\"ok\": true}\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if sub != "verify" {
		h.Stdio.Eprintln("e2e evidence: unknown subcommand " + simDebug(sub))
		return 2, nil
	}
	var path2 string
	end := len(args)
	found := false
	for i := 1; i < end; i++ {
		if !strings.HasPrefix(args[i], "--") {
			path2 = args[i]
			found = true
			break
		}
	}
	if !found {
		h.Stdio.Eprintln("e2e evidence verify requires a bundle path")
		return 2, nil
	}
	manifest, digest, err := e2eLoad(h, path2, slices.Contains(args, "--require-success"))
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("evidence verify failed: " + failure.Message)
		return 1, nil
	}
	v3 := rt.Tuple2[string, jsonx.Value]{A: "bundle_sha256", B: cockpitStr(digest)}
	v2, err := jsonx.Parse("true")
	if err != nil {
		v2 = jsonx.Value{}
	}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "ok", B: v2}
	v4, _ := manifest.Get("state")
	result := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v3, v5, rt.Tuple2[string, jsonx.Value]{A: "state", B: v4}})
	if err := h.Stdio.Write([]byte(prettyJSON(orderedJSON(result)) + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}

func e2eCLI(h *Host, args []string) (byte, error) {
	help := "e2e <design|evidence|record|replay|rehearsal|review>"
	cmd, ok := rt.At(args, 0)
	if !ok {
		h.Stdio.Eprintln("usage: " + help + " ...")
		return 2, nil
	}
	rest := slices.Clone(args[1:len(args)])
	switch cmd {
	case "-h", "--help", "help":
		if err := h.Stdio.Write([]byte(help + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	case "evidence":
		v, err := e2eEvidence(h, rest)
		if err != nil {
			return 0, err
		}
		return v, nil
	case "rehearsal":
		v2, err := e2eRehearsalCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v2, nil
	case "design", "review", "record", "replay":
	default:
		h.Stdio.Eprintln("e2e: unknown subcommand " + simDebug(cmd))
		return 2, nil
	}
	var v3 string
	if cmd == "replay" {
		v3 = "record"
	} else {
		v3 = cmd
	}
	opts, err := e2eOptions(v3, rest)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln(failure.Message)
		return 2, nil
	}
	source := rt.Or(opts.Source, "")
	out := rt.Or(opts.Output, "")
	if cmd == "design" {
		report, err := e2eDesign(h, source, out)
		if err != nil {
			failure := err.(DbError)
			h.Stdio.Eprintln("design export failed: " + failure.Message)
			return 2, nil
		}
		v5 := rt.Tuple2[string, jsonx.Value]{A: "output", B: cockpitStr(out)}
		v4, _ := report.Get("source_bundle_sha256")
		v7 := rt.Tuple2[string, jsonx.Value]{A: "source_bundle_sha256", B: v4}
		v6, _ := report.Get("kind")
		result := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v5, v7, rt.Tuple2[string, jsonx.Value]{A: "kind", B: v6}})
		if err := h.Stdio.Write([]byte(orderedJSON(result) + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if cmd == "review" {
		report2, err := e2eReview(h, source, out, opts.Votes)
		if err != nil {
			failure := err.(DbError)
			h.Stdio.Eprintln("visual review: " + failure.Message)
			return 2, nil
		}
		v8, _ := report2.Get("state")
		v10 := rt.Tuple2[string, jsonx.Value]{A: "state", B: v8}
		v9, _ := report2.Get("accepted")
		result2 := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v10, rt.Tuple2[string, jsonx.Value]{A: "accepted", B: v9}, rt.Tuple2[string, jsonx.Value]{A: "report", B: cockpitStr(nativeJoin(out, "review.json"))}})
		if err := h.Stdio.Write([]byte(orderedJSON(result2) + "\n")); err != nil {
			return 0, err
		}
		if mcpBool(report2, "accepted") {
			return 0, nil
		}
		return 2, nil
	}
	reason, err := e2eRecord(h, opts, cmd == "replay")
	if err != nil {
		switch failure := err.(type) {
		case DbError:
			reason = failure.Message
		}
	}
	h.Stdio.Eprintln(reason)
	return 1, nil
}
