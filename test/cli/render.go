package main

import (
	"encoding/hex"
	"hash/crc32"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/codec"
	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Compare exact file bytes and independently validate the decoded artwork.
const renderBrand string = `{"name":"Demo Review","displayName":"Demo Review","slug":"demo","commandName":"demo","mainSkillName":"demo","stackSkillName":"demo-stack","envPrefix":"DEMO","botTrigger":"@demo","tagline":"Review changes","description":"Local test documentation","author":{"name":"Example","url":"https://example.invalid/author/"},"homepage":"https://example.invalid/docs","repo":"ExampleOrg/demo","supportUrl":"https://example.invalid/support","colors":{"primary":"#132435","accent":"#0022ee","surface":"#ffffff","background":"#fafafa","text":"#111111","muted":"#666666"},"logo":"logo.svg","favicon":"icon.svg"}`

const renderCustom string = `{"name":"Café & 日","displayName":"Demo Review","slug":"night-owl","commandName":"demo","mainSkillName":"demo","stackSkillName":"demo-stack","envPrefix":"DEMO","botTrigger":"/owl-review","tagline":"Rerun the review — check the longer caption at the right edge of the preview.","description":"Local test documentation","author":{"name":"Example","url":"https://example.invalid/author/"},"homepage":"https://example.invalid/docs","repo":"FixtureLabs/night-owl","supportUrl":"https://example.invalid/support","colors":{"primary":"#C0414F","accent":"#fCA731","surface":"#202A31","background":"#121418","text":"#FAFAFA","muted":"#A4B6CD"},"logo":"logo.svg","favicon":"icon.svg"}`

var renderFiles []string = []string{"how-it-works.svg", "pr-conversation.svg", "issue-flow.svg", "og.png"}

var renderHeights []int = []int{650, 940, 630}

type RenderReport struct {
	Records []string
	Outputs []string
}

func renderU32be(data []byte, at int) int {
	return int(data[at])<<24 | int(data[at+1])<<16 | int(data[at+2])<<8 | int(data[at+3])
}

func renderPng(raw []byte, colors jsonx.Value) error {
	if err := require(len(raw) >= 8 && raw[0] == 137 && raw[1] == 80 && raw[2] == 78 && raw[3] == 71 && raw[4] == 13 && raw[5] == 10 && raw[6] == 26 && raw[7] == 10, "invalid PNG signature"); err != nil {
		return err
	}
	pos := 8
	var tags []string
	var compressed []byte
	width := 0
	height := 0
	for pos < len(raw) {
		if err := require(pos+12 <= len(raw), "truncated PNG chunk"); err != nil {
			return err
		}
		size := renderU32be(raw, pos)
		kind := rt.Lossy(raw[pos+4 : pos+8])
		end := pos + 8 + size
		if err := require(end+4 <= len(raw), "truncated PNG payload"); err != nil {
			return err
		}
		crc := renderU32be(raw, end)
		if err := require(int(crc32.ChecksumIEEE(raw[pos+4:end])) == crc, "PNG checksum mismatch for "+kind); err != nil {
			return err
		}
		tags = append(tags, kind)
		if kind == "IHDR" {
			if err := require(size == 13, "invalid IHDR length"); err != nil {
				return err
			}
			width = renderU32be(raw, pos+8)
			height = renderU32be(raw, pos+12)
			if err := require(raw[pos+16] == 8 && raw[pos+17] == 2, "unexpected PNG format"); err != nil {
				return err
			}
		} else if kind == "IDAT" {
			for i := range size {
				compressed = append(compressed, raw[pos+8+i])
			}
		}
		pos = end + 4
		if kind == "IEND" {
			if err := require(pos == len(raw), "data after PNG end"); err != nil {
				return err
			}
		}
	}
	if err := require(rt.Equal(tags, []string{"IHDR", "IDAT", "IEND"}), "unexpected PNG chunks "+jsonx.Encode(tags)); err != nil {
		return err
	}
	if err := require(width == 1280 && height == 640, "unexpected PNG dimensions"); err != nil {
		return err
	}
	stride := 1 + 3*1280
	pixels, err := codec.Unzlib(compressed, codec.Limits{MaxOut: stride*640 + 1})
	if err != nil {
		return Failure{Message: "invalid PNG zlib stream"}
	}
	if err := require(len(pixels) == stride*640, "unexpected PNG pixel length"); err != nil {
		return err
	}
	for y := range 640 {
		if err := require(pixels[y*stride] == 0, "PNG row filter is not zero"); err != nil {
			return err
		}
	}
	samples := []rt.Tuple3[int, int, string]{rt.Tuple3[int, int, string]{A: 0, B: 0, C: "background"}, rt.Tuple3[int, int, string]{A: 64, B: 70, C: "accent"}, rt.Tuple3[int, int, string]{A: 64, B: 498, C: "surface"}}
	for _, item := range samples {
		v, err := field(colors, "colors")
		if err != nil {
			return err
		}
		v2, err := field(v, item.C)
		if err != nil {
			return err
		}
		color := rt.AsciiLower(rt.Or(v2.AsString(), ""))
		at := item.B*stride + 1 + item.A*3
		actual := "#" + hex.EncodeToString(pixels[at:at+3])
		if err := require(actual == color, "PNG "+item.C+" pixel mismatch: "+actual+" vs "+color); err != nil {
			return err
		}
	}
	return nil
}

func renderConfig(h *Host, local GitFixture, folder, spec string) error {
	dir := join(local.Repo, folder)
	if err := h.Fs.MakeDirAll(dir); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(dir, "brand.json"), spec); err != nil {
		return err
	}
	for _, name := range []string{"logo.svg", "icon.svg"} {
		if err := h.Fs.WriteText(join(dir, name), "<svg xmlns=\"http://www.w3.org/2000/svg\"/>\n"); err != nil {
			return err
		}
	}
	return nil
}

