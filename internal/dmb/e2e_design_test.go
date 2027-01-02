package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_E2eDesign_DesignTextKeepsUnicodeEscapesControlsAndRestrictsMermaidSyntax(t *testing.T) {
	if designText(cockpitStr("a\x01b\nc")) != "a\\u0001b\nc" {
		t.Fatal("assert failed: designText(cockpitStr(\"a\\x01b\\nc\")) != \"a\\\\u0001b\\nc\"")
	}
	if designXML("&<>\"'") != "&amp;&lt;&gt;&quot;&#x27;" {
		t.Fatal("assert failed: designXML(\"&<>\\\"'\") != \"&amp;&lt;&gt;&quot;&#x27;\"")
	}
	if designBrief(cockpitStr("  café  12345 "), 7) != "café..." {
		t.Fatal("assert failed: designBrief(cockpitStr(\"  café  12345 \"), 7) != \"café...\"")
	}
	if !rt.Equal(designWrap("a café z", 6), []string{"a", "café", "z"}) {
		t.Fatal("assert failed: !rt.Equal(designWrap(\"a café z\", 6), []string{\"a\", \"café\", \"z\"})")
	}
	if designMermaidEscape(cockpitStr("x→y [z]")) != "x#8594;y #91;z#93;" {
		t.Fatal("assert failed: designMermaidEscape(cockpitStr(\"x→y [z]\")) != \"x#8594;y #91;z#93;\"")
	}
}

func Test_E2eDesign_DesignAssetCopiesVerifyHashesCoalesceIdenticalArtifactsAndRejectActiveImageFormats(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/src"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/out/assets"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/src/one.PNG", "abc"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/src/other.png", "abc"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/src/read.svg", "text"); err != nil {
		t.Fatal(err)
	}
	copies := DesignCopies{Source: "/src", Target: "/out"}
	v, err := e2eDescriptor(h, "/src", "one.PNG")
	if err != nil {
		t.Fatal(err)
	}
	first, err := designCopy(h, &copies, v, "image")
	if err != nil {
		t.Fatal(err)
	}
	v2, err := e2eDescriptor(h, "/src", "other.png")
	if err != nil {
		t.Fatal(err)
	}
	next, err := designCopy(h, &copies, v2, "image")
	if err != nil {
		t.Fatal(err)
	}
	if !(rt.Equal(first, next) && copies.Descriptors.Len() == 1) {
		t.Fatal("assert failed: !(rt.Equal(first, next) && copies.Descriptors.Len() == 1)")
	}
	vector, err := e2eDescriptor(h, "/src", "read.svg")
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(designCopy(h, &copies, vector, "image")).Err == nil {
		t.Fatal("assert failed: rt.Try(designCopy(h, &copies, vector, \"image\")).Err == nil")
	}
	snapshotValue, err := designCopy(h, &copies, vector, "snapshot")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(rt.Or(snapshotValue, ""), ".txt") {
		t.Fatal("assert failed: !strings.HasSuffix(rt.Or(snapshotValue, \"\"), \".txt\")")
	}
	step, err := jsonx.Parse(`{"id":"home","status":"failed","started_ms":1,"ended_ms":2}`)
	if err != nil {
		t.Fatal(err)
	}
	link := DesignLink{ID: cockpitStr("home"), Index: "index.html#step-1", Screenshot: first, Snapshot: snapshotValue}
	index := DesignIndex{Manifest: jsonx.Value{}, Digest: "abc", Steps: []jsonx.Value{step}, Links: []DesignLink{link}}
	svg := designSvg(h, index, "/out")
	if !(strings.Contains(svg, "data:image/png;base64,YWJj") && strings.Contains(svg, "Recorded interval: 1 to 2 ms")) {
		t.Fatal("assert failed: !(strings.Contains(svg, \"data:image/png;base64,YWJj\") && strings.Contains(svg, \"Recorded interval: 1 to 2 ms\"))")
	}
	if err := h.Fs.WriteText("/src/read.svg", "altered"); err != nil {
		t.Fatal(err)
	}
	fresh := DesignCopies{Source: "/src", Target: "/out"}
	if rt.Try(designCopy(h, &fresh, vector, "snapshot")).Err == nil {
		t.Fatal("assert failed: rt.Try(designCopy(h, &fresh, vector, \"snapshot\")).Err == nil")
	}
}

