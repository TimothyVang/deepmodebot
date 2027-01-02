package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type DesignLink struct {
	ID         jsonx.Value `json:"id,required"`
	Index      string      `json:"index,required"`
	Screenshot *string     `json:"screenshot"`
	Snapshot   *string     `json:"snapshot"`
}

type DesignFrame struct {
	At   jsonx.Value
	Path string
}

type DesignIndex struct {
	Manifest jsonx.Value
	Digest   string
	Steps    []jsonx.Value
	Links    []DesignLink
	Video    *string
	Frames   []DesignFrame
}

type DesignReport struct {
	SchemaVersion      int           `json:"schema_version"`
	Kind               string        `json:"kind"`
	SourceBundleSha256 string        `json:"source_bundle_sha256,required"`
	SourceState        jsonx.Value   `json:"source_state,required"`
	Intent             jsonx.Value   `json:"intent,required"`
	PenpotImport       string        `json:"penpot_import"`
	Steps              []DesignLink  `json:"steps,required"`
	Artifacts          []jsonx.Value `json:"artifacts,required"`
	Limitations        []string      `json:"limitations"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *DesignReport) SetDefaults() {
	v.SchemaVersion = 1
	v.Kind = "recorded-workflow-index"
	v.PenpotImport = "not-attempted"
	v.Limitations = []string{"Diagram previews are abbreviated; index.html retains full text.", "Diagram arrows show recorded order, not proven causality.", "SVG links and Mermaid click links depend on the importing renderer.", "No Penpot creation, import, round-trip, or visual acceptance is claimed."}
}

func designText(value jsonx.Value) string {
	found := value.AsString()
	if found == nil {
		found = new(orderedJSON(value))
	}
	raw := *found
	out := ""
	for c := range rt.Chars(raw) {
		if c == 9 || c == 10 || c == 13 || c >= 32 && c <= 0xd7ff || c >= 0xe000 && c <= 0xfffd || c >= 0x10000 {
			out += string(rune(c))
		} else {
			cqUtf16Escape(&out, c)
		}
	}
	return out
}

func designXML(text string) string {
	return rt.Replace(xmlEscape(text), "'", "&#x27;")
}

func designField(value jsonx.Value, key string) string {
	v, _ := value.Get(key)
	return designXML(designText(v))
}

func designBrief(value jsonx.Value, limit int) string {
	text := strings.Join(rt.Fields(designText(value)), " ")
	count := 0
	for range rt.Chars(text) {
		count++
		if count > limit {
			var n int
			if limit < 3 {
				n = 0
			} else {
				n = limit - 3
			}
			return firstChars(text, n) + "..."
		}
	}
	return text
}

func designWrap(text string, width int) []string {
	var lines []string
	var cur strings.Builder
	for _, word := range rt.Fields(text) {
		if !(cur.String() == "") && len(cur.String())+1+len(word) > width {
			lines = append(lines, cur.String())
			cur.Reset()
		}
		if !(cur.String() == "") {
			cur.WriteString(" ")
		}
		cur.WriteString(word)
	}
	if !(cur.String() == "") {
		lines = append(lines, cur.String())
	}
	return lines
}

func designMermaidEscape(value jsonx.Value) string {
	var out strings.Builder
	for c := range rt.Chars(designBrief(value, 170)) {
		if c == 32 || c >= 48 && c <= 57 || c >= 65 && c <= 90 || c >= 97 && c <= 122 {
			out.WriteRune(rune(c))
		} else {
			out.WriteString("#" + strconv.Itoa(int(c)) + ";")
		}
	}
	return out.String()
}

func designMermaid(index DesignIndex) string {
	v, _ := index.Manifest.Get("intent")
	intent := designMermaidEscape(v)
	lines := []string{"flowchart TD", "  accTitle: Recorded workflow evidence index", "  accDescr: Recording order, not a prospective design or proof of causality.", "  intent[\"Intent: " + intent + "\"]"}
	for i := range len(index.Steps) {
		n := i + 1
		var step jsonx.Value = index.Steps[i]
		v2, _ := step.Get("action")
		action := designBrief(v2, 60)
		label := strconv.Itoa(n) + ". " + boardDisplay(step, "id", "") + " | " + boardDisplay(step, "status", "") + " | Action: " + action
		escaped := designMermaidEscape(cockpitStr(label))
		var prev string
		if i == 0 {
			prev = "intent"
		} else {
			prev = "step" + strconv.Itoa(i)
		}
		lines = append(lines, "  step"+strconv.Itoa(n)+"[\""+escaped+"\"]")
		lines = append(lines, "  "+prev+" --> step"+strconv.Itoa(n))
		lines = append(lines, "  click step"+strconv.Itoa(n)+" \"index.html#step-"+strconv.Itoa(n)+`" "Full recorded evidence"`)
	}
	lines = append(lines, "")
	return strings.Join(lines, "\n")
}

