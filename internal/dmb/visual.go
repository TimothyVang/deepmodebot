package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const visualSchema string = "deepmodebot.ui-gate-receipt.v1"

const visualMissing string = "No real browser DOM probe metrics provided. Pass `--metrics-json <file>` captured from a live browser probe (1440x900 desktop, 390x844 mobile, prefers-reduced-motion: reduce) or Chrome CDP session; visual-gate refuses to emit `ok: true` from fabricated dummy metrics."

type VisualOptions struct {
	Target  string
	Mode    string
	Dir     string
	Wait    int
	Verify  string
	Metrics string
	Skip    bool
	JSON    bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *VisualOptions) SetDefaults() {
	v.Mode = "persuade"
	v.Dir = ".scratch/ui-gate"
	v.Wait = 1200
}

func visualOptions(args []string) VisualOptions {
	opts := VisualOptions{Mode: "persuade", Dir: ".scratch/ui-gate", Wait: 1200}
	i := 0
	for i < len(args) {
		key := args[i]
		i++
		switch key {
		case "--mode":
			opts.Mode = args[i]
			i++
		case "--out-dir":
			opts.Dir = args[i]
			i++
		case "--wait-ms":
			v, err := rt.ParseCount(args[i])
			if err != nil {
				v = 1200
			}
			opts.Wait = v
			i++
		case "--metrics-json":
			opts.Metrics = args[i]
			i++
		case "--verify-receipt":
			opts.Verify = args[i]
			i++
		case "--no-screenshots":
			opts.Skip = true
		case "--json":
			opts.JSON = true
		default:
			opts.Target = key
		}
	}
	return opts
}

func visualRemote(target string) bool {
	return strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://")
}

func visualScreenshotsValid(h *Host, v jsonx.Value) bool {
	if !v.IsObject() {
		return false
	}
	keys := v.Keys()
	values := v.Items()
	if v.Lookup("desktop_top") == nil || v.Lookup("mobile_top") == nil {
		return false
	}
	for i := range len(keys) {
		found := values[i].AsString()
		if found == nil {
			return false
		}
		path := *found
		if rt.Trim(path) == "" || !motionRegular(h, path) {
			return false
		}
	}
	return true
}

func visualFindingsValid(v jsonx.Value) bool {
	if !v.IsList() {
		return false
	}
	items := v.Items()
	for i := range len(items) {
		if ciIn([]string{"P0", "P1"}, boardDisplay(items[i], "severity", "")) {
			return false
		}
	}
	return true
}

type VisualCheck struct {
	OK            bool        `json:"ok,required"`
	SchemaOK      bool        `json:"schema_ok,required"`
	ProbeOK       bool        `json:"probe_ok,required"`
	FindingsOK    bool        `json:"findings_ok,required"`
	ScreenshotsOK bool        `json:"screenshots_ok,required"`
	FreshOK       bool        `json:"fresh_ok,required"`
	Receipt       jsonx.Value `json:"receipt,required"`
}

func visualVerify(h *Host, opts VisualOptions) byte {
	text, err := h.Fs.ReadText(opts.Verify)
	if err != nil {
		h.Stdio.Eprintln("visual-gate error: cannot read receipt " + opts.Verify)
		return 2
	}
	v, err := jsonx.Parse(text)
	if err != nil {
		h.Stdio.Eprintln("visual-gate error: invalid receipt JSON " + opts.Verify)
		return 2
	}
	schema := boardDisplay(v, "schema", "") == visualSchema
	probe := ciIn([]string{"metrics-json", "chrome-cdp"}, boardDisplay(v, "probe_source", "")) && rt.Try(visualValidate(v)).Err == nil
	v2, _ := v.Get("findings")
	findings := visualFindingsValid(v2)
	v3, _ := v.Get("screenshots")
	shots := visualScreenshotsValid(h, v3)
	var target string
	if opts.Target == "" {
		target = rt.Trim(boardDisplay(v, "target", ""))
	} else {
		target = opts.Target
	}
	fresh := visualRemote(target)
	if !fresh && !(target == "") {
		_, hash := visualLocalFileHashes(h, target)
		v4, _ := v.Get("source_sha256")
		fresh = rt.Equal(v4.AsString(), new(hash))
	}
	v5, _ := v.Get("ok")
	ok5 := rt.Equal(v5.AsBool(), new(true)) && schema && probe && findings && shots && fresh
	if opts.JSON {
		result := VisualCheck{OK: ok5, SchemaOK: schema, ProbeOK: probe, FindingsOK: findings, ScreenshotsOK: shots, FreshOK: fresh, Receipt: v}
		rulesPrint(h, prettyJSON(jsonx.Encode(result)))
	} else {
		var state string
		if ok5 {
			state = "PASS"
		} else {
			state = "FAIL"
		}
		rulesPrint(h, "visual-gate verify ["+state+"]: schema_ok="+strconv.FormatBool(schema)+" probe_ok="+strconv.FormatBool(probe)+" findings_ok="+strconv.FormatBool(findings)+" screenshots_ok="+strconv.FormatBool(shots)+" fresh_ok="+strconv.FormatBool(fresh))
	}
	if ok5 {
		return 0
	}
	return 1
}