func renderRun(h *Host, report *RenderReport, local GitFixture, exe string, args []string, alias, plain bool, status byte) (jsonx.Value, error) {
	var argv []string
	if alias {
		argv = append(argv, "dev")
	}
	argv = append(argv, "media")
	for _, arg := range args {
		argv = append(argv, arg)
	}
	if !plain {
		argv = append(argv, "--json")
	}
	r, err := isolatedRun(h, exe, argv, local.Repo, local.Env, 30000000000)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(r.Status == status, "media "+jsonx.Encode(argv)+": "+strconv.Itoa(int(r.Status))+" "+r.Out+" "+r.Err); err != nil {
		return jsonx.Value{}, err
	}
	report.Records = append(report.Records, r.Out)
	report.Records = append(report.Records, r.Err)
	if plain {
		v, err := parse(jsonx.Encode(r.Out))
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}
	if rt.Trim(r.Out) == "" {
		v2, err := parse("null")
		if err != nil {
			return jsonx.Value{}, err
		}
		return v2, nil
	}
	v3, err := parse(r.Out)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v3, nil
}

func renderCase(h *Host, report *RenderReport, local GitFixture, exe string, spec jsonx.Value, args []string, alias, plain bool) error {
	output, err := renderRun(h, report, local, exe, args, alias, plain, 0)
	if err != nil {
		return err
	}
	var paths []string
	if plain {
		for _, line := range rt.Split(rt.Trim(rt.Or(output.AsString(), "")), "\n") {
			if !(line == "") {
				paths = append(paths, rt.Replace(line, "\r", ""))
			}
		}
	} else {
		v, err := field(output, "rendered")
		if err != nil {
			return err
		}
		values, err := arrayOf(v)
		if err != nil {
			return err
		}
		for i := range len(values) {
			paths = append(paths, rt.Or(values[i].AsString(), ""))
		}
	}
	var names []string
	for _, path := range paths {
		v2, _ := rt.FileNameIn(rt.HostFlavor(), path)
		names = append(names, v2)
	}
	if err := require(rt.Equal(names, renderFiles), "unexpected rendered files "+jsonx.Encode(names)); err != nil {
		return err
	}
	imageDir := join(local.Repo, "docs/images")
	var entries []string
	v2, err := h.Fs.List(imageDir)
	if err != nil {
		return err
	}
	for _, entry := range v2 {
		entries = append(entries, entry.Name)
	}
	rt.Sort(entries)
	expectedNames := slices.Clone(renderFiles)
	rt.Sort(expectedNames)
	if err := require(rt.Equal(entries, expectedNames), "unexpected image directory"); err != nil {
		return err
	}
	v3, err := field(spec, "slug")
	if err != nil {
		return err
	}
	slug := rt.Or(v3.AsString(), "")
	v4, err := field(spec, "colors")
	if err != nil {
		return err
	}
	v5, err := field(v4, "background")
	if err != nil {
		return err
	}
	background := rt.Or(v5.AsString(), "")
	v6, err := field(spec, "botTrigger")
	if err != nil {
		return err
	}
	trigger := rt.Or(v6.AsString(), "")
	for i := range 3 {
		text, err := h.Fs.ReadText(join(imageDir, renderFiles[i]))
		if err != nil {
			return Failure{Message: "missing rendered SVG"}
		}
		if err := require(strings.Contains(text, "viewBox=\"0 0 1200 "+strconv.Itoa(renderHeights[i])+"\""), "wrong SVG viewBox"); err != nil {
			return err
		}
		if err := require(strings.Contains(text, slug) && strings.Contains(text, background), "wrong SVG brand content"); err != nil {
			return err
		}
		if err := require(strings.HasSuffix(text, "</svg>\n"), "SVG missing final newline"); err != nil {
			return err
		}
		report.Outputs = append(report.Outputs, hex.EncodeToString([]byte(text)))
		if i == 0 {
			if err := require(strings.Contains(text, slug+"-&lt;login&gt;"), "missing login escape"); err != nil {
				return err
			}
		}
		if i == 2 {
			if err := require(strings.Contains(text, "Trigger: "+trigger), "missing issue trigger"); err != nil {
				return err
			}
		}
	}
	png, err := h.Fs.Read(join(imageDir, "og.png"))
	if err != nil {
		return err
	}
	if err := renderPng(png, spec); err != nil {
		return err
	}
	report.Outputs = append(report.Outputs, hex.EncodeToString(png))
	return nil
}