func designLabel(buf *string, x, y int, val string, size int, color string) {
	*buf += ("<text x=\"" + strconv.Itoa(x) + "\" y=\"" + strconv.Itoa(y) + `" font-family="sans-serif" font-size="` + strconv.Itoa(size) + "\" fill=\"" + color + "\">" + designXML(val) + "</text>")
}

func designCard(h *Host, buf *string, step jsonx.Value, link DesignLink, root string, n, y int) {
	*buf += ("<g id=\"step-" + strconv.Itoa(n) + `"><rect x="48" y="` + strconv.Itoa(y) + `" width="984" height="350" rx="8" fill="#ffffff" stroke="#8290a3" />`)
	v, _ := step.Get("id")
	id := designBrief(v, 70)
	designLabel(buf, 68, y+30, strconv.Itoa(n)+". "+id+" | "+boardDisplay(step, "status", ""), 20, "#243247")
	row := y + 59
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "Action", B: "action"}, rt.Tuple2[string, string]{A: "Expected", B: "expected"}, rt.Tuple2[string, string]{A: "Recorded observation", B: "observations"}} {
		v2, _ := step.Get(item.B)
		preview := designBrief(v2, 170)
		for _, line := range designWrap(item.A+": "+preview, 48) {
			designLabel(buf, 68, row, line, 14, "#243247")
			row += 19
		}
		row += 6
	}
	v2, _ := step.Get("started_ms")
	start := orderedJSON(v2)
	v3, _ := step.Get("ended_ms")
	end := orderedJSON(v3)
	designLabel(buf, 68, y+312, "Recorded interval: "+start+" to "+end+" ms", 14, "#243247")
	*buf += ("<a href=\"index.html#step-" + strconv.Itoa(n) + "\">")
	designLabel(buf, 68, y+336, "Full observation and evidence", 16, "#174ea6")
	*buf += "</a>"
	if link.Screenshot != nil {
		if result := rt.Try(h.Fs.Read(nativeJoin(root, *link.Screenshot))); result.Err == nil {
			encoded := rt.Base64Encode(result.Value, rt.Base64Standard)
			designLabel(buf, 548, y+57, "Observed screenshot", 14, "#243247")
			*buf += (`<image x="548" y="` + strconv.Itoa(y+68) + `" width="464" height="261" preserveAspectRatio="xMidYMid meet" href="data:image/png;base64,` + encoded + "\" />")
		}
	} else {
		designLabel(buf, 548, y+80, "Screenshot unavailable", 16, "#8b241c")
	}
	*buf += "</g>"
}