func visualReceiptPath(dir string) string {
	var sep string
	if strings.HasSuffix(dir, "/") || strings.HasSuffix(dir, "\\") {
		sep = ""
	} else if sys.Target() == sys.Windows {
		sep = "\\"
	} else {
		sep = "/"
	}
	return dir + sep + "ui-gate-receipt.json"
}

func visualPayload(h *Host, opts VisualOptions, hashes rt.Map[string, string], digest string, probe *VisualProbe, result VisualResult) string {
	fields := []string{"\"schema\":" + jsonx.Encode(visualSchema), "\"timestamp_utc\":" + jsonx.Encode(cqIso(h)), "\"target\":" + jsonx.Encode(opts.Target), "\"mode\":" + jsonx.Encode(opts.Mode), "\"source_sha256\":" + jsonx.Encode(digest), "\"file_hashes\":" + jsonx.Encode(hashes), "\"ok\":" + strconv.FormatBool(result.OK), "\"findings\":" + visualFindingsJSON(result.Findings).Encode(), "\"counts\":" + jsonx.Encode(result.Counts), "\"receipt_path\":" + jsonx.Encode(visualReceiptPath(opts.Dir))}
	if probe != nil {
		fields = append(fields, `"probe_source":"metrics-json"`)
		fields = append(fields, "\"desktop\":"+probe.Desktop.Encode())
		fields = append(fields, "\"mobile\":"+probe.Mobile.Encode())
		fields = append(fields, "\"reduced_motion\":"+probe.Reduced.Encode())
		fields = append(fields, "\"console_errors\":"+jsonx.Encode(probe.ConsoleErrors))
		fields = append(fields, "\"page_errors\":"+jsonx.Encode(probe.PageErrors))
		fields = append(fields, "\"invisible_focus_stops\":"+strconv.Itoa(probe.InvisibleFocusStops))
		fields = append(fields, "\"screenshots\":"+jsonx.Encode(probe.Screenshots))
	} else {
		fields = append(fields, `"probe_source":"none"`)
		fields = append(fields, "\"screenshots\":{}")
	}
	raw := "{" + strings.Join(fields, ",") + "}"
	v, err := jsonx.Parse(raw)
	if err != nil {
		v = jsonx.Value{}
	}
	return prettyJSON(orderedJSON(v))
}

func visualNoMetrics() VisualResult {
	var counts rt.Map[string, int]
	counts.Insert("P0", 1)
	counts.Insert("P1", 0)
	counts.Insert("P2", 0)
	evidence, err := jsonx.Parse("{\"required_flag\":\"--metrics-json <file>\",\"fix\":\"Run a live browser DOM probe (Chrome CDP / Playwright / browser relay) to collect real desktop, mobile, and reduced-motion metrics and pass `--metrics-json <file>`.\"}")
	if err != nil {
		evidence = jsonx.Value{}
	}
	finding := VisualFinding{Severity: "P0", Rule: "visual-gate-no-live-metrics", Message: visualMissing, Evidence: new(evidence)}
	return VisualResult{OK: false, Counts: counts, Findings: []VisualFinding{finding}}
}

func visualReadProbe(h *Host, opts VisualOptions) *VisualProbe {
	raw, err := h.Fs.ReadText(opts.Metrics)
	if err != nil {
		switch failure := err.(type) {
		case rt.Malformed:
			h.Stdio.Eprintln("visual-gate error: cannot read --metrics-json " + opts.Metrics + ": stream did not contain valid UTF-8")
			return nil
		case sys.IoError:
			h.Stdio.Eprintln("visual-gate error: cannot read --metrics-json " + opts.Metrics + ": " + gateMapError(failure.Kind))
			return nil
		default:
			panic("unreachable")
		}
	}
	var value jsonx.Value
	subject := rt.Try(jsonx.Parse(raw))
	if subject.Err == nil {
		value = subject.Value
	} else {
		bad := subject.Err.(jsonx.Bad)
		h.Stdio.Eprintln("visual-gate error: invalid JSON in --metrics-json " + opts.Metrics + ": " + seoJSONError(raw, bad))
		return nil
	}
	probe, err := visualValidate(value)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("visual-gate [FAIL]: " + failure.Message)
		return nil
	}
	return new(probe)
}

