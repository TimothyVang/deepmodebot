package dmb

import (
	"math"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func chartPrepare(input jsonx.Value) (jsonx.Value, error) {
	checks, ok := input.Get("checks")
	if !ok {
		return jsonx.Value{}, UsageError{Message: "Missing statechart checks"}
	}
	sany := chartReadSany(boardDisplay(input, "xml", ""))
	name := boardDisplay(input, "module", "")
	spec := chartReadSpec(name, sany, checks)
	initial := chartInitialOnlyProperties(sany, spec)
	v2 := rt.Tuple2[string, jsonx.Value]{A: "spec", B: spec}
	v, err := jsonx.Parse(jsonx.Encode(initial))
	if err != nil {
		v = jsonx.Value{}
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, rt.Tuple2[string, jsonx.Value]{A: "initialOnly", B: v}, rt.Tuple2[string, jsonx.Value]{A: "bound", B: cockpitStr(chartBoundRun(name))}}), nil
}

func chartRequest(op string, raw, label string) (jsonx.Value, error) {
	switch op {
	case "config":
		v, err := chartReadConfig(label, raw)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	case "checks":
		v, err := chartReadConfig(label, raw)
		if err != nil {
			return jsonx.Value{}, err
		}
		v2, err := chartReadChecks(label, v)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v2, nil
	case "dot":
		v3, err := chartParseDot(raw)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v3, nil
	case "value":
		v4, err := chartParseValue(raw)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v4, nil
	case "stop", "tail", "sany-errors":
		return chartDiagnostic(op, raw), nil
	case "plain":
		return cockpitStr(chartPlainText(chartMessages(raw))), nil
	case "verdict":
		return chartVerdict(chartMessages(raw)), nil
	case "trace", "counterexample":
		v5, err := chartTrace(chartMessages(raw), op == "counterexample")
		if err != nil {
			return jsonx.Value{}, err
		}
		return v5, nil
	case "marks":
		v6, err := chartReadMarks(chartMessages(raw), label)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v6, nil
	case "judge", "annotate", "walk", "render", "prepare", "cfg", "module":
		input, err := jsonx.Parse(raw)
		if err != nil {
			return jsonx.Value{}, UsageError{Message: "Expected JSON on stdin for " + op}
		}
		if op == "judge" {
			v7, err := chartJudge(input)
			if err != nil {
				return jsonx.Value{}, err
			}
			return v7, nil
		}
		if op == "annotate" {
			v8, err := chartAnnotate(input)
			if err != nil {
				return jsonx.Value{}, err
			}
			return v8, nil
		}
		if op == "walk" {
			v9, err := chartWalk(input)
			if err != nil {
				return jsonx.Value{}, err
			}
			return v9, nil
		}
		if op == "render" {
			v10, err := chartRenderResult(input)
			if err != nil {
				return jsonx.Value{}, err
			}
			return v10, nil
		}
		if op == "prepare" {
			v11, err := chartPrepare(input)
			if err != nil {
				return jsonx.Value{}, err
			}
			return v11, nil
		}
		if op == "module" {
			return cockpitStr(chartRun(input, label)), nil
		}
		sections, ok := input.Get("sections")
		if !ok {
			return jsonx.Value{}, UsageError{Message: "Missing statechart sections"}
		}
		return cockpitStr(chartConfigText(sections, cockpitStrings(input, "extra"))), nil
	default:
		return jsonx.Value{}, UsageError{Message: "Unknown statechart operation: " + op}
	}
}

func chartDriverPlan(h *Host, args []string) (string, error) {
	file, config, out, view, err := chartCheckArgs(args)
	if err != nil {
		return "", err
	}
	v, _ := h.Fs.Exists(config)
	if !v {
		return "", UsageError{Message: "Cannot find the TLC config " + config + ". Pass --config FILE."}
	}
	// The script driver accepts an existing empty directory reached through a link.
	v2, err := h.Fs.Resolve(out)
	if err != nil {
		v2 = out
	}
	resolved := stripWinNamespace(v2)
	if rt.Try(h.Fs.ReadLink(out)).Err == nil {
		v3, _ := h.Fs.Exists(resolved)
		if !v3 {
			return "", UsageError{Message: out + " cannot be the output folder. It is a broken link. Pass --out with a new folder."}
		}
	}
	v4, err := chartDestination(h, resolved)
	if err != nil {
		return "", err
	}
	dest := stripWinNamespace(v4)
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "file", B: cockpitStr(file)}, rt.Tuple2[string, jsonx.Value]{A: "config", B: cockpitStr(config)}, rt.Tuple2[string, jsonx.Value]{A: "out", B: cockpitStr(out)}, rt.Tuple2[string, jsonx.Value]{A: "dest", B: cockpitStr(dest)}, rt.Tuple2[string, jsonx.Value]{A: "view", B: cockpitStr(view)}}).Encode(), nil
}