func designSvg(h *Host, index DesignIndex, root string) string {
	v, _ := index.Manifest.Get("intent")
	intent := designText(v)
	wrapped := designWrap("Intent: "+intent, 95)
	top := 140 + 22*len(wrapped)
	height := top + 380*len(index.Steps) + 60
	out := `<svg xmlns="http://www.w3.org/2000/svg" width="1080" height="` + strconv.Itoa(height) + "\" viewBox=\"0 0 1080 " + strconv.Itoa(height) + `" role="img">`
	out += "<title>Recorded workflow evidence index</title>"
	out += "<desc>Observed recorder results, not a prospective design or a Penpot-authored file. Cards contain abbreviated previews; index.html preserves full intent and observations.</desc>"
	out += (`<rect width="1080" height="` + strconv.Itoa(height) + `" fill="#f5f7fa" />`)
	designLabel(&out, 48, 44, "Recorded workflow", 28, "#243247")
	status := boardDisplay(index.Manifest, "state", "")
	designLabel(&out, 48, 72, "Recorder state: "+status+" | Evidence index, not a design proposal", 16, "#243247")
	designLabel(&out, 48, 99, "Bundle SHA-256: "+index.Digest, 13, "#243247")
	for row := range len(wrapped) {
		designLabel(&out, 48, 130+row*22, wrapped[row], 16, "#243247")
	}
	for i := range len(index.Links) {
		y := top + i*380
		designCard(h, &out, index.Steps[i], index.Links[i], root, i+1, y)
		if i+1 < len(index.Links) {
			out += ("<path d=\"M 540 " + strconv.Itoa(y+350) + ` v 24 m -5 -6 l 5 6 l 5 -6" stroke="#53647c" fill="none" stroke-width="2" />`)
		}
	}
	designLabel(&out, 48, height-20, "Previews abbreviated. Arrows show recording order, not proven causality.", 14, "#243247")
	out += "</svg>\n"
	return out
}

func designHTML(index DesignIndex) string {
	var manifest jsonx.Value = index.Manifest
	parts := []string{`<!doctype html><html lang="en"><meta charset="utf-8">`, `<meta name="viewport" content="width=device-width,initial-scale=1">`, `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'; base-uri 'none'">`, "<title>Recorded workflow evidence</title><style>", "body{font:17px/1.5 system-ui,sans-serif;color:#243247;background:#f5f7fa;max-width:1080px;margin:auto;padding:24px}a{color:#174ea6}section{background:white;border:1px solid #8290a3;margin:24px 0;padding:24px}pre{white-space:pre-wrap;overflow-wrap:anywhere}img,video{max-width:100%;height:auto}a:focus-visible{outline:3px solid #174ea6}code{overflow-wrap:anywhere}", "</style><main><h1>Recorded workflow evidence</h1>", "<p>This is an index of recorder observations, not a prospective design, independent acceptance, or proof that Penpot imported anything.</p>", "<p>Recorder state: <strong>" + designField(manifest, "state") + "</strong></p>", "<p>Source bundle SHA-256: <code>" + index.Digest + "</code></p>", "<h2>Original user intent</h2><pre>" + designField(manifest, "intent") + "</pre>", `<p><a href="workflow.svg">Editable SVG</a> | <a href="workflow.mmd">Mermaid source</a> | <a href="design.json">Export provenance and hashes</a></p>`, "<h2>Capture limitations</h2><pre>" + designField(manifest, "limitations") + "</pre>", "<h2>Frame sampling</h2><pre>" + designField(manifest, "sampling") + "</pre>"}
	if index.Video != nil {
		parts = append(parts, `<h2>Recorded video</h2><video controls preload="metadata" src="`+*index.Video+"\"></video><p><a href=\""+*index.Video+"\">Original video bytes</a></p>")
	} else {
		parts = append(parts, "<p>Video unavailable in the source capture.</p>")
	}
	for i := range len(index.Links) {
		n := i + 1
		var step jsonx.Value = index.Steps[i]
		parts = append(parts, "<section id=\"step-"+strconv.Itoa(n)+"\"><h2>"+strconv.Itoa(n)+". "+designField(step, "id")+" ("+designField(step, "status")+")</h2>")
		for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "Operator action", B: "action"}, rt.Tuple2[string, string]{A: "Operator expectation", B: "expected"}, rt.Tuple2[string, string]{A: "Actual recorder observations", B: "observations"}} {
			parts = append(parts, "<h3>"+item.A+"</h3><pre>"+designField(step, item.B)+"</pre>")
		}
		parts = append(parts, "<p>Recorded interval: "+designField(step, "started_ms")+" to "+designField(step, "ended_ms")+" ms.</p>")
		if found := index.Links[i].Screenshot; found != nil {
			parts = append(parts, "<a href=\""+*found+`"><img loading="lazy" src="`+*found+"\" alt=\"Recorded screenshot for step "+strconv.Itoa(n)+"\"></a>")
		} else {
			parts = append(parts, "<p>Screenshot unavailable. This step has incomplete visual evidence.</p>")
		}
		if found2 := index.Links[i].Snapshot; found2 != nil {
			parts = append(parts, "<p><a href=\""+*found2+"\">Recorded textual snapshot</a></p>")
		}
		parts = append(parts, "</section>")
	}
	parts = append(parts, "<h2>Sampled video frames</h2><p>Samples are not continuous semantic video review.</p>")
	for _, frame := range index.Frames {
		at := designXML(designText(frame.At))
		path := frame.Path
		parts = append(parts, "<figure><a href=\""+path+`"><img loading="lazy" src="`+path+"\" alt=\"Video frame at "+at+" ms\"></a><figcaption>"+at+" ms</figcaption></figure>")
	}
	parts = append(parts, "</main></html>\n")
	return strings.Join(parts, "\n")
}