func visualCLI(h *Host, args []string) (byte, error) {
	usage := "[URL_OR_PATH] [--mode MODE] [--out-dir DIR] [--wait-ms MS] [--metrics-json FILE] [--verify-receipt FILE] [--no-screenshots] [--json]"
	v, err := gateUsage(h, "visual-gate", args, usage, []string{"--no-screenshots", "--json"}, []string{"--mode", "--out-dir", "--wait-ms", "--metrics-json", "--verify-receipt"})
	if err != nil {
		return 0, err
	}
	if v != nil {
		return *v, nil
	}
	opts := visualOptions(args)
	if !(opts.Verify == "") {
		return visualVerify(h, opts), nil
	}
	if opts.Target == "" {
		h.Stdio.Eprintln("visual-gate error: target URL or local HTML path is required")
		return 2, nil
	}
	var target string
	target = visualTarget(h, opts, target)
	var hashes rt.Map[string, string]
	var digest string
	if visualRemote(target) {
		hashes, digest = rt.Map[string, string]{}, ""
	} else {
		v3, _ := h.Fs.Exists(target)
		if !v3 {
			h.Stdio.Eprintln("visual-gate error: target does not exist: " + target)
			return 2, nil
		}
		hashes, digest = visualLocalFileHashes(h, target)
	}
	_ = h.Fs.MakeDirAll(opts.Dir)
	path := visualReceiptPath(opts.Dir)
	if opts.Metrics == "" {
		body := visualPayload(h, opts, hashes, digest, nil, visualNoMetrics())
		_ = h.Fs.WriteAtomic(path, []byte(body))
		if opts.JSON {
			rulesPrint(h, body)
		} else {
			h.Stdio.Eprintln("visual-gate [FAIL] (" + opts.Mode + "): " + visualMissing)
			rulesPrint(h, "  receipt: "+path)
		}
		return 1, nil
	}
	found := visualReadProbe(h, opts)
	if found == nil {
		return 1, nil
	}
	if found.Screenshots.Len() == 0 && !opts.Skip {
		v4, err := visualCapture(h, target, opts.Dir, opts.Wait)
		if err != nil {
			failure := err.(sys.IoError)
			h.Stdio.Eprintln("visual-gate error: " + gateMapError(failure.Kind))
			return 2, nil
		}
		found.Screenshots = v4
	}
	result := visualEvaluate(*found, opts.Mode)
	body2 := visualPayload(h, opts, hashes, digest, new(*found), result)
	if err := h.Fs.WriteAtomic(path, []byte(body2)); err != nil {
		failure := err.(sys.IoError)
		h.Stdio.Eprintln("visual-gate error: failed to write receipt " + path + ": " + gateMapError(failure.Kind))
		return 1, nil
	}
	if opts.JSON {
		rulesPrint(h, body2)
	} else {
		var state string
		if result.OK {
			state = "PASS"
		} else {
			state = "FAIL"
		}
		v6 := "] ("
		v5, _ := result.Counts.Get("P0")
		v8 := strconv.Itoa(v5)
		v7, _ := result.Counts.Get("P1")
		v10 := strconv.Itoa(v7)
		v9, _ := result.Counts.Get("P2")
		rulesPrint(h, "visual-gate ["+state+v6+opts.Mode+"): P0:"+v8+" P1:"+v10+" P2:"+strconv.Itoa(v9))
		for _, row := range result.Findings {
			rulesPrint(h, "  ["+row.Severity+"] "+row.Rule+": "+row.Message)
		}
		rulesPrint(h, "  receipt: "+path)
	}
	if result.OK {
		return 0, nil
	}
	return 1, nil
}

func visualTarget(h *Host, opts VisualOptions, target string) string {
	if visualRemote(opts.Target) {
		target = opts.Target
	} else {
		v2, err := realPath(h, opts.Target)
		if err != nil {
			v2 = opts.Target
		}
		target = v2
	}
	return target
}
