package main

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func agyWriteJSON(h *Host, path, value string) error {
	if result := rt.Try(rt.ParentPathIn(rt.HostFlavor(), path)); result.Err == nil {
		if err := h.Fs.MakeDirAll(result.Value); err != nil {
			return err
		}
	}
	if err := h.Fs.WriteText(path, value); err != nil {
		return err
	}
	return nil
}

func agyCompare(h *Host, pair Pair, args []string, repo string, env []string, expectedStatus byte) (jsonx.Value, error) {
	expected, err := isolatedRun(h, pair.Reference, args, repo, env, 15000000000)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(expected.Status == expectedStatus, "reference "+args[0]+" status "+strconv.Itoa(int(expected.Status))+": "+expected.Err+" "+expected.Out); err != nil {
		return jsonx.Value{}, err
	}
	actual, err := isolatedRun(h, pair.Candidate, args, repo, env, 15000000000)
	if err != nil {
		return jsonx.Value{}, err
	}
	doc, err := parse(expected.Out)
	if err != nil {
		return jsonx.Value{}, err
	}
	ok := actual.Status == expectedStatus && actual.Err == expected.Err
	if ok {
		v, err := parse(actual.Out)
		if err != nil {
			return jsonx.Value{}, err
		}
		ok = equivalent(v, doc)
	}
	if err := require(ok, "check-agy mismatch: "+actual.Out); err != nil {
		return jsonx.Value{}, err
	}
	return doc, nil
}

func agy(h *Host, pair Pair, base string) error {
	home := join(base, "home")
	repo := join(home, "repo")
	bin := join(base, "bin")
	if err := h.Fs.MakeDirAll(repo); err != nil {
		return err
	}
	if err := h.Fs.MakeDirAll(bin); err != nil {
		return err
	}
	env := isolatedEnv(h, base, home, bin)
	suffix := sys.ExeSuffix
	config := join(home, ".gemini/config")
	plugin := join(config, "plugins/deepmodebot")
	dmbPath := join(bin, "dmb"+suffix)
	agyPath := join(bin, "agy"+suffix)
	if _, err := h.Fs.CopyFile(pair.Reference, dmbPath); err != nil {
		return err
	}
	help, err := isolatedRun(h, pair.Reference, []string{"check-agy", "--help"}, repo, env, 15000000000)
	if err != nil {
		return err
	}
	if err := require(help.Status == 0, "check-agy help failed: "+help.Err); err != nil {
		return err
	}
	v, err := isolatedRun(h, pair.Candidate, []string{"check-agy", "--help"}, repo, env, 15000000000)
	if err != nil {
		return err
	}
	if err := same("check-agy help", v, help); err != nil {
		return err
	}
	args := []string{"check-agy", "--home", home, "--workspace", repo, "--json"}
	initial, err := agyCompare(h, pair, args, repo, env, 1)
	if err != nil {
		return err
	}
	errorsValue, ok := initial.Get("errors")
	if !ok {
		return Failure{Message: "initial report has no errors"}
	}
	if !errorsValue.IsList() {
		return Failure{Message: "expected error list"}
	}
	errorsList := errorsValue.Items()
	if err := require(len(errorsList) == 3, "expected three initial check-agy errors"); err != nil {
		return err
	}
	if err := agyWriteJSON(h, join(home, ".gemini/antigravity-cli/settings.json"), "{}"); err != nil {
		return err
	}
	if err := agyWriteJSON(h, join(plugin, ".antigravity-plugin/plugin.json"), `{"name":"local","version":"1"}`); err != nil {
		return err
	}
	if err := agyWriteJSON(h, join(plugin, "hooks.json"), "{}"); err != nil {
		return err
	}
	if err := agyWriteJSON(h, join(config, "mcp_config.json"), `{"mcpServers":{"shared":{},"global":{}}}`); err != nil {
		return err
	}
	if err := agyWriteJSON(h, join(repo, ".agents/mcp_config.json"), `{"mcpServers":{"shared":{},"local":{}}}`); err != nil {
		return err
	}
	valid, err := agyCompare(h, pair, args, repo, env, 0)
	if err != nil {
		return err
	}
	v2, ok2 := valid.Get("ok")
	if !ok2 {
		v2 = jsonx.Value{}
	}
	if err := require(rt.Equal(v2.AsBool(), new(true)), "valid check-agy report is not ok"); err != nil {
		return err
	}
	v3, err := field(valid, "workspace_mcp_servers")
	if err != nil {
		return err
	}
	v4, err := parse(`["local","shared"]`)
	if err != nil {
		return err
	}
	if err := require(equivalent(v3, v4), "workspace MCP ordering changed"); err != nil {
		return err
	}
	v5, err := field(valid, "warnings")
	if err != nil {
		return err
	}
	if !v5.IsList() {
		return Failure{Message: "expected warnings"}
	}
	items := v5.Items()
	if err := require(len(items) > 0, "expected MCP shadow warning"); err != nil {
		return err
	}
	last := rt.Or(items[len(items)-1].AsString(), "")
	if err := require(strings.Contains(last, "shadowed"), "expected shadowed MCP warning"); err != nil {
		return err
	}
	dev, err := isolatedRun(h, pair.Reference, []string{"dev", "check-agy"}, repo, env, 15000000000)
	if err != nil {
		return err
	}
	if err := require(dev.Status == 0, "reference dev check-agy failed"); err != nil {
		return err
	}
	v6, err := isolatedRun(h, pair.Candidate, []string{"dev", "check-agy"}, repo, env, 15000000000)
	if err != nil {
		return err
	}
	if err := same("dev check-agy", v6, dev); err != nil {
		return err
	}
	if err := agyWriteJSON(h, join(plugin, "hooks/hooks.json"), "[]"); err != nil {
		return err
	}
	invalid, err := agyCompare(h, pair, args, repo, env, 1)
	if err != nil {
		return err
	}
	v7, ok3 := invalid.Get("hooks_valid")
	if !ok3 {
		v7 = jsonx.Value{}
	}
	if err := require(rt.Equal(v7.AsBool(), new(false)), "invalid nested hooks were accepted"); err != nil {
		return err
	}
	if _, err := h.Fs.CopyFile(pair.Reference, agyPath); err != nil {
		return err
	}
	withAgy, err := agyCompare(h, pair, args, repo, env, 1)
	if err != nil {
		return err
	}
	v8, err := field(withAgy, "agy_version")
	if err != nil {
		return err
	}
	if err := require(rt.Or(v8.AsString(), "") != "", "agy version was not reported"); err != nil {
		return err
	}
	return nil
}