type DesignCopies struct {
	Source      string
	Target      string
	Descriptors rt.Map[string, jsonx.Value]
}

func designCopy(h *Host, copies *DesignCopies, artifact jsonx.Value, kind string) (*string, error) {
	if rt.Equal(artifact, jsonx.Value{}) {
		return nil, nil
	}
	v, _ := artifact.Get("path")
	found := v.AsString()
	if found == nil {
		return nil, DbError{Message: "invalid artifact"}
	}
	sha := boardDisplay(artifact, "sha256", "")
	if !e2eHex64(sha) {
		return nil, DbError{Message: "invalid artifact"}
	}
	v2, _ := rt.Extension(*found)
	ext := rt.AsciiLower(v2)
	if kind == "image" && !ciIn([]string{"png", "jpg", "jpeg", "webp"}, ext) {
		return nil, DbError{Message: "design images must be inert raster artifacts"}
	}
	if kind == "video" && ext != "webm" && ext != "mp4" {
		return nil, DbError{Message: "design video must be webm or mp4"}
	}
	var suffix string
	if kind == "snapshot" {
		suffix = "txt"
	} else {
		suffix = ext
	}
	relative := "assets/" + sha + "." + suffix
	original, err := e2ePath(h, copies.Source, *found)
	if err != nil {
		return nil, err
	}
	v3, _ := inside(h, original, copies.Source)
	if !v3 {
		return nil, DbError{Message: "source artifact escapes bundle"}
	}
	if copies.Descriptors.Lookup(relative) == nil {
		dest := nativeJoin(copies.Target, relative)
		if _, err := h.Fs.CopyFile(original, dest); err != nil {
			failure := err.(sys.IoError)
			return nil, DbError{Message: gateMapError(failure.Kind)}
		}
		descriptor, err := e2eDescriptor(h, copies.Target, relative)
		if err != nil {
			return nil, err
		}
		if boardDisplay(descriptor, "sha256", "") != sha {
			return nil, DbError{Message: "source artifact changed during export"}
		}
		copies.Descriptors.Insert(relative, descriptor)
	}
	return new(relative), nil
}

func designWrite(h *Host, root string, name, text string) error {
	if err := h.Fs.WriteText(nativeJoin(root, name), text); err != nil {
		failure := err.(sys.IoError)
		return DbError{Message: gateMapError(failure.Kind)}
	}
	return nil
}

