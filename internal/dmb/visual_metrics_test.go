package dmb

import (
	"encoding/hex"
	"strconv"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_VisualMetrics_VisualMetricsRequireMeasuredDesktopAndMobileViewportNumbers(t *testing.T) {
	for _, raw := range []string{"{}", `{"desktop":{},"mobile":null}`, `{"desktop":{"overflowX":0,"bodySizePx":"16"},"mobile":{"overflowX":0}}`, `{"desktop":{"overflowX":0,"bodySizePx":16},"mobile":{"overflowX":false}}`} {
		v, err := jsonx.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if rt.Try(visualValidate(v)).Err == nil {
			t.Fatal("assert failed: rt.Try(visualValidate(v)).Err == nil")
		}
	}
	v, err := jsonx.Parse(`{"desktop":{"overflowX":0,"bodySizePx":16},"mobile":{"overflowX":0},"reduced":{"hiddenTextCount":2},"screenshots":{"desktop":"wide.png","mobile":false},"hover_probe":[],"console_errors":["a",3,"b"]}`)
	if err != nil {
		t.Fatal(err)
	}
	probe, err := visualValidate(v)
	if err != nil {
		t.Fatal(err)
	}
	if !(visualCount(probe.Reduced, "hiddenTextCount") == 2 && probe.HoverProbe == nil) {
		t.Fatal("assert failed: !(visualCount(probe.Reduced, \"hiddenTextCount\") == 2 && probe.HoverProbe == nil)")
	}
	if probe.Screenshots.Len() != 1 {
		t.Fatal("assert failed: probe.Screenshots.Len() != 1")
	}
	v2, ok := probe.Screenshots.Get("desktop")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v2 != "wide.png" {
		t.Fatal("assert failed: v2 != \"wide.png\"")
	}
	if !(len(probe.ConsoleErrors) == 2 && probe.ConsoleErrors[1] == "b") {
		t.Fatal("assert failed: !(len(probe.ConsoleErrors) == 2 && probe.ConsoleErrors[1] == \"b\")")
	}
}

func Test_VisualMetrics_VisualMetricsPreserveFindingOrderAndCapSampledEvidence(t *testing.T) {
	raw := `{"desktop":{"viewport":"1440x900","overflowX":14.8,"bodySizePx":16,"h1SizePx":20,"h1ToBodyRatio":1.25,"fonts":[" Inter "],"loadedWebfonts":[],"transitionAllCount":2,"maxNestedBorderDepth":3,"cls":0.1,"loafMaxBlockingMs":220,"lowContrastSamples":[1,2,3,4,5]},"mobile":{"overflowX":0,"tinyMobileTargets":[{}],"smallMobileTargets":[{}]},"reduced_motion":{"hiddenTextCount":1,"hiddenText":[{}]},"page_errors":["1","2","3","4","5"],"console_errors":["err"],"invisible_focus_stops":1,"hover_probe":{"probed":2,"responsive":0}}`
	v, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := visualValidate(v)
	if err != nil {
		t.Fatal(err)
	}
	result := visualEvaluate(v2, "persuade")
	if result.OK {
		t.Fatal("assert failed: result.OK")
	}
	v3, ok := result.Counts.Get("P0")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v3 != 2 {
		t.Fatal("assert failed: v3 != 2")
	}
	v4, ok2 := result.Counts.Get("P1")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v4 != 12 {
		t.Fatal("assert failed: v4 != 12")
	}
	v5, ok3 := result.Counts.Get("P2")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if v5 != 0 {
		t.Fatal("assert failed: v5 != 0")
	}
	f := result.Findings
	if f[0].Rule != "runtime-page-errors" {
		t.Fatal("assert failed: f[0].Rule != \"runtime-page-errors\"")
	}
	found := f[0].Evidence
	if found == nil {
		found = new(jsonx.Value{})
	}
	if found.Len() != 4 {
		t.Fatal("assert failed: found.Len() != 4")
	}
	if !(f[2].Rule == "desktop-horizontal-overflow" && f[2].Message == "Horizontal overflow of 14px at 1440x900.") {
		t.Fatal("assert failed: !(f[2].Rule == \"desktop-horizontal-overflow\" && f[2].Message == \"Horizontal overflow of 14px at 1440x900.\")")
	}
	if f[3].Rule != "desktop-low-contrast" {
		t.Fatal("assert failed: f[3].Rule != \"desktop-low-contrast\"")
	}
	found2 := f[3].Evidence
	if found2 == nil {
		found2 = new(jsonx.Value{})
	}
	if found2.Len() != 4 {
		t.Fatal("assert failed: found2.Len() != 4")
	}
	if !(f[6].Rule == "mobile-tiny-tap-targets" && f[7].Rule == "timid-type-hierarchy") {
		t.Fatal("assert failed: !(f[6].Rule == \"mobile-tiny-tap-targets\" && f[7].Rule == \"timid-type-hierarchy\")")
	}
	if !(f[8].Rule == "generic-unloaded-typography" && f[11].Rule == "reduced-motion-hidden-text") {
		t.Fatal("assert failed: !(f[8].Rule == \"generic-unloaded-typography\" && f[11].Rule == \"reduced-motion-hidden-text\")")
	}
	if f[13].Rule != "desktop-dead-hover-targets" {
		t.Fatal("assert failed: f[13].Rule != \"desktop-dead-hover-targets\"")
	}
	value := visualFindingsJSON(f)
	if !value.IsList() {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	items := value.Items()
	if !(items[0].Lookup("evidence") != nil && items[2].Lookup("evidence") == nil) {
		t.Fatal("assert failed: !(items[0].Lookup(\"evidence\") != nil && items[2].Lookup(\"evidence\") == nil)")
	}
}

func Test_VisualMetrics_VisualMetricsAllowAdvisoryFindingsAtExactThresholds(t *testing.T) {
	raw := `{"desktop":{"overflowX":1,"bodySizePx":16,"h1SizePx":24,"h1ToBodyRatio":1.5,"cls":0.05,"loafMaxBlockingMs":150,"maxNestedBorderDepth":2},"mobile":{"overflowX":0,"smallMobileTargets":[{}],"smallText":[{}]},"hover_probe":{"probed":1,"responsive":0}}`
	v, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	probe, err := visualValidate(v)
	if err != nil {
		t.Fatal(err)
	}
	result := visualEvaluate(probe, "inform")
	if !result.OK {
		t.Fatal("assert failed: !result.OK")
	}
	v2, ok := result.Counts.Get("P2")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v2 != 4 {
		t.Fatal("assert failed: v2 != 4")
	}
	if result.Findings[3].Rule != "elevated-cls" {
		t.Fatal("assert failed: result.Findings[3].Rule != \"elevated-cls\"")
	}
	persuade := visualEvaluate(probe, "persuade")
	if persuade.OK {
		t.Fatal("assert failed: persuade.OK")
	}
	v3, ok2 := persuade.Counts.Get("P1")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v3 != 1 {
		t.Fatal("assert failed: v3 != 1")
	}
	v4, err := jsonx.Parse(`{"fonts":["Arial","Distinct"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if visualGenericFonts(v4) {
		t.Fatal("assert failed: visualGenericFonts(v4)")
	}
	v5, err := jsonx.Parse(`{"fonts":["Inter"],"loadedWebfonts":["Inter"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if visualGenericFonts(v5) {
		t.Fatal("assert failed: visualGenericFonts(v5)")
	}
}

func Test_VisualMetrics_VisualMetricsHashOrderedSourcesAndLimitOnlyDirectoryInputs(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	root := "/site"
	if err := h.Fs.MakeDirAll(nativeJoin(root, "a")); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll(nativeJoin(root, "dist")); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(root, "a/test.CSS"), "body"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(root, "a.html"), "page"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(root, "dist/skip.vue"), "compiled"); err != nil {
		t.Fatal(err)
	}
	script := nativeJoin(root, "main.js")
	if err := h.Fs.WriteText(script, "js"); err != nil {
		t.Fatal(err)
	}
	files, agg := visualLocalFileHashes(h, root)
	css := hex.EncodeToString(rt.SHA256([]byte("body")))
	html := hex.EncodeToString(rt.SHA256([]byte("page")))
	if files.Len() != 2 {
		t.Fatal("assert failed: files.Len() != 2")
	}
	v, ok := files.Get("a/test.CSS")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != css {
		t.Fatal("assert failed: v != css")
	}
	if agg != hex.EncodeToString(rt.SHA256([]byte("a/test.CSS:"+css+"\na.html:"+html+"\n"))) {
		t.Fatal("assert failed: agg != hex.EncodeToString(rt.SHA256([]byte(\"a/test.CSS:\" + css + \"\\na.html:\" + html + \"\\n\")))")
	}
	one, _ := visualLocalFileHashes(h, script)
	if one.Len() != 1 {
		t.Fatal("assert failed: one.Len() != 1")
	}
	v2, ok2 := one.Get("main.js")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2 != hex.EncodeToString(rt.SHA256([]byte("js"))) {
		t.Fatal("assert failed: v2 != hex.EncodeToString(rt.SHA256([]byte(\"js\")))")
	}
	for i := range 199 {
		if err := h.Fs.WriteText(nativeJoin(root, "x"+strconv.Itoa(i)+".css"), ""); err != nil {
			t.Fatal(err)
		}
	}
	limited, _ := visualLocalFileHashes(h, root)
	if !(limited.Len() == 200 && limited.Lookup("x99.css") == nil) {
		t.Fatal("assert failed: !(limited.Len() == 200 && limited.Lookup(\"x99.css\") == nil)")
	}
}
