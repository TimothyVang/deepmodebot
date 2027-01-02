package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_BrandManifest_BrandManifestsPreservePluginSettingsMetadataAndNonObjectMarketplaceEntries(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	d := BrandSpec{
		Name:           "Example",
		DisplayName:    "Example Tools",
		Slug:           "demo",
		CommandName:    "go",
		MainSkillName:  "inspect",
		StackSkillName: "stack",
		EnvPrefix:      "DEMO",
		BotTrigger:     "@demo",
		Tagline:        "A local fixture",
		Description:    "Review tools",
		Author:         BrandAuthor{Name: "Demo Team", URL: "https://example.org/team"},
		Homepage:       "https://example.org/",
		Repo:           "owner/demo",
		SupportUrl:     "https://example.org/help",
		Logo:           "logo.svg",
		Favicon:        "favicon.svg",
		Colors:         BrandColors{Primary: "#123456", Accent: "#aabbcc", Background: "#000000", Surface: "#000000", Text: "#ffffff", Muted: "#aaaaaa"},
	}
	root := "/out"
	claude := "/out/plugins/demo/.claude-plugin/plugin.json"
	agy := "/out/plugins/demo/.antigravity-plugin/plugin.json"
	runtimeValue := "/out/plugins/demo/skills/inspect/assets/github-app/brand.json"
	market := "/out/.omp-plugin/marketplace.json"
	broken := "/out/.claude-plugin/marketplace.json"
	for _, file := range []string{claude, agy, runtimeValue} {
		if err := setupWrite(h, file, `{"name":"old","version":"1","other":true}`); err != nil {
			t.Fatal(err)
		}
	}
	if err := setupWrite(h, market, `{"metadata":{"version":"1"},"plugins":[{"source":"old","extra":true},7]}`); err != nil {
		t.Fatal(err)
	}
	if err := setupWrite(h, broken, "invalid"); err != nil {
		t.Fatal(err)
	}
	if err := brandManifests(h, root, d); err != nil {
		t.Fatal(err)
	}
	v, err := h.Fs.ReadText(claude)
	if err != nil {
		t.Fatal(err)
	}
	plugin, err := jsonx.Parse(v)
	if err != nil {
		t.Fatal(err)
	}
	if !(boardDisplay(plugin, "name", "") == "demo" && boardDisplay(plugin, "version", "") == "1") {
		t.Fatal("assert failed: !(boardDisplay(plugin, \"name\", \"\") == \"demo\" && boardDisplay(plugin, \"version\", \"\") == \"1\")")
	}
	if boardDisplay(plugin, "repository", "") != "https://github.com/owner/demo" {
		t.Fatal("assert failed: boardDisplay(plugin, \"repository\", \"\") != \"https://github.com/owner/demo\"")
	}
	v2, ok := plugin.Get("author")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(v2, "url", "") != "https://example.org/team" {
		t.Fatal("assert failed: boardDisplay(v2, \"url\", \"\") != \"https://example.org/team\"")
	}
	if plugin.Lookup("displayName") != nil {
		t.Fatal("assert failed: plugin.Lookup(\"displayName\") != nil")
	}
	v3, err := h.Fs.ReadText(agy)
	if err != nil {
		t.Fatal(err)
	}
	v4, err := jsonx.Parse(v3)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v4, "displayName", "") != "Example Tools" {
		t.Fatal("assert failed: boardDisplay(v4, \"displayName\", \"\") != \"Example Tools\"")
	}
	v5, err := h.Fs.ReadText(runtimeValue)
	if err != nil {
		t.Fatal(err)
	}
	app, err := jsonx.Parse(v5)
	if err != nil {
		t.Fatal(err)
	}
	if !(boardDisplay(app, "mention", "") == "@demo" && boardDisplay(app, "autostartId", "") == "demo-bot") {
		t.Fatal("assert failed: !(boardDisplay(app, \"mention\", \"\") == \"@demo\" && boardDisplay(app, \"autostartId\", \"\") == \"demo-bot\")")
	}
	if !(boardDisplay(app, "repoConfigFile", "") == ".demo.json" && boardDisplay(app, "branchPrefix", "") == "demo") {
		t.Fatal("assert failed: !(boardDisplay(app, \"repoConfigFile\", \"\") == \".demo.json\" && boardDisplay(app, \"branchPrefix\", \"\") == \"demo\")")
	}
	v6, err := h.Fs.ReadText(market)
	if err != nil {
		t.Fatal(err)
	}
	mp, err := jsonx.Parse(v6)
	if err != nil {
		t.Fatal(err)
	}
	v7, ok2 := mp.Get("metadata")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(v7, "description", "") != "Example: A local fixture" {
		t.Fatal("assert failed: boardDisplay(v7, \"description\", \"\") != \"Example: A local fixture\"")
	}
	v8, ok3 := mp.Get("owner")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(v8, "name", "") != "Demo Team" {
		t.Fatal("assert failed: boardDisplay(v8, \"name\", \"\") != \"Demo Team\"")
	}
	plugins := rulesRows(mp, "plugins")
	if !(len(plugins) == 2 && rt.Equal(plugins[1].AsInt64(), new(int64(7)))) {
		t.Fatal("assert failed: !(len(plugins) == 2 && rt.Equal(plugins[1].AsInt64(), new(int64(7))))")
	}
	if !(boardDisplay(plugins[0], "source", "") == "./plugins/demo" && mcpBool(plugins[0], "extra")) {
		t.Fatal("assert failed: !(boardDisplay(plugins[0], \"source\", \"\") == \"./plugins/demo\" && mcpBool(plugins[0], \"extra\"))")
	}
	v9, err := h.Fs.ReadText(broken)
	if err != nil {
		t.Fatal(err)
	}
	if v9 != "invalid" {
		t.Fatal("assert failed: v9 != \"invalid\"")
	}
	if err := h.Fs.Symlink("/out/.omp-plugin/marketplace.json", "/out/README.md"); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(brandManifests(h, root, d)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(brandManifests(h, root, d)).Err == nil")
	}
}