func designExport(h *Host, source, target string, manifest jsonx.Value, digest string) (jsonx.Value, error) {
	if err := h.Fs.CreateDir(nativeJoin(target, "assets")); err != nil {
		failure := err.(sys.IoError)
		return jsonx.Value{}, DbError{Message: gateMapError(failure.Kind)}
	}
	copies := DesignCopies{Source: source, Target: target}
	index := DesignIndex{Manifest: manifest, Digest: digest, Steps: rulesRows(manifest, "steps")}
	for i := range len(index.Steps) {
		var step jsonx.Value = index.Steps[i]
		v, _ := step.Get("screenshot")
		sc, err := designCopy(h, &copies, v, "image")
		if err != nil {
			return jsonx.Value{}, err
		}
		v2, _ := step.Get("snapshot")
		sn, err := designCopy(h, &copies, v2, "snapshot")
		if err != nil {
			return jsonx.Value{}, err
		}
		v3, _ := step.Get("id")
		index.Links = append(index.Links, DesignLink{ID: v3, Index: "index.html#step-" + strconv.Itoa(i+1), Screenshot: sc, Snapshot: sn})
	}
	v, _ := manifest.Get("video")
	v2, err := designCopy(h, &copies, v, "video")
	if err != nil {
		return jsonx.Value{}, err
	}
	index.Video = v2
	for _, frame := range rulesRows(manifest, "frames") {
		v3, _ := frame.Get("image")
		fp, err := designCopy(h, &copies, v3, "image")
		if err != nil {
			return jsonx.Value{}, err
		}
		v4, _ := frame.Get("at_ms")
		index.Frames = append(index.Frames, DesignFrame{At: v4, Path: rt.Or(fp, "")})
	}
	if err := designWrite(h, target, "workflow.svg", designSvg(h, index, target)); err != nil {
		return jsonx.Value{}, err
	}
	if err := designWrite(h, target, "workflow.mmd", designMermaid(index)); err != nil {
		return jsonx.Value{}, err
	}
	if err := designWrite(h, target, "index.html", designHTML(index)); err != nil {
		return jsonx.Value{}, err
	}
	_, after, err := e2eLoad(h, source, false)
	if err != nil {
		return jsonx.Value{}, err
	}
	if after != digest {
		return jsonx.Value{}, DbError{Message: "source bundle changed during export"}
	}
	var artifacts []jsonx.Value
	keys := slices.Clone(copies.Descriptors.Keys())
	rt.Sort(keys)
	for _, key := range keys {
		v3, ok2 := copies.Descriptors.Get(key)
		if !ok2 {
			continue
		}
		artifacts = append(artifacts, v3)
	}
	for _, name := range []string{"workflow.svg", "workflow.mmd", "index.html"} {
		v3, err := e2eDescriptor(h, target, name)
		if err != nil {
			return jsonx.Value{}, err
		}
		artifacts = append(artifacts, v3)
	}
	v3, _ := manifest.Get("state")
	v4, _ := manifest.Get("intent")
	report := DesignReport{
		SourceBundleSha256: digest,
		SourceState:        v3,
		Intent:             v4,
		Steps:              slices.Clone(index.Links),
		Artifacts:          artifacts,
		SchemaVersion:      1,
		Kind:               "recorded-workflow-index",
		PenpotImport:       "not-attempted",
		Limitations:        []string{"Diagram previews are abbreviated; index.html retains full text.", "Diagram arrows show recorded order, not proven causality.", "SVG links and Mermaid click links depend on the importing renderer.", "No Penpot creation, import, round-trip, or visual acceptance is claimed."},
	}
	result, err := jsonx.Parse(jsonx.Encode(report))
	if err != nil {
		return jsonx.Value{}, DbError{Message: "cannot encode design report"}
	}
	if err := designWrite(h, target, "design.json", prettyJSON(orderedJSON(result))+"\n"); err != nil {
		return jsonx.Value{}, err
	}
	return result, nil
}

func e2eDesign(h *Host, dir, output string) (_ jsonx.Value, err error) {
	source, err := boardReal(h, dir)
	if err != nil {
		return jsonx.Value{}, err
	}
	target, err := boardReal(h, output)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := inside(h, target, source)
	if err != nil {
		v = true
	}
	ok := v
	if !ok {
		v2, err := inside(h, source, target)
		if err != nil {
			v2 = true
		}
		ok = v2
	}
	if ok {
		return jsonx.Value{}, DbError{Message: "design output must be outside and disjoint from the source bundle"}
	}
	v3, _ := h.Fs.Exists(target)
	if v3 {
		return jsonx.Value{}, DbError{Message: "design output must be a new directory"}
	}
	manifest, digest, err := e2eLoad(h, source, false)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := h.Fs.CreateDir(target); err != nil {
		failure := err.(sys.IoError)
		return jsonx.Value{}, DbError{Message: gateMapError(failure.Kind)}
	}
	defer func() {
		if err != nil && !cqSymlink(h, target) {
			_ = h.Fs.RemoveTree(target)
		}
	}()
	v4, err := designExport(h, source, target, manifest, digest)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v4, nil
}