func Test_E2eDesign_DesignExportPreservesFailedCaptureEvidenceWithoutOverwritingASourceOrPriorIndex(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/capture"); err != nil {
		t.Fatal(err)
	}
	scenario := `{"schema_version":1,"intent":"Check <home>","allowed_origins":["https://example.org"],"steps":[{"id":"home","action":{"type":"open","url":"https://example.org/"},"expected":{"url":"https://example.org/"}}]}`
	if err := h.Fs.WriteText("/capture/scenario.json", scenario); err != nil {
		t.Fatal(err)
	}
	art, err := e2eDescriptor(h, "/capture", "scenario.json")
	if err != nil {
		t.Fatal(err)
	}
	raw := `{"schema_version":1,"scenario":DESCRIPTOR,"state":"failed","intent":"Check <home>","limitations":[],"capture_tool":{"sha256":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","browser_version":"Test"},"sampling":{"method":"uniform","coverage":"incomplete","interval_ms":1000,"duration_ms":0,"max_frames":60},"frames":[],"steps":[{"id":"home","status":"failed","started_ms":0,"ended_ms":14,"observations":{"reason":"<missing>"},"action":{"type":"open","url":"https://example.org/"},"expected":{"url":"https://example.org/"}}]}`
	manifest, err := jsonx.Parse(rt.Replace(raw, "DESCRIPTOR", art.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	digest, err := e2eSeal(h, "/capture", manifest)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(e2eDesign(h, "/capture", "/capture/nested")).Err == nil {
		t.Fatal("assert failed: rt.Try(e2eDesign(h, \"/capture\", \"/capture/nested\")).Err == nil")
	}
	report, err := e2eDesign(h, "/capture", "/output")
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(report, "source_bundle_sha256", "") != digest {
		t.Fatal("assert failed: boardDisplay(report, \"source_bundle_sha256\", \"\") != digest")
	}
	if boardDisplay(report, "source_state", "") != "failed" {
		t.Fatal("assert failed: boardDisplay(report, \"source_state\", \"\") != \"failed\"")
	}
	if len(rulesRows(report, "artifacts")) != 3 {
		t.Fatal("assert failed: len(rulesRows(report, \"artifacts\")) != 3")
	}
	v, ok := rulesRows(report, "steps")[0].Get("screenshot")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v, jsonx.Value{}) {
		t.Fatal("assert failed: !rt.Equal(v, jsonx.Value{})")
	}
	html, err := h.Fs.ReadText("/output/index.html")
	if err != nil {
		t.Fatal(err)
	}
	if !(strings.Contains(html, "Check &lt;home&gt;") && strings.Contains(html, "&lt;missing&gt;")) {
		t.Fatal("assert failed: !(strings.Contains(html, \"Check &lt;home&gt;\") && strings.Contains(html, \"&lt;missing&gt;\"))")
	}
	if !(strings.Contains(html, "default-src 'none'") && strings.Contains(html, "Video unavailable")) {
		t.Fatal("assert failed: !(strings.Contains(html, \"default-src 'none'\") && strings.Contains(html, \"Video unavailable\"))")
	}
	mmd, err := h.Fs.ReadText("/output/workflow.mmd")
	if err != nil {
		t.Fatal(err)
	}
	if !(strings.Contains(mmd, "intent --> step1") && strings.Contains(mmd, "Check #60;home#62;")) {
		t.Fatal("assert failed: !(strings.Contains(mmd, \"intent --> step1\") && strings.Contains(mmd, \"Check #60;home#62;\"))")
	}
	svg, err := h.Fs.ReadText("/output/workflow.svg")
	if err != nil {
		t.Fatal(err)
	}
	if !(strings.Contains(svg, "Screenshot unavailable") && strings.Contains(svg, "height=\"602\"")) {
		t.Fatal("assert failed: !(strings.Contains(svg, \"Screenshot unavailable\") && strings.Contains(svg, \"height=\\\"602\\\"\"))")
	}
	v2, err := h.Fs.ReadText("/output/design.json")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != prettyJSON(orderedJSON(report))+"\n" {
		t.Fatal("assert failed: v2 != prettyJSON(orderedJSON(report)) + \"\\n\"")
	}
	if rt.Try(e2eDesign(h, "/capture", "/output")).Err == nil {
		t.Fatal("assert failed: rt.Try(e2eDesign(h, \"/capture\", \"/output\")).Err == nil")
	}
	v3, err := h.Fs.ReadText("/output/index.html")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != html {
		t.Fatal("assert failed: v3 != html")
	}
}
