package dmb

import (
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type ChartHistory struct {
	Runs    []jsonx.Value
	Outputs []string
	Plan    jsonx.Value
	Stop    jsonx.Value
	Exit    int
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *ChartHistory) SetDefaults() {
	v.Plan = jsonx.Value{}
	v.Stop = jsonx.Value{}
}

func chartSave(h *Host, path, text string) error {
	if err := h.Fs.WriteText(path, text); err != nil {
		return UsageError{Message: "Cannot write " + path}
	}
	return nil
}

func chartOutputText(result ChartOutput) string {
	return result.Stdout + result.Stderr
}

func chartProblem(result ChartOutput, op string) string {
	if !(result.Error == "") {
		return result.Error
	}
	return rt.Or(chartDiagnostic(op, chartOutputText(result)).AsString(), "")
}

func chartSany(h *Host, ctx ChartJava, file string, checks jsonx.Value) (jsonx.Value, error) {
	path := wsAbsolute(h, file)
	flags := []string{"-XX:TieredStopAtLevel=1"}
	xml, err := chartJava(h, ctx, "sany", "tla2sany.xml.XMLExporter", []string{"-o", "-I", ctx.Folder, path}, flags)
	if err != nil {
		return jsonx.Value{}, err
	}
	if !rt.Equal(xml.Status.AsInt64(), new(int64(0))) {
		message := chartProblem(xml, "tail")
		if xml.Error == "" {
			errorsValue, err := chartJava(h, ctx, "sany-errors", "tla2sany.SANY", []string{path}, flags)
			if err != nil {
				return jsonx.Value{}, err
			}
			diagnostic := chartDiagnostic("sany-errors", chartOutputText(errorsValue))
			message = rt.Or(diagnostic.AsString(), message)
		}
		return jsonx.Value{}, UsageError{Message: "SANY could not read " + file + " (exit " + xml.Status.Encode() + "):\n" + message}
	}
	leaf := structureLeaf(wsDisplay(path))
	name := leaf[:len(leaf)-4]
	input := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "module", B: cockpitStr(name)}, rt.Tuple2[string, jsonx.Value]{A: "checks", B: checks}, rt.Tuple2[string, jsonx.Value]{A: "xml", B: cockpitStr(xml.Stdout)}})
	prepared, err := chartPrepare(input)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, _ := prepared.Get("spec")
	spec := tourPut(v, "folder", cockpitStr(ctx.Folder))
	if err := chartSave(h, nativeJoin(ctx.Dir, "ChartBound.tla"), boardDisplay(prepared, "bound", "")); err != nil {
		return jsonx.Value{}, err
	}
	return tourPut(prepared, "spec", spec), nil
}

func chartTlc(h *Host, ctx ChartJava, spec jsonx.Value, name string, next jsonx.Value, draw bool) (ChartOutput, error) {
	args := []string{"-tool", "-workers", "1", "-fp", "0", "-lncheck", "final"}
	if !mcpBool(next, "deadlock") {
		args = append(args, "-deadlock")
	}
	var extra []string
	if draw {
		extra = []string{"INVARIANT ChartMark", "CONSTRAINT ChartBudget"}
	} else {
		extra = cockpitStrings(next, "extra")
	}
	config := nativeJoin(ctx.Dir, name+".cfg")
	v, _ := spec.Get("written")
	if err := chartSave(h, config, chartConfigText(v, extra)); err != nil {
		return ChartOutput{}, err
	}
	args = append(args, "-metadir")
	args = append(args, nativeJoin(ctx.Dir, "meta-"+name))
	args = append(args, "-config")
	args = append(args, config)
	if draw {
		args = append(args, "-dump")
		args = append(args, "dot,actionlabels")
		args = append(args, nativeJoin(ctx.Dir, "graph"))
		args = append(args, "ChartRun")
	} else if mcpBool(next, "bounded") {
		args = append(args, "ChartBound")
	} else {
		args = append(args, boardDisplay(spec, "module", ""))
	}
	v2, err := chartJava(h, ctx, name, "tlc2.TLC", args, []string{})
	if err != nil {
		return ChartOutput{}, err
	}
	return v2, nil
}

func chartFailed(file string, result ChartOutput) UsageError {
	return UsageError{Message: "TLC could not check " + file + " (exit " + result.Status.Encode() + "):\n" + chartProblem(result, "stop")}
}