func renderScenario(h *Host, local GitFixture, exe string) (RenderReport, error) {
	report := RenderReport{}
	help, err := renderRun(h, &report, local, exe, []string{"--help"}, false, true, 0)
	if err != nil {
		return RenderReport{}, err
	}
	if err := require(strings.Contains(rt.Or(help.AsString(), ""), "Usage:"), "media help missing usage"); err != nil {
		return RenderReport{}, err
	}
	if err := renderConfig(h, local, "brand", rt.Replace(renderBrand, `"accent":"#0022ee"`, `"accent":"red"`)); err != nil {
		return RenderReport{}, err
	}
	root := []string{"--root", local.Repo}
	if _, err := renderRun(h, &report, local, exe, root, false, false, 2); err != nil {
		return RenderReport{}, err
	}
	if err := renderConfig(h, local, "brand", rt.Replace(renderBrand, `"logo":"logo.svg"`, `"logo":"missing.svg"`)); err != nil {
		return RenderReport{}, err
	}
	if _, err := renderRun(h, &report, local, exe, root, true, false, 2); err != nil {
		return RenderReport{}, err
	}
	if err := renderConfig(h, local, "brand", renderBrand); err != nil {
		return RenderReport{}, err
	}
	if err := renderConfig(h, local, "custom brand", renderCustom); err != nil {
		return RenderReport{}, err
	}
	brand, err := parse(renderBrand)
	if err != nil {
		return RenderReport{}, err
	}
	custom, err := parse(renderCustom)
	if err != nil {
		return RenderReport{}, err
	}
	if err := renderCase(h, &report, local, exe, brand, root, false, false); err != nil {
		return RenderReport{}, err
	}
	standard := slices.Clone(report.Outputs)
	if err := renderCase(h, &report, local, exe, brand, []string{"--own-run"}, true, true); err != nil {
		return RenderReport{}, err
	}
	ownStart := len(standard)
	for i := range 3 {
		if err := require(standard[i] == report.Outputs[ownStart+i], "standard and own SVG differ at "+strconv.Itoa(i)); err != nil {
			return RenderReport{}, err
		}
	}
	if err := require(standard[3] != report.Outputs[ownStart+3], "standard and own PNG unexpectedly match"); err != nil {
		return RenderReport{}, err
	}
	customPath := join(local.Repo, "custom brand/brand.json")
	if err := renderCase(h, &report, local, exe, custom, []string{"--root", local.Repo, "--brand", customPath}, true, false); err != nil {
		return RenderReport{}, err
	}
	alternateStart := ownStart + 4
	for i := range 4 {
		if err := require(standard[i] != report.Outputs[alternateStart+i], "standard and alternate media unexpectedly match at "+strconv.Itoa(i)); err != nil {
			return RenderReport{}, err
		}
	}
	if err := renderCase(h, &report, local, exe, custom, []string{"--root", local.Repo, "--brand", customPath, "--own-run"}, false, false); err != nil {
		return RenderReport{}, err
	}
	alternateOwnStart := alternateStart + 4
	if err := require(report.Outputs[alternateStart+3] != report.Outputs[alternateOwnStart+3], "alternate PNG unexpectedly matches own run"); err != nil {
		return RenderReport{}, err
	}
	if err := renderCase(h, &report, local, exe, brand, root, false, false); err != nil {
		return RenderReport{}, err
	}
	rerunStart := alternateOwnStart + 4
	for i := range 4 {
		if err := require(standard[i] == report.Outputs[rerunStart+i], "rerun media differs at "+strconv.Itoa(i)); err != nil {
			return RenderReport{}, err
		}
	}
	return report, nil
}

func renderSuite(h *Host, pair Pair, base string) error {
	referenceHome, err := fixture(h, base, "reference")
	if err != nil {
		return err
	}
	v, err := gitFixture(h, referenceHome)
	if err != nil {
		return err
	}
	reference, err := renderScenario(h, v, pair.Reference)
	if err != nil {
		return err
	}
	if err := h.Fs.Rename(referenceHome, join(base, "archive")); err != nil {
		return err
	}
	candidateHome, err := fixture(h, base, "reference")
	if err != nil {
		return err
	}
	v2, err := gitFixture(h, candidateHome)
	if err != nil {
		return err
	}
	candidate, err := renderScenario(h, v2, pair.Candidate)
	if err != nil {
		return err
	}
	if err := require(rt.Equal(reference.Records, candidate.Records), "media command records differ"); err != nil {
		return err
	}
	if err := require(rt.Equal(reference.Outputs, candidate.Outputs), "media rendered bytes differ"); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: media SVG and PNG rendering\n")); err != nil {
		return err
	}
	return nil
}
