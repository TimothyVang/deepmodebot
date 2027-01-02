package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_OmpResolve_SkillURIDiscoveryPrefersWorkspaceDeclarationsAndContainsTraversal(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	h.Fs = sys.NewMemFs()
	h.Env.Set("HOME", "/home")
	h.Env.Set("PLUGIN_ROOT", "/plugin")
	if err := h.Fs.MakeDirAll("/repo/.git"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/src"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/.omp/skills/one/docs"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/plugin/skills/alias"); err != nil {
		t.Fatal(err)
	}
	file := "---\r\nname: 'alias'\r\ndescription: \"first: line\"\r\n  name: ignored\r\n---\r\ntext"
	if err := h.Fs.WriteText("/repo/.omp/skills/one/SKILL.md", file); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/plugin/skills/alias/SKILL.md", "shadowed"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.omp/skills/one/docs/info.txt", "info"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/plugin/skills/alias", "/repo/.omp/skills/one/out"); err != nil {
		t.Fatal(err)
	}
	root := resolveSkillUri(h, "SKILL://alias", "/repo/src")
	if !(root.Content == file && root.Source == "workspace-.omp") {
		t.Fatal("assert failed: !(root.Content == file && root.Source == \"workspace-.omp\")")
	}
	v, ok := skillFrontmatter(file).Get("description")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != "first: line" {
		t.Fatal("assert failed: v != \"first: line\"")
	}
	if resolveSkillUri(h, "skill://alias/docs\\info.txt", "/repo").Content != "info" {
		t.Fatal("assert failed: resolveSkillUri(h, \"skill://alias/docs\\\\info.txt\", \"/repo\").Content != \"info\"")
	}
	if !rt.Equal(resolveSkillUri(h, "skill://alias/docs", "/repo").Entries, new([]string{"info.txt"})) {
		t.Fatal("assert failed: !rt.Equal(resolveSkillUri(h, \"skill://alias/docs\", \"/repo\").Entries, new([]string{\"info.txt\"}))")
	}
	if !strings.Contains(resolveSkillUri(h, "skill://alias/out/SKILL.md", "/repo").Error, "traversal") {
		t.Fatal("assert failed: !strings.Contains(resolveSkillUri(h, \"skill://alias/out/SKILL.md\", \"/repo\").Error, \"traversal\")")
	}
	if !strings.Contains(resolveSkillUri(h, "skill://alias/..\\other", "/repo").Error, "traversal") {
		t.Fatal("assert failed: !strings.Contains(resolveSkillUri(h, \"skill://alias/..\\\\other\", \"/repo\").Error, \"traversal\")")
	}
	if !strings.Contains(resolveSkillUri(h, "skill://alias/C:/bad", "/repo").Error, "relative") {
		t.Fatal("assert failed: !strings.Contains(resolveSkillUri(h, \"skill://alias/C:/bad\", \"/repo\").Error, \"relative\")")
	}
	if !rt.Equal(resolveSkillUri(h, "skill://missing", "/repo").AvailableSkills, new([]string{"alias"})) {
		t.Fatal("assert failed: !rt.Equal(resolveSkillUri(h, \"skill://missing\", \"/repo\").AvailableSkills, new([]string{\"alias\"}))")
	}
	if resolveSkillUri(h, "skill://alias", "").Content != "shadowed" {
		t.Fatal("assert failed: resolveSkillUri(h, \"skill://alias\", \"\").Content != \"shadowed\"")
	}
}

func Test_OmpResolve_MCPServerSummariesExposeKeysOnlyAndRespectWorkspacePrecedence(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	h.Fs = sys.NewMemFs()
	h.Env.Set("HOME", "/home")
	if err := h.Fs.MakeDirAll("/repo/.omp"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.omp/mcp.json", `{"mcpServers":{"a":{"url":"private","headers":{"Auth":"private"},"disabled":"yes","env":{"API":"private"}}}}`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.mcp.json", `{"servers":{"a":{"command":"private"},"b":{"command":"private","args":["private"]}}}`); err != nil {
		t.Fatal(err)
	}
	servers := inspectMcpServers(h, "/repo")
	if !(len(servers) == 2 && !strings.Contains(jsonx.Encode(servers), "private")) {
		t.Fatal("assert failed: !(len(servers) == 2 && !strings.Contains(jsonx.Encode(servers), \"private\"))")
	}
	if !(streamString(servers[0], []string{"transport"}) == "http" && mcpBool(servers[0], "disabled")) {
		t.Fatal("assert failed: !(streamString(servers[0], []string{\"transport\"}) == \"http\" && mcpBool(servers[0], \"disabled\"))")
	}
	if !(strings.Contains(servers[0].Encode(), "Auth") && strings.Contains(servers[0].Encode(), "API")) {
		t.Fatal("assert failed: !(strings.Contains(servers[0].Encode(), \"Auth\") && strings.Contains(servers[0].Encode(), \"API\"))")
	}
	if streamString(servers[1], []string{"transport"}) != "stdio" {
		t.Fatal("assert failed: streamString(servers[1], []string{\"transport\"}) != \"stdio\"")
	}
}

func Test_OmpResolve_SkillResolverBoundsOversizedFilesAndFindsScopedAndMarketplacePlugins(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	h.Fs = sys.NewMemFs()
	h.Env.Set("HOME", "/home")
	h.Env.Set("PLUGIN_ROOT", "/plugin")
	if err := h.Fs.MakeDirAll("/home/.omp/plugins/node_modules/@org/mod/skills/scoped"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/home/.omp/plugins/node_modules/@org/mod/skills/scoped/SKILL.md", "ok"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/market/skills/large"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/home/.omp/plugins/installed_plugins.json", `{"plugins":{"example":[{"installPath":"/market"}]}}`); err != nil {
		t.Fatal(err)
	}
	payload := "a"
	for range 21 {
		payload = payload + payload
	}
	if err := h.Fs.WriteText("/market/skills/large/SKILL.md", payload+"!"); err != nil {
		t.Fatal(err)
	}
	if resolveSkillUri(h, "skill://scoped", "").Source != "omp-node_modules:@org/mod" {
		t.Fatal("assert failed: resolveSkillUri(h, \"skill://scoped\", \"\").Source != \"omp-node_modules:@org/mod\"")
	}
	oversized := resolveSkillUri(h, "skill://large", "")
	if !strings.Contains(oversized.Error, "maximum size of 2097152 bytes") {
		t.Fatal("assert failed: !strings.Contains(oversized.Error, \"maximum size of 2097152 bytes\")")
	}
	if !mcpBool(ompUriResponse(oversized), "isError") {
		t.Fatal("assert failed: !mcpBool(ompUriResponse(oversized), \"isError\")")
	}
	summary := ompSummary(h, "", jsonx.Encode(OmpCliStatus{}))
	if !strings.Contains(summary.Encode(), "omp-marketplace:example") {
		t.Fatal("assert failed: !strings.Contains(summary.Encode(), \"omp-marketplace:example\")")
	}
	if !strings.Contains(summary.Encode(), "omp-node_modules:@org/mod") {
		t.Fatal("assert failed: !strings.Contains(summary.Encode(), \"omp-node_modules:@org/mod\")")
	}
}
