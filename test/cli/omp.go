package main

import (
	"math"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const ompMarkdown string = `---
name: local-sample
description: Fixture skill
---
Hello
`

const ompMeta string = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}`

func rpc(id string, method, params string) string {
	var tag string
	if id == "" {
		tag = ""
	} else {
		tag = "\"id\":" + id + ","
	}
	return `{"jsonrpc":"2.0",` + tag + `"method":"` + method + `","params":` + params + "}\n"
}

func toolCall(id string, name, args string) string {
	return rpc(id, "tools/call", `{"name":"`+name+`","arguments":`+args+"}")
}

func orderReplies(ids []jsonx.Value, raw string) ([]jsonx.Value, error) {
	var messages []jsonx.Value
	for _, line := range rt.Split(raw, "\n") {
		if !(rt.Trim(line) == "") {
			v, err := parse(line)
			if err != nil {
				return nil, err
			}
			messages = append(messages, v)
		}
	}
	if err := require(len(messages) == len(ids), "unexpected number of MCP replies"); err != nil {
		return nil, err
	}
	var ordered []jsonx.Value
	for _, id := range ids {
		found := false
		for _, msg := range messages {
			v, err := field(msg, "id")
			if err != nil {
				return nil, err
			}
			if !rt.Equal(v, id) {
				continue
			}
			ok := !found
			if ok {
				v2, err := field(msg, "jsonrpc")
				if err != nil {
					return nil, err
				}
				ok = rt.Equal(v2.AsString(), new("2.0"))
			}
			if err := require(ok, "duplicate ID or invalid JSON-RPC version"); err != nil {
				return nil, err
			}
			ordered = append(ordered, msg)
			found = true
		}
		if err := require(found, "missing MCP reply for "+id.Encode()); err != nil {
			return nil, err
		}
	}
	return ordered, nil
}

func ompBatch(h *Host, pair Pair, local GitFixture, requests []string) ([]jsonx.Value, error) {
	var ids []jsonx.Value
	for _, request := range requests {
		doc, err := parse(request)
		if err != nil {
			return nil, err
		}
		id, ok := doc.Get("id")
		if !ok {
			continue
		}
		ids = append(ids, id)
	}
	input := strings.Join(requests, "")
	v, err := inputRun(h, local, pair.Reference, []string{"mcp", "omp"}, input, 30000000000)
	if err != nil {
		return nil, err
	}
	v2, err := success(v)
	if err != nil {
		return nil, err
	}
	expected, err := orderReplies(ids, v2)
	if err != nil {
		return nil, err
	}
	v3, err := inputRun(h, local, pair.Candidate, []string{"mcp", "omp"}, input, 30000000000)
	if err != nil {
		return nil, err
	}
	v4, err := success(v3)
	if err != nil {
		return nil, err
	}
	actual, err := orderReplies(ids, v4)
	if err != nil {
		return nil, err
	}
	for i := range len(ids) {
		if err := require(equivalent(actual[i], expected[i]), "MCP mismatch for "+ids[i].Encode()+": "+actual[i].Encode()+" vs "+expected[i].Encode()); err != nil {
			return nil, err
		}
	}
	return actual, nil
}

func rpcResult(reply jsonx.Value) (jsonx.Value, error) {
	v, err := field(reply, "result")
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func ompText(reply jsonx.Value) (string, error) {
	v, err := rpcResult(reply)
	if err != nil {
		return "", err
	}
	v2, err := firstOf(v, "content")
	if err != nil {
		return "", err
	}
	v3, err := field(v2, "text")
	if err != nil {
		return "", err
	}
	found := v3.AsString()
	if found == nil {
		return "", Failure{Message: "missing MCP text"}
	}
	return *found, nil
}

func ompHandshake(h *Host, pair Pair, local GitFixture) error {
	replies, err := ompBatch(h, pair, local, []string{rpc("1", "initialize", `{"protocolVersion":"2025-03-26"}`), rpc("", "notifications/initialized", "{}"), rpc("2", "tools/list", "{}"), rpc("3", "server/discover", "{}"), rpc("4", "tools/list", "{"+ompMeta+"}"), rpc("5", "ping", "{}"), rpc("6", "prompts/list", "{}")})
	if err != nil {
		return err
	}
	v, err := rpcResult(replies[0])
	if err != nil {
		return err
	}
	v2, err := field(v, "protocolVersion")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v2.AsString(), new("2025-03-26")), "wrong negotiation"); err != nil {
		return err
	}
	v3, err := rpcResult(replies[1])
	if err != nil {
		return err
	}
	tools, err := field(v3, "tools")
	if err != nil {
		return err
	}
	list, err := arrayOf(tools)
	if err != nil {
		return err
	}
	if err := require(len(list) == 3, "expected three OMP tools"); err != nil {
		return err
	}
	for _, name := range []string{"omp_resolve", "omp_run", "omp_task"} {
		found := false
		for i := range len(list) {
			v4, err := field(list[i], "name")
			if err != nil {
				return err
			}
			if rt.Equal(v4.AsString(), new(name)) {
				v5, err := field(list[i], "inputSchema")
				if err != nil {
					return err
				}
				v6, err := field(v5, "type")
				if err != nil {
					return err
				}
				if err := require(rt.Equal(v6.AsString(), new("object")), "missing object schema"); err != nil {
					return err
				}
				found = true
			}
		}
		if err := require(found, "missing tool "+name); err != nil {
			return err
		}
	}
	for i := 2; i < 4; i++ {
		v4, err := rpcResult(replies[i])
		if err != nil {
			return err
		}
		v5, err := field(v4, "resultType")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v5.AsString(), new("result")), "missing modern result type"); err != nil {
			return err
		}
	}
	v4, err := rpcResult(replies[3])
	if err != nil {
		return err
	}
	v5, err := field(v4, "tools")
	if err != nil {
		return err
	}
	if err := require(equivalent(v5, tools), "different tool schemas"); err != nil {
		return err
	}
	v6, err := rpcResult(replies[4])
	if err != nil {
		return err
	}
	v7, err := parse("{}")
	if err != nil {
		return err
	}
	ok := equivalent(v6, v7)
	if ok {
		v8, err := rpcResult(replies[5])
		if err != nil {
			return err
		}
		v9, err := field(v8, "prompts")
		if err != nil {
			return err
		}
		v10, err := parse("[]")
		if err != nil {
			return err
		}
		ok = equivalent(v9, v10)
	}
	if err := require(ok, "unexpected ping or prompts"); err != nil {
		return err
	}
	return nil
}

func ompErrors(h *Host, pair Pair, local GitFixture) error {
	cwd := jsonx.Encode(local.Repo)
	replies, err := ompBatch(h, pair, local, []string{rpc("1", "unknown", "{}"), toolCall("2", "unknown", "{}"), toolCall("3", "omp_run", "{\"cwd\":"+cwd+`,"prompt":" "}`), toolCall("4", "omp_run", "{\"cwd\":"+cwd+`,"prompt":"sample","role":"bad"}`), toolCall("5", "omp_task", `{"agent":"bad"}`), toolCall("6", "omp_run", "{\"cwd\":"+cwd+`,"prompt":"sample","tools":[false]}`), toolCall("7", "omp_run", "{\"cwd\":"+cwd+`,"prompt":"sample","thinking":"never"}`)})
	if err != nil {
		return err
	}
	v, err := field(replies[0], "error")
	if err != nil {
		return err
	}
	if err := count(v, "code", -32601); err != nil {
		return err
	}
	v2, err := field(replies[1], "error")
	if err != nil {
		return err
	}
	if err := count(v2, "code", -32602); err != nil {
		return err
	}
	for i := 2; i < 7; i++ {
		v3, err := rpcResult(replies[i])
		if err != nil {
			return err
		}
		v4, err := field(v3, "isError")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v4.AsBool(), new(true)), "bad tool arguments accepted"); err != nil {
			return err
		}
	}
	return nil
}

func ompResources(h *Host, pair Pair, local GitFixture) error {
	cwd := jsonx.Encode(local.Repo)
	replies, err := ompBatch(h, pair, local, []string{rpc("1", "resources/read", "{\"cwd\":"+cwd+`,"uri":"skill://local-sample"}`), rpc("2", "resources/read", "{\"cwd\":"+cwd+`,"uri":"skill://local-sample/docs",`+ompMeta+"}"), rpc("3", "resources/read", "{\"cwd\":"+cwd+`,"uri":"skill://missing"}`), rpc("4", "resources/read", "{}"), rpc("5", "ping", `{"_meta":{"io.modelcontextprotocol/protocolVersion":"unknown"}}`)})
	if err != nil {
		return err
	}
	v, err := rpcResult(replies[0])
	if err != nil {
		return err
	}
	file, err := firstOf(v, "contents")
	if err != nil {
		return err
	}
	v2, err := rpcResult(replies[1])
	if err != nil {
		return err
	}
	dir, err := firstOf(v2, "contents")
	if err != nil {
		return err
	}
	v3, err := field(file, "text")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v3.AsString(), new(ompMarkdown)), "wrong skill markdown"); err != nil {
		return err
	}
	v4, err := field(dir, "mimeType")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v4.AsString(), new("application/json")), "wrong directory type"); err != nil {
		return err
	}
	v5, err := field(dir, "text")
	if err != nil {
		return err
	}
	v6, err := parse(rt.Or(v5.AsString(), ""))
	if err != nil {
		return err
	}
	v7, err := field(v6, "entries")
	if err != nil {
		return err
	}
	v8, err := parse("[\"sample.md\"]")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v7, v8), "wrong directory entries"); err != nil {
		return err
	}
	v9, err := field(replies[2], "error")
	if err != nil {
		return err
	}
	if err := count(v9, "code", -32002); err != nil {
		return err
	}
	v10, err := field(replies[3], "error")
	if err != nil {
		return err
	}
	if err := count(v10, "code", -32602); err != nil {
		return err
	}
	v11, err := field(replies[4], "error")
	if err != nil {
		return err
	}
	if err := count(v11, "code", -32022); err != nil {
		return err
	}
	return nil
}

func ompResolve(h *Host, pair Pair, local GitFixture) error {
	cwd := jsonx.Encode(local.Repo)
	requests := []string{toolCall("1", "omp_resolve", "{\"cwd\":"+cwd+"}")}
	for _, uri := range []string{"local-sample", "local-sample/docs/sample.md", "local-sample/docs", "missing"} {
		requests = append(requests, toolCall(strconv.Itoa(len(requests)+1), "omp_resolve", "{\"cwd\":"+cwd+`,"uri":"skill://`+uri+"\"}"))
	}
	rows, err := ompBatch(h, pair, local, requests)
	if err != nil {
		return err
	}
	v, err := ompText(rows[0])
	if err != nil {
		return err
	}
	info, err := parse(v)
	if err != nil {
		return err
	}
	cli, err := field(info, "omp")
	if err != nil {
		return err
	}
	v2, err := field(cli, "available")
	if err != nil {
		return err
	}
	ok := rt.Equal(v2.AsBool(), new(true))
	if ok {
		v3, err := field(cli, "version")
		if err != nil {
			return err
		}
		ok = strings.Contains(rt.Or(v3.AsString(), ""), "1.2.3")
	}
	if err := require(ok, "OMP discovery failed"); err != nil {
		return err
	}
	if err := count(info, "skillsCount", 1); err != nil {
		return err
	}
	v4, err := firstOf(info, "skills")
	if err != nil {
		return err
	}
	v5, err := field(v4, "name")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v5.AsString(), new("local-sample")), "missing skill"); err != nil {
		return err
	}
	v6, err := firstOf(info, "mcpServers")
	if err != nil {
		return err
	}
	v7, err := field(v6, "name")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v7.AsString(), new("example")), "missing MCP server"); err != nil {
		return err
	}
	v8, err := ompText(rows[1])
	if err != nil {
		return err
	}
	ok2 := v8 == ompMarkdown
	if ok2 {
		v9, err := ompText(rows[2])
		if err != nil {
			return err
		}
		ok2 = v9 == "Local note\n"
	}
	if err := require(ok2, "wrong skill file"); err != nil {
		return err
	}
	v10, err := ompText(rows[3])
	if err != nil {
		return err
	}
	if err := require(strings.Contains(v10, "sample.md"), "missing directory entry"); err != nil {
		return err
	}
	v11, err := rpcResult(rows[4])
	if err != nil {
		return err
	}
	v12, err := field(v11, "isError")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v12.AsBool(), new(true)), "missing skill resolved"); err != nil {
		return err
	}
	return nil
}