func Test_BrandManifest_BrandREADMEConvertsOriginalRunClaimsToIllustrativeExamplesExactlyOnce(t *testing.T) {
	raw := `![Old](docs/images/pr-19-thread.gif)
A real run, not a mock-up: old

**Has it merged a real PR on its own?** Yes

![A real run of install](sample.gif)
`
	expected := "![" + brandDemoAlt + "](docs/images/how-it-works.gif)\n" + brandDemoCaption + "\n\n![Example output of install](sample.gif)\n"
	if brandExampleReadme(raw) != expected {
		t.Fatal("assert failed: brandExampleReadme(raw) != expected")
	}
	if brandExampleReadme(expected) != expected {
		t.Fatal("assert failed: brandExampleReadme(expected) != expected")
	}
}

func Test_BrandManifest_BrandCastReplacesLoginIdentifiersAndPreservesTerminalEscapeSequences(t *testing.T) {
	for _, cmd := range []string{"install.py", "dmb github-app install"} {
		text := `{"title": "` + cmd + " --check (real run)\"}\n[0,\"o\",\"gh logged in as sample\\r\\n[ok] app old-sample already configured\\r\\ninstalled on sample\\r\\n\"]"
		expected := `{"title": "` + cmd + " --check (example output)\"}\n[0,\"o\",\"gh logged in as <login>\\r\\n[ok] app demo-<login> already configured\\r\\ninstalled on <login>\\r\\n\"]"
		if brandExampleCast(text, "demo") != expected {
			t.Fatal("assert failed: brandExampleCast(text, \"demo\") != expected")
		}
		if brandExampleCast(expected, "demo") != expected {
			t.Fatal("assert failed: brandExampleCast(expected, \"demo\") != expected")
		}
	}
}