func chartExecute(h *Host, args []string) (string, byte, error) {
	if args[0] == "driver-args" {
		v, err := chartDriverPlan(h, args)
		if err != nil {
			return "", 0, err
		}
		return v, 0, nil
	}
	file, config, out, path, err := chartCheckArgs(args)
	if err != nil {
		return "", 0, err
	}
	var view jsonx.Value
	if path == "" {
		view = jsonx.Value{}
	} else {
		v, err := chartLoadView(h, path)
		if err != nil {
			return "", 0, err
		}
		view = v
	}
	var dest string
	if out == "" {
		dest = ""
	} else {
		v2, err := chartDestination(h, out)
		if err != nil {
			return "", 0, err
		}
		dest = v2
	}
	result, err := chartCheckModel(h, file, config)
	if err != nil {
		return "", 0, err
	}
	var exit byte
	if boardRenderScore(result, "exit") == 1 {
		exit = 1
	} else {
		exit = 0
	}
	if args[0] == "check" {
		return result.Encode(), exit, nil
	}
	report, err := chartFiles(result, view)
	if err != nil {
		return "", 0, err
	}
	if dest == "" {
		return report.Encode(), exit, nil
	}
	files, _ := report.Get("files")
	if err := chartPublish(h, dest, files); err != nil {
		return "", 0, err
	}
	var display string
	if args[0] == "report" {
		display = dest
	} else {
		display = out
	}
	return boardDisplay(files, "report.md", "") + "\n\nWrote " + display, exit, nil
}

func chartCLI(h *Host, args []string) (byte, error) {
	op, ok := rt.At(args, 0)
	if !ok {
		op = "--help"
	}
	if ciIn([]string{"help", "-h", "--help"}, op) {
		if err := h.Stdio.Write([]byte(`Usage: dmb statechart SPEC.tla [--config FILE] [--view FILE.json] [--out NEW_DIR]   Write to SPEC-chart by default
       dmb statechart check SPEC.tla [--config FILE]    Check with TLC and emit JSON
       dmb statechart report SPEC.tla [--config FILE] [--view FILE.json] [--out NEW_DIR]   Write files or emit JSON
       dmb statechart publish NEW_DIR < checked-view.json   Stage checked results and callback labels
       dmb statechart <operation> [label] < input
  config, checks [file]    Read a TLC configuration
  prepare, cfg, module     Generate model-checking inputs from JSON
  judge, annotate, walk, render   Analyze states and produce reports from JSON
  dot, value               Decode a graph or TLA+ value
  stop, tail, sany-errors  Format checker errors
  plain, verdict, trace, counterexample, marks [tag]    Decode TLC tool output
`)); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if ciIn([]string{"check", "report", "driver-args"}, op) || strings.HasSuffix(op, ".tla") || strings.HasPrefix(op, "--") {
		text, exit, err := chartExecute(h, args)
		if err != nil {
			failure := err.(UsageError)
			h.Stdio.Eprintln(failure.Message)
			return 2, nil
		}
		if err := h.Stdio.Write([]byte(text + "\n")); err != nil {
			return 0, err
		}
		return exit, nil
	}
	if op == "publish" && (len(args) != 2 || args[1] == "") {
		h.Stdio.Eprintln("Usage: dmb statechart publish NEW_DIR < checked-view.json")
		return 2, nil
	}
	if len(args) > 2 {
		h.Stdio.Eprintln("Too many statechart arguments")
		return 2, nil
	}
	bytesValue, err := h.Stdio.ReadAll(math.MaxInt)
	if err != nil {
		return 0, err
	}
	raw, err := rt.Text(bytesValue)
	if err != nil {
		h.Stdio.Eprintln("Expected UTF-8 input")
		return 2, nil
	}
	if op == "publish" {
		status, err := chartPublishChecked(h, args[1], raw)
		if err != nil {
			failure := err.(UsageError)
			h.Stdio.Eprintln(failure.Message)
			return 2, nil
		}
		if err := h.Stdio.Write([]byte(status + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	v, ok2 := rt.At(args, 1)
	if !ok2 {
		v = "SPEC.cfg"
	}
	output, err := chartRequest(op, raw, v)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln(failure.Message)
		return 2, nil
	}
	if err := h.Stdio.Write([]byte(output.Encode() + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