func chartHistory(h *Host, ctx ChartJava, file string, spec jsonx.Value, all []jsonx.Value) (ChartHistory, error) {
	history := ChartHistory{Plan: jsonx.Value{}, Stop: jsonx.Value{}}
	request := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "all", B: tourRows(all)}})
	plan, err := chartJudge(request)
	if err != nil {
		return ChartHistory{}, err
	}
	for plan.Lookup("next") != nil {
		next, _ := plan.Get("next")
		result, err := chartTlc(h, ctx, spec, "verdict-"+strconv.Itoa(len(history.Runs)+1), next, false)
		if err != nil {
			return ChartHistory{}, err
		}
		output := chartOutputText(result)
		verdict := chartVerdict(chartMessages(output))
		history.Runs = append(history.Runs, tourPut(verdict, "status", result.Status))
		history.Outputs = append(history.Outputs, output)
		v, err := chartJudge(tourPut(request, "runs", tourRows(history.Runs)))
		if err != nil {
			return ChartHistory{}, err
		}
		plan = v
		if mcpBool(plan, "unmatched") {
			return ChartHistory{}, UsageError{Message: "TLC exited " + result.Status.Encode() + " on " + file + ", but its output names no rule that broke:\n" + chartProblem(result, "tail")}
		}
		if len(history.Runs) == 1 && !rt.Equal(result.Status.AsInt64(), new(int64(0))) {
			if mcpBool(plan, "stopped") {
				return ChartHistory{}, chartFailed(file, result)
			}
			history.Exit = 1
		}
		if mcpBool(plan, "stopped") {
			history.Stop = cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "status", B: result.Status}, rt.Tuple2[string, jsonx.Value]{A: "message", B: cockpitStr(chartProblem(result, "stop"))}})
		}
	}
	history.Plan = plan
	return history, nil
}

func chartDotOutput(h *Host, path string) (string, error) {
	// DOT can be streamed from a pipe. Read until EOF without assuming a file size.
	fd, err := h.Fs.Open(path, sys.OpenRead)
	if err != nil {
		return "", err
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	data := []byte(nil)
	for {
		v, err := h.Fs.ReadSomeMax(fd, &data, 65536)
		if err != nil {
			return "", err
		}
		if v == 0 {
			break
		}
	}
	return rt.Lossy(data), nil
}

func chartDrawRun(h *Host, ctx ChartJava, file string, spec jsonx.Value) (jsonx.Value, jsonx.Value, jsonx.Value, error) {
	random, err := h.Random.Bytes(16)
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, UsageError{Message: "Cannot create chart tag"}
	}
	tag := "chart-" + hex.EncodeToString(random)
	if err := chartSave(h, nativeJoin(ctx.Dir, "ChartRun.tla"), chartRun(spec, tag)); err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, err
	}
	result, err := chartTlc(h, ctx, spec, "ChartRun", jsonx.Value{}, true)
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, err
	}
	dot := nativeJoin(ctx.Dir, "graph.dot")
	verdict := chartVerdict(chartMessages(chartOutputText(result)))
	if boardRenderScore(verdict, "distinct") > 500 {
		if !fileExists(h, dot) {
			return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, chartFailed(file, result)
		}
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, nil
	}
	raw, err := chartDotOutput(h, dot)
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, chartFailed(file, result)
	}
	graph, err := chartParseDot(raw)
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, err
	}
	marks, err := chartReadMarks(chartMessages(result.Stdout), tag)
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, err
	}
	var drawing jsonx.Value
	if rt.Equal(result.Status.AsInt64(), new(int64(0))) {
		drawing = jsonx.Value{}
	} else {
		drawing = cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "status", B: result.Status}})
	}
	return graph, marks, drawing, nil
}

func chartCheckModel(h *Host, file, config string) (jsonx.Value, error) {
	text, err := h.Fs.ReadText(config)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "Cannot find the TLC config " + config + ". Pass --config FILE."}
	}
	v, err := chartReadConfig(config, text)
	if err != nil {
		return jsonx.Value{}, err
	}
	checks, err := chartReadChecks(config, v)
	if err != nil {
		return jsonx.Value{}, err
	}
	if !fileExists(h, file) {
		return jsonx.Value{}, UsageError{Message: "Cannot find the TLA+ specification " + file + "."}
	}
	found2 := h.Env.Var("TMPDIR")
	if found2 == nil {
		found := h.Env.Var("TEMP")
		if found == nil {
			found = new(rt.Or(h.Env.Var("TMP"), "/tmp"))
		}
		found2 = new(*found)
	}
	base := *found2
	v3 := wsAbsolute(h, base)
	v2, err := installNonce(h)
	if err != nil {
		return jsonx.Value{}, err
	}
	dir := nativeJoin(v3, "statechart-"+v2)
	if err := h.Fs.CreateDirMode(dir, 448); err != nil {
		return jsonx.Value{}, UsageError{Message: "Cannot create " + dir}
	}
	defer func() {
		_ = h.Fs.RemoveTree(dir)
	}()
	folder := wsAbsolute(h, nativeJoin(wsAbsolute(h, file), ".."))
	ctx, err := chartToolchain(h, dir, folder)
	if err != nil {
		return jsonx.Value{}, err
	}
	prepared, err := chartSany(h, ctx, file, checks)
	if err != nil {
		return jsonx.Value{}, err
	}
	spec, _ := prepared.Get("spec")
	all := chartAllRules(spec)
	history, err := chartHistory(h, ctx, file, spec, all)
	if err != nil {
		return jsonx.Value{}, err
	}
	states, _ := history.Plan.Get("states")
	var graph jsonx.Value
	var marks jsonx.Value
	var drawing jsonx.Value
	if boardRenderScore(states, "distinct") <= 500 {
		v4, v5, v6, err := chartDrawRun(h, ctx, file, spec)
		if err != nil {
			return jsonx.Value{}, err
		}
		graph, marks, drawing = v4, v5, v6
	} else {
		graph, marks, drawing = jsonx.Value{}, jsonx.Value{}, jsonx.Value{}
	}
	v4, err := chartCheckedResult(prepared, all, history.Plan, history.Outputs, graph, marks, drawing, history.Stop, history.Exit)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v4, nil
}