func ompInvoke(h *Host, pair Pair, local GitFixture, name string, args, expected string) error {
	rows, err := ompBatch(h, pair, local, []string{toolCall("\"test\"", name, args)})
	if err != nil {
		return err
	}
	result, err := rpcResult(rows[0])
	if err != nil {
		return err
	}
	v, err := field(result, "isError")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v.AsBool(), new(false)), name+" failed: "+result.Encode()); err != nil {
		return err
	}
	v2, err := ompText(rows[0])
	if err != nil {
		return err
	}
	v3, err := parse(v2)
	if err != nil {
		return err
	}
	v4, err := parse(expected)
	if err != nil {
		return err
	}
	if err := require(equivalent(v3, v4), "unexpected "+name+" answer"); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: OMP " + name + " with local process\n")); err != nil {
		return err
	}
	return nil
}

func ompSuite(h *Host, pair Pair, base, program string) error {
	local, err := boardFixture(h, base, "omp")
	if err != nil {
		return err
	}
	tools, err := fixture(h, base, "tools")
	if err != nil {
		return err
	}
	omp := join(tools, "omp"+sys.ExeSuffix)
	if err := stageWorker(h, program, omp); err != nil {
		return err
	}
	local.Env = isolatedEnv(h, base, local.Home, tools)
	local.Env = append(local.Env, "OMP_BIN="+omp)
	local.Env = append(local.Env, "PI_CODING_AGENT_DIR="+join(local.Home, "agent"))
	local.Env = append(local.Env, "PLUGIN_ROOT="+join(local.Home, "plugin"))
	v, err := isolatedRun(h, omp, []string{"--version"}, local.Repo, local.Env, 15000000000)
	if err != nil {
		return err
	}
	v2, err := success(v)
	if err != nil {
		return err
	}
	if err := require(rt.Trim(v2) == "omp 1.2.3", "OMP fixture unavailable"); err != nil {
		return err
	}
	skill := join(local.Repo, ".omp/skills/local-sample")
	if err := h.Fs.MakeDirAll(join(skill, "docs")); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(skill, "SKILL.md"), ompMarkdown); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(skill, "docs/sample.md"), "Local note\n"); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(local.Repo, ".omp/mcp.json"), `{"mcpServers":{"example":{"command":`+jsonx.Encode(omp)+`,"args":["--version"]}}}`); err != nil {
		return err
	}
	if err := ompHandshake(h, pair, local); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: OMP protocol negotiation and schemas\n")); err != nil {
		return err
	}
	if err := ompErrors(h, pair, local); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: OMP error responses\n")); err != nil {
		return err
	}
	if err := ompResources(h, pair, local); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: OMP resources\n")); err != nil {
		return err
	}
	if err := ompResolve(h, pair, local); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: OMP CLI, skill and server discovery\n")); err != nil {
		return err
	}
	cwd := jsonx.Encode(local.Repo)
	if err := ompInvoke(h, pair, local, "omp_run", "{\"cwd\":"+cwd+`,"prompt":"Read fixture","role":"plan","thinking":"low","tools":[],"noSkills":true}`, `{"exitCode":0,"response":"Local answer","model":"test","provider":"fixture","stopReason":"stop"}`); err != nil {
		return err
	}
	if err := ompInvoke(h, pair, local, "omp_task", "{\"cwd\":"+cwd+`,"task":"Inspect fixture","agent":"scout","context":"Local only"}`, `{"agent":"scout","exitCode":0,"findings":"Local answer","model":"test"}`); err != nil {
		return err
	}
	return nil
}

