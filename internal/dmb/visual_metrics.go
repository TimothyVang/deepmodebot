package dmb

import (
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type VisualFinding struct {
	Severity string       `json:"severity,required"`
	Rule     string       `json:"rule,required"`
	Message  string       `json:"message,required"`
	Evidence *jsonx.Value `json:"evidence"`
}

type VisualProbe struct {
	Desktop             jsonx.Value
	Mobile              jsonx.Value
	Reduced             jsonx.Value
	ConsoleErrors       []string
	PageErrors          []string
	InvisibleFocusStops int
	HoverProbe          *jsonx.Value
	Screenshots         rt.Map[string, string]
}

type VisualResult struct {
	OK       bool
	Counts   rt.Map[string, int]
	Findings []VisualFinding
}

func visualLocalFileHashes(h *Host, target string) (rt.Map[string, string], string) {
	single := fileExists(h, target)
	var files []string
	if single {
		v, err := rt.FileNameIn(rt.HostFlavor(), target)
		if err != nil {
			v = target
		}
		files = []string{v}
	} else {
		files = gateWalkFiles(h, target, uiExts)
	}
	var hashes rt.Map[string, string]
	var aggregate strings.Builder
	// Match the Rust walker order, even when it differs from sorting the
	// normalized display paths. The 200-file limit applies before reads.
	for i := range min(200, len(files)) {
		var digest string
		if single {
			digest = boardDigest(h, target)
		} else {
			digest = boardDigest(h, nativeJoin(target, files[i]))
		}
		if len(digest) != 64 {
			continue
		}
		rel := rt.Replace(files[i], "\\", "/")
		aggregate.WriteString(rel + ":" + digest + "\n")
		hashes.Insert(rel, digest)
	}
	return hashes, hex.EncodeToString(rt.SHA256([]byte(aggregate.String())))
}

func visualStrings(data jsonx.Value, key string) []string {
	var out []string
	v, _ := data.Get(key)
	if v.IsList() {
		items := v.Items()
		for i := range len(items) {
			if found := items[i].AsString(); found != nil {
				out = append(out, *found)
			}
		}
	}
	return out
}

func visualNumber(data jsonx.Value, key string) *float64 {
	v, _ := data.Get(key)
	return v.AsFloat()
}

func visualCount(data jsonx.Value, key string) int {
	v, _ := data.Get(key)
	return rt.Or(v.AsInt(), 0)
}

func visualValidate(probe jsonx.Value) (VisualProbe, error) {
	desktop, _ := probe.Get("desktop")
	mobile, _ := probe.Get("mobile")
	if !desktop.IsObject() {
		return VisualProbe{}, UsageError{Message: "metrics JSON missing `desktop` object"}
	}
	if !mobile.IsObject() {
		return VisualProbe{}, UsageError{Message: "metrics JSON missing `mobile` object"}
	}
	if visualNumber(desktop, "overflowX") == nil || visualNumber(desktop, "bodySizePx") == nil {
		return VisualProbe{}, UsageError{Message: "metrics JSON `desktop` object must include numeric `overflowX` and `bodySizePx` from a live browser probe"}
	}
	if visualNumber(mobile, "overflowX") == nil {
		return VisualProbe{}, UsageError{Message: "metrics JSON `mobile` object must include numeric `overflowX` from a live browser probe"}
	}
	reduced, ok3 := probe.Get("reduced_motion")
	if !ok3 {
		v, _ := probe.Get("reduced")
		reduced = v
	}
	if !reduced.IsObject() {
		v2, err := jsonx.Parse("{}")
		if err != nil {
			v2 = jsonx.Value{}
		}
		reduced = v2
	}
	hover, _ := probe.Get("hover_probe")
	var screenshots rt.Map[string, string]
	v3, _ := probe.Get("screenshots")
	if v3.IsObject() {
		keys := v3.Keys()
		values := v3.Items()
		for i := range len(keys) {
			if found := values[i].AsString(); found != nil {
				screenshots.Insert(keys[i], *found)
			}
		}
	}
	v5 := visualStrings(probe, "console_errors")
	v6 := visualStrings(probe, "page_errors")
	v7 := visualCount(probe, "invisible_focus_stops")
	var v4 *jsonx.Value
	if hover.IsObject() {
		v4 = new(hover)
	} else {
		v4 = nil
	}
	return VisualProbe{
		Desktop:             desktop,
		Mobile:              mobile,
		Reduced:             reduced,
		ConsoleErrors:       v5,
		PageErrors:          v6,
		InvisibleFocusStops: v7,
		HoverProbe:          v4,
		Screenshots:         screenshots,
	}, nil
}

// serde omits absent evidence, but preserves explicit null supplied by a probe.
func visualFindingsJSON(findings []VisualFinding) jsonx.Value {
	var rows []string
	for _, f := range findings {
		if f.Evidence != nil {
			rows = append(rows, jsonx.Encode(f))
		} else {
			rows = append(rows, "{\"severity\":"+jsonx.Encode(f.Severity)+",\"rule\":"+jsonx.Encode(f.Rule)+",\"message\":"+jsonx.Encode(f.Message)+"}")
		}
	}
	v, err := jsonx.Parse("[" + strings.Join(rows, ",") + "]")
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func visualAdd(out *[]VisualFinding, severity string, rule, message string, evidence *jsonx.Value) {
	*out = append(*out, VisualFinding{Severity: severity, Rule: rule, Message: message, Evidence: evidence})
}

func visualArray(data jsonx.Value, key string) *jsonx.Value {
	value, ok := data.Get(key)
	if !ok {
		return nil
	}
	if !value.IsList() || value.Len() == 0 {
		return nil
	}
	return new(value)
}

func visualViewport(name string, data jsonx.Value, out *[]VisualFinding) {
	overflow := rt.Or(visualNumber(data, "overflowX"), 0.0)
	if overflow > 1.0 {
		v, _ := data.Get("viewport")
		vp := rt.Or(v.AsString(), name)
		var pixels int64
		if overflow >= 9223372036854775808.0 {
			pixels = 9223372036854775807
		} else {
			pixels = int64(overflow)
		}
		v4 := "Horizontal overflow of " + strconv.FormatInt(pixels, 10) + "px at " + vp + "."
		v2, v3 := data.Get("overflowOffenders")
		visualAdd(out, "P0", name+"-horizontal-overflow", v4, rt.TryOK(v2, v3, rt.NotFound{}).Option())
	}
	if found := visualArray(data, "brokenImages"); found != nil {
		visualAdd(out, "P0", name+"-broken-images", strconv.Itoa(found.Len())+" broken image(s) failed to load.", new(*found))
	}
	if found2 := visualArray(data, "unlabeledControls"); found2 != nil {
		visualAdd(out, "P1", name+"-unlabeled-controls", strconv.Itoa(found2.Len())+" interactive control(s) lack accessible names.", new(*found2))
	}
	v, _ := data.Get("lowContrastSamples")
	if v.IsList() {
		items := v.Items()
		if len(items) > 0 {
			var first []jsonx.Value
			for i := range min(4, len(items)) {
				first = append(first, items[i])
			}
			evidence, err := jsonx.Parse(jsonx.Encode(first))
			if err != nil {
				evidence = jsonx.Value{}
			}
			visualAdd(out, "P1", name+"-low-contrast", strconv.Itoa(len(items))+" text sample(s) fail WCAG AA contrast.", new(evidence))
		}
	}
	if found3 := visualArray(data, "pureBlackSurfaces"); found3 != nil {
		visualAdd(out, "P1", name+"-pure-black-surface", "Large pure #000000 surface detected; use tinted dark OKLCH surfaces.", new(*found3))
	}
	if found4 := visualArray(data, "cursorNoneElements"); found4 != nil {
		visualAdd(out, "P1", name+"-cursor-none", "Native OS cursor hidden via `cursor: none`.", new(*found4))
	}
	if found5 := visualArray(data, "aiSlopCopyHits"); found5 != nil {
		visualAdd(out, "P1", name+"-ai-slop-copy", "Generic AI-slop buzzword copy rendered on page.", new(*found5))
	}
	transitions := visualCount(data, "transitionAllCount")
	if transitions > 0 {
		visualAdd(out, "P1", name+"-transition-all", strconv.Itoa(transitions)+" element(s) use `transition: all`.", nil)
	}
	depth := visualCount(data, "maxNestedBorderDepth")
	if depth >= 3 {
		visualAdd(out, "P1", name+"-border-soup", "Nested bordered container depth is "+strconv.Itoa(depth)+" (max 1–2).", nil)
	} else if depth == 2 {
		visualAdd(out, "P2", name+"-border-depth", "Nested bordered container depth is 2; prefer spacing or hairlines.", nil)
	}
	if found6 := visualArray(data, "cardGridSoup"); found6 != nil {
		visualAdd(out, "P2", name+"-symmetrical-card-grid-soup", "Symmetrical 3+ bordered icon+heading+paragraph SaaS card grid detected; use asymmetric or distinct layout families.", new(*found6))
	}
	v2, _ := data.Get("templatePillEyebrow")
	if rt.Equal(v2.AsBool(), new(true)) {
		visualAdd(out, "P2", name+"-template-pill-eyebrow", "Centered rounded pill eyebrow above H1 (generic SaaS template chrome).", nil)
	}
}

func visualMobile(data jsonx.Value, out *[]VisualFinding) {
	if found := visualArray(data, "tinyMobileTargets"); found != nil {
		visualAdd(out, "P1", "mobile-tiny-tap-targets", strconv.Itoa(found.Len())+" mobile tap target(s) smaller than 24px.", new(*found))
	} else if found2 := visualArray(data, "smallMobileTargets"); found2 != nil {
		visualAdd(out, "P2", "mobile-sub44-tap-targets", strconv.Itoa(found2.Len())+" mobile tap target(s) smaller than 44px.", new(*found2))
	}
	if found3 := visualArray(data, "smallText"); found3 != nil {
		visualAdd(out, "P2", "mobile-small-text", strconv.Itoa(found3.Len())+" text node(s) smaller than 12px on mobile.", new(*found3))
	}
}

func visualGenericFonts(data jsonx.Value) bool {
	generic := []string{"inter", "roboto", "arial", "helvetica", "helvetica neue", "sans-serif", "serif", "monospace", "system-ui", "-apple-system", "blinkmacsystemfont", "segoe ui", "times new roman", "times"}
	for _, font := range visualStrings(data, "loadedWebfonts") {
		if !(rt.Trim(font) == "") {
			return false
		}
	}
	used := false
	for _, font2 := range visualStrings(data, "fonts") {
		name := rt.AsciiLower(rt.Trim(font2))
		if name == "" {
			continue
		}
		if !slices.Contains(generic, name) {
			return false
		}
		used = true
	}
	return used
}

func visualTypography(data jsonx.Value, mode string, out *[]VisualFinding) {
	var minimum float64
	if mode == "persuade" {
		minimum = 3.0
	} else {
		minimum = 1.5
	}
	if rt.Or(visualNumber(data, "h1SizePx"), 0.0) <= 0.0 {
		visualAdd(out, "P1", "missing-visible-h1", "No visible `<h1>` found on desktop viewport.", nil)
	} else if found := visualNumber(data, "h1ToBodyRatio"); found != nil && *found < minimum {
		visualAdd(out, "P1", "timid-type-hierarchy", "Desktop h1/body ratio is "+rewardMetricText(*found)+"x (minimum "+rewardMetricText(minimum)+"x for "+mode+" mode).", nil)
	}
	if mode == "persuade" && visualGenericFonts(data) {
		fonts, _ := data.Get("fonts")
		loaded, _ := data.Get("loadedWebfonts")
		evidence, err := jsonx.Parse("{\"fonts\":" + fonts.Encode() + ",\"loadedWebfonts\":" + loaded.Encode() + "}")
		if err != nil {
			evidence = jsonx.Value{}
		}
		visualAdd(out, "P1", "generic-unloaded-typography", "Persuade page loaded 0 webfonts and fell back to generic/system/Inter fonts only.", new(evidence))
	}
}

func visualRuntime(probe VisualProbe, out *[]VisualFinding) {
	cls := rt.Or(visualNumber(probe.Desktop, "cls"), 0.0)
	if cls >= 0.1 {
		visualAdd(out, "P1", "high-cls", "Cumulative Layout Shift is "+rewardMetricText(cls)+" (must be < 0.05).", nil)
	} else if cls >= 0.05 {
		visualAdd(out, "P2", "elevated-cls", "Cumulative Layout Shift is "+rewardMetricText(cls)+" (target < 0.05).", nil)
	}
	if found := visualArray(probe.Desktop, "nonPassiveScrollListeners"); found != nil {
		visualAdd(out, "P1", "runtime-nonpassive-scroll", "Non-passive scroll/wheel/touchmove listener attached at runtime.", new(*found))
	}
	loaf := rt.Or(visualNumber(probe.Desktop, "loafMaxBlockingMs"), 0.0)
	if loaf > 150.0 {
		visualAdd(out, "P1", "long-animation-frame", "Long Animation Frame blocking duration reached "+rewardMetricText(loaf)+"ms (> 150ms).", nil)
	}
	hidden := visualCount(probe.Reduced, "hiddenTextCount")
	if hidden > 0 {
		v3 := strconv.Itoa(hidden) + " readable text node(s) remain hidden under prefers-reduced-motion: reduce."
		v, v2 := probe.Reduced.Get("hiddenText")
		visualAdd(out, "P1", "reduced-motion-hidden-text", v3, rt.TryOK(v, v2, rt.NotFound{}).Option())
	}
	if probe.InvisibleFocusStops > 0 {
		visualAdd(out, "P1", "invisible-keyboard-focus", strconv.Itoa(probe.InvisibleFocusStops)+" keyboard Tab stop(s) landed on hidden/0-size elements.", nil)
	}
	if probe.HoverProbe != nil {
		probed := visualCount(*probe.HoverProbe, "probed")
		if probed >= 2 && visualCount(*probe.HoverProbe, "responsive") == 0 {
			v6 := "0/" + strconv.Itoa(probed) + " primary interactive controls showed any visual hover change."
			v4, v5 := probe.HoverProbe.Get("targets")
			visualAdd(out, "P1", "desktop-dead-hover-targets", v6, rt.TryOK(v4, v5, rt.NotFound{}).Option())
		}
	}
}

func visualErrors(errorsValue []string) *jsonx.Value {
	sample := slices.Clone(errorsValue[0:min(4, len(errorsValue))])
	v, err := jsonx.Parse(jsonx.Encode(sample))
	if err != nil {
		v = jsonx.Value{}
	}
	return new(v)
}

func visualEvaluate(probe VisualProbe, mode string) VisualResult {
	var out []VisualFinding
	if !(len(probe.PageErrors) == 0) {
		visualAdd(&out, "P0", "runtime-page-errors", strconv.Itoa(len(probe.PageErrors))+" uncaught page error(s) in browser.", visualErrors(probe.PageErrors))
	}
	if !(len(probe.ConsoleErrors) == 0) {
		visualAdd(&out, "P1", "runtime-console-errors", strconv.Itoa(len(probe.ConsoleErrors))+" console error(s) in browser.", visualErrors(probe.ConsoleErrors))
	}
	visualViewport("desktop", probe.Desktop, &out)
	visualViewport("mobile", probe.Mobile, &out)
	visualMobile(probe.Mobile, &out)
	visualTypography(probe.Desktop, mode, &out)
	visualRuntime(probe, &out)
	var counts rt.Map[string, int]
	for _, severity := range []string{"P0", "P1", "P2"} {
		counts.Insert(severity, 0)
	}
	for _, item := range out {
		n, _ := counts.Get(item.Severity)
		counts.Insert(item.Severity, n+1)
	}
	v, _ := counts.Get("P0")
	ok3 := v == 0
	if ok3 {
		v2, _ := counts.Get("P1")
		ok3 = v2 == 0
	}
	ok4 := ok3
	return VisualResult{OK: ok4, Counts: counts, Findings: out}
}