func chartUsage(op string) UsageError {
	if op == "driver-args" {
		return UsageError{Message: `Usage: statechart SPEC.tla [--config FILE] [--view FILE] [--out DIR]

Checks SPEC.tla with TLC and draws its state graph as Mermaid. Above 500 states, the chart
draws only the paths to the rules that break, and with no rule broken there is no chart.mmd.
  --config FILE  TLC config. Default: SPEC.cfg beside the spec.
  --view FILE    A JSON view or a module that exports state(vars) and, if you want, step(action, from, to),
                 group(vars), colors, and title. state() returns a string for a flat chart, an
                 array for parent states, or an object for regions. Default: each state's values.
                 colors gives each group blue, orange, purple, yellow, teal, tan, or pink.
  --out DIR      Where to write report.md, chart.mmd, tlc.out, and tlc-RULE.out for each
                 property that breaks and each rule that breaks off the chart. The folder must
                 be new or empty. Default: SPEC-chart.
Exit code: TLC's own on the config as written: 0 when every rule holds, 1 when a rule breaks,
and 2 when TLC stops with an error, a signal kills the check, or the command cannot run. 130 or
143 when SIGINT or SIGTERM stops the check. Only exits 0 and 1 write output.`}
	}
	return UsageError{Message: "Usage: dmb statechart [check|report] SPEC.tla [--config FILE] [--view FILE.json] [--out NEW_DIR] (view and out require a report)"}
}

func chartOption(args []string, index int, op string, usage UsageError) (string, string, int, error) {
	token := args[index-1]
	after := index
	key := rt.Split(token, "=")[0]
	if !ciIn([]string{"--config", "--view", "--out"}, key) {
		return "", "", 0, UsageError{Message: "Unknown option '" + key + "'\n\n" + usage.Message}
	}
	if op == "check" && key != "--config" {
		return "", "", 0, usage
	}
	var value string
	if len(key) < len(token) {
		value = token[len(key)+1 : len(token)]
	} else {
		next, ok := rt.At(args, index)
		if !ok {
			return "", "", 0, usage
		}
		if strings.HasPrefix(next, "--") {
			return "", "", 0, usage
		}
		after++
		value = next
	}
	if value == "" || op != "driver-args" && key == "--view" && !strings.HasSuffix(value, ".json") {
		return "", "", 0, usage
	}
	return key, value, after, nil
}

func chartCheckArgs(args []string) (string, string, string, string, error) {
	op, _ := rt.At(args, 0)
	direct := !ciIn([]string{"check", "report", "driver-args"}, op)
	usage := chartUsage(op)
	file := ""
	var options rt.Map[string, string]
	positional := false
	var i int
	if direct {
		i = 0
	} else {
		i = 1
	}
	for i < len(args) {
		token := args[i]
		i++
		if !positional && token == "--" {
			positional = true
			continue
		}
		if positional || !strings.HasPrefix(token, "-") {
			if !(file == "") || !strings.HasSuffix(token, ".tla") {
				return "", "", "", "", UsageError{Message: "Give one SPEC.tla.\n\n" + usage.Message}
			}
			file = token
			continue
		}
		key, value, next, err := chartOption(args, i, op, usage)
		if err != nil {
			return "", "", "", "", err
		}
		if op != "driver-args" && options.Lookup(key) != nil {
			return "", "", "", "", usage
		}
		i = next
		options.Insert(key, value)
	}
	if file == "" {
		return "", "", "", "", usage
	}
	config, _ := options.Get("--config")
	dest, _ := options.Get("--out")
	view, _ := options.Get("--view")
	if config == "" {
		config = file[:len(file)-4] + ".cfg"
	}
	if (direct || op == "driver-args") && dest == "" {
		dest = file[:len(file)-4] + "-chart"
	}
	return file, config, dest, view, nil
}