func ompAgent(h *Host, args []string) byte {
	if len(args) == 1 && args[0] == "--version" {
		if err := h.Stdio.Write([]byte("omp 1.2.3\n")); err != nil {
			return 15
		}
		return 0
	}
	input, err := h.Stdio.ReadAll(math.MaxInt)
	if err != nil {
		return 11
	}
	prompt := rt.Lossy(input)
	if prompt == "" {
		return 11
	}
	runValue := []string{"-p", "--mode", "json", "--no-session", "--model", "@plan", "--thinking", "low", "--no-tools", "--no-skills"}
	task := []string{"-p", "--mode", "json", "--no-session", "--append-system-prompt", "", "--tools", "read,grep,glob,web_search", "--model", "@smol", "--thinking", "medium"}
	scout := prompt == `# Context
Local only

# Task
Inspect fixture`
	if !scout && prompt != "Read fixture" {
		return 12
	}
	var expected []string
	if scout {
		expected = task
	} else {
		expected = runValue
	}
	if len(args) != len(expected) {
		return 13
	}
	for i := range len(args) {
		if i == 5 && scout {
			if !strings.Contains(args[i], "You are scout") {
				return 14
			}
		} else if args[i] != expected[i] {
			return 14
		}
	}
	if err := h.Stdio.Write([]byte("{\"type\":\"message_end\",\"message\":{\"role\":\"assistant\",\"content\":[{\"type\":\"text\",\"text\":\"Local \"},{\"type\":\"text\",\"text\":\"answer\"}],\"stopReason\":\"stop\",\"model\":\"test\",\"provider\":\"fixture\"}}\n")); err != nil {
		return 15
	}
	return 0
}
