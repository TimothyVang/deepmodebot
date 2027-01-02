package main

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func directReply(api string, tools bool) string {
	args := []string{`{"path":"notes.txt","start_line":2,"end_line":2}`, `{"pattern":"*notes.txt"}`, `{"query":"purple marker"}`, `{"path":"../outside-fixture.txt"}`}
	names := []string{"read_file", "glob", "grep", "read_file"}
	var rows []string
	for i := range len(args) {
		name := names[i]
		input := args[i]
		params := `"name":"` + name + `","arguments":` + jsonx.Encode(input)
		var v string
		switch api {
		case "openai-completions":
			v = `{"type":"function","id":"step-` + strconv.Itoa(i) + `","function":{` + params + "}}"
		case "openai-responses":
			v = `{"type":"function_call","call_id":"step-` + strconv.Itoa(i) + "\"," + params + "}"
		case "anthropic-messages":
			v = `{"type":"tool_use","id":"step-` + strconv.Itoa(i) + `","name":"` + name + `","input":` + input + "}"
		default:
			v = `{"functionCall":{"name":"` + name + `","args":` + input + "}}"
		}
		rows = append(rows, v)
	}
	calls := "[" + strings.Join(rows, ",") + "]"
	usage := `"usage":{"input_tokens":10,"output_tokens":4}`
	switch api {
	case "openai-completions":
		var message string
		if tools {
			message = `"content":null,"tool_calls":` + calls
		} else {
			message = `"content":"Local answer."`
		}
		return `{"choices":[{"message":{"role":"assistant",` + message + `}}],"usage":{"prompt_tokens":10,"completion_tokens":4,"total_tokens":14}}`
	case "openai-responses":
		var output string
		if tools {
			output = calls
		} else {
			output = `[{"type":"message","content":[{"type":"output_text","text":"Local answer."}]}]`
		}
		return "{\"output\":" + output + "," + usage + "}"
	case "anthropic-messages":
		var contentValue string
		if tools {
			contentValue = calls
		} else {
			contentValue = `[{"type":"text","text":"Local answer."}]`
		}
		return "{\"content\":" + contentValue + "," + usage + "}"
	default:
		var parts string
		if tools {
			parts = calls
		} else {
			parts = `[{"text":"Local answer."}]`
		}
		return `{"candidates":[{"content":{"role":"model","parts":` + parts + `}}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":4}}`
	}
}

func directOutputs(api string, body jsonx.Value) ([]string, error) {
	var output []string
	if api == "openai-completions" {
		v, err := field(body, "messages")
		if err != nil {
			return nil, err
		}
		items, err := arrayOf(v)
		if err != nil {
			return nil, err
		}
		for i := range len(items) {
			var item jsonx.Value = items[i]
			v2, err := field(item, "role")
			if err != nil {
				return nil, err
			}
			if rt.Equal(v2.AsString(), new("tool")) {
				v3, err := field(item, "content")
				if err != nil {
					return nil, err
				}
				output = append(output, rt.Or(v3.AsString(), ""))
			}
		}
		return output, nil
	}
	if api == "openai-responses" {
		v, err := field(body, "input")
		if err != nil {
			return nil, err
		}
		items, err := arrayOf(v)
		if err != nil {
			return nil, err
		}
		for i := range len(items) {
			var item jsonx.Value = items[i]
			kind, ok := item.Get("type")
			if !ok {
				continue
			}
			if rt.Equal(kind.AsString(), new("function_call_output")) {
				v2, err := field(item, "output")
				if err != nil {
					return nil, err
				}
				output = append(output, rt.Or(v2.AsString(), ""))
			}
		}
		return output, nil
	}
	if api == "anthropic-messages" {
		v2, err := field(body, "messages")
		if err != nil {
			return nil, err
		}
		messages, err := arrayOf(v2)
		if err != nil {
			return nil, err
		}
		if err := require(len(messages) > 0, "missing messages"); err != nil {
			return nil, err
		}
		v3, err := field(messages[len(messages)-1], "content")
		if err != nil {
			return nil, err
		}
		items2, err := arrayOf(v3)
		if err != nil {
			return nil, err
		}
		for i := range len(items2) {
			var item jsonx.Value = items2[i]
			v4, err := field(item, "content")
			if err != nil {
				return nil, err
			}
			output = append(output, rt.Or(v4.AsString(), ""))
		}
		return output, nil
	}
	if api == "google-generative-ai" {
		v4, err := field(body, "contents")
		if err != nil {
			return nil, err
		}
		contents, err := arrayOf(v4)
		if err != nil {
			return nil, err
		}
		if err := require(len(contents) > 0, "missing contents"); err != nil {
			return nil, err
		}
		v5, err := field(contents[len(contents)-1], "parts")
		if err != nil {
			return nil, err
		}
		items3, err := arrayOf(v5)
		if err != nil {
			return nil, err
		}
		for i := range len(items3) {
			var item jsonx.Value = items3[i]
			v6, err := field(item, "functionResponse")
			if err != nil {
				return nil, err
			}
			v7, err := field(v6, "response")
			if err != nil {
				return nil, err
			}
			v8, err := field(v7, "result")
			if err != nil {
				return nil, err
			}
			output = append(output, rt.Or(v8.AsString(), ""))
		}
		return output, nil
	}
	return nil, Failure{Message: "unknown provider " + api}
}

type DirectRecord struct {
	Result   jsonx.Value
	Trace    []jsonx.Value
	Bodies   []jsonx.Value
	Auth     []string
	Versions []*string
}

func directTrace(db string, result jsonx.Value, tools bool) ([]jsonx.Value, error) {
	thread, err := field(result, "thread_id")
	if err != nil {
		return nil, err
	}
	runID, err := field(result, "run_id")
	if err != nil {
		return nil, err
	}
	v, err := snapshotQuery(db, "SELECT json_group_array(json_object('thread',thread_id,'id',id,'answer',json_extract(outputs_json,'$.answer'),'trace',json_object('name',name,'run_type',run_type,'status',status,'harness',harness,'model',model,'provider',provider,'prompt_tokens',prompt_tokens,'completion_tokens',completion_tokens,'total_tokens',total_tokens))) FROM (SELECT * FROM runs ORDER BY rowid)")
	if err != nil {
		return nil, err
	}
	rows, err := arrayOf(v)
	if err != nil {
		return nil, err
	}
	var trace []jsonx.Value
	root := false
	calls := 0
	for i := range len(rows) {
		var row jsonx.Value = rows[i]
		v2, err := field(row, "thread")
		if err != nil {
			return nil, err
		}
		if !rt.Equal(v2, thread) {
			continue
		}
		entry, err := field(row, "trace")
		if err != nil {
			return nil, err
		}
		v3, err := field(row, "id")
		if err != nil {
			return nil, err
		}
		if rt.Equal(v3, runID) {
			v4, err := field(entry, "status")
			if err != nil {
				return nil, err
			}
			if err := require(rt.Equal(v4.AsString(), new("success")), "unsuccessful direct run"); err != nil {
				return nil, err
			}
			v5, err := field(row, "answer")
			if err != nil {
				return nil, err
			}
			v6, err := field(result, "answer")
			if err != nil {
				return nil, err
			}
			ok := rt.Equal(v5, v6)
			if ok {
				v7, err := field(entry, "total_tokens")
				if err != nil {
					return nil, err
				}
				v8, err := field(result, "total_tokens")
				if err != nil {
					return nil, err
				}
				ok = rt.Equal(v7, v8)
			}
			if err := require(ok, "direct trace disagrees with result"); err != nil {
				return nil, err
			}
			root = true
		}
		v7, err := field(entry, "run_type")
		if err != nil {
			return nil, err
		}
		if rt.Equal(v7.AsString(), new("tool")) {
			calls++
		}
		trace = append(trace, entry)
	}
	ok := root
	if ok {
		var v2 int
		if tools {
			v2 = 4
		} else {
			v2 = 0
		}
		ok = calls == v2
	}
	if err := require(ok, "wrong direct run trace"); err != nil {
		return nil, err
	}
	return trace, nil
}

func directTurn(h *Host, listener *sys.File, local GitFixture, exe string, api, endpoint string, tools bool) (DirectRecord, error) {
	var prompt string
	if tools {
		prompt = "Read the local notes."
	} else {
		prompt = "Give a short answer."
	}
	server := LocalServer{API: api, Second: tools}
	args := []string{"run", "--no-route", "--sandbox", "local", "--repo", local.Repo, "--harness", "direct", "--max-attempts", "1", "--model", "fixture/notes", "--json", prompt}
	r, err := localRun(h, listener, &server, local, exe, args, 60000000000)
	if err != nil {
		return DirectRecord{}, err
	}
	if err := require(r.Status == 0 && r.Err == "", api+" direct run failed: "+r.Err+" "+r.Out); err != nil {
		return DirectRecord{}, err
	}
	result, err := parse(r.Out)
	if err != nil {
		return DirectRecord{}, err
	}
	v, err := field(result, "ok")
	if err != nil {
		return DirectRecord{}, err
	}
	ok := rt.Equal(v.AsBool(), new(true))
	if ok {
		v2, err := field(result, "answer")
		if err != nil {
			return DirectRecord{}, err
		}
		ok = rt.Equal(v2.AsString(), new("Local answer."))
	}
	if err := require(ok, "wrong "+api+" answer: "+r.Out); err != nil {
		return DirectRecord{}, err
	}
	v3, err := field(result, "harness")
	if err != nil {
		return DirectRecord{}, err
	}
	ok2 := rt.Equal(v3.AsString(), new("direct"))
	if ok2 {
		v4, err := field(result, "worktree_path")
		if err != nil {
			return DirectRecord{}, err
		}
		ok2 = rt.Equal(v4.AsString(), new(local.Repo))
	}
	if err := require(ok2, "wrong "+api+" worktree or harness"); err != nil {
		return DirectRecord{}, err
	}
	v6 := len(server.Requests)
	var v5 int
	if tools {
		v5 = 2
	} else {
		v5 = 1
	}
	if err := require(v6 == v5, "unexpected "+api+" request count"); err != nil {
		return DirectRecord{}, err
	}
	var v7 int64
	if tools {
		v7 = 28
	} else {
		v7 = 14
	}
	if err := count(result, "total_tokens", v7); err != nil {
		return DirectRecord{}, err
	}
	var bodies []jsonx.Value
	var auth []string
	var versions []*string
	for _, req := range server.Requests {
		if err := require(req.Method == "POST" && req.Target == "/local"+endpoint, "wrong "+api+" endpoint "+req.Target); err != nil {
			return DirectRecord{}, err
		}
		found2 := localHeader(req, "authorization")
		if found2 == nil {
			found := localHeader(req, "x-api-key")
			if found == nil {
				found = new(rt.Or(localHeader(req, "x-goog-api-key"), ""))
			}
			found2 = new(*found)
		}
		key := *found2
		if err := require(key == "local-dummy-key" || key == "Bearer local-dummy-key", "unexpected "+api+" fixture header"); err != nil {
			return DirectRecord{}, err
		}
		auth = append(auth, key)
		versions = append(versions, localHeader(req, "anthropic-version"))
		body, err := parse(req.Body)
		if err != nil {
			return DirectRecord{}, err
		}
		encoded := body.Encode()
		if err := require(strings.Contains(encoded, prompt) && !strings.Contains(encoded, "Outside marker"), "wrong "+api+" prompt or file boundary"); err != nil {
			return DirectRecord{}, err
		}
		bodies = append(bodies, body)
	}
	if tools {
		values, err := directOutputs(api, bodies[1])
		if err != nil {
			return DirectRecord{}, err
		}
		if err := require(len(values) == 4 && values[0] == "purple marker" && values[1] == "notes.txt" && values[2] == "notes.txt:2:purple marker", "unexpected "+api+" tool outputs "+jsonx.Encode(values)); err != nil {
			return DirectRecord{}, err
		}
		if err := require(strings.HasPrefix(values[3], "ERROR: path ") && strings.Contains(values[3], " rejected:"), "missing "+api+" path rejection"); err != nil {
			return DirectRecord{}, err
		}
	}
	trace, err := directTrace(join(local.Home, "studio.sqlite"), result, tools)
	if err != nil {
		return DirectRecord{}, err
	}
	return DirectRecord{Result: result, Trace: trace, Bodies: bodies, Auth: auth, Versions: versions}, nil
}

func directCompare(a, b DirectRecord, api string) error {
	if !a.Result.IsObject() {
		return Failure{Message: "missing " + api + " result"}
	}
	keys := a.Result.Keys()
	if !b.Result.IsObject() {
		return Failure{Message: "missing " + api + " reference result"}
	}
	other := b.Result.Keys()
	if err := require(len(keys) == len(other) && rt.Equal(a.Auth, b.Auth) && rt.Equal(a.Versions, b.Versions), "different "+api+" fields or headers"); err != nil {
		return err
	}
	for i := range len(keys) {
		key := keys[i]
		if key == "run_id" || key == "thread_id" || key == "worktree_path" {
			continue
		}
		v, err := field(a.Result, key)
		if err != nil {
			return err
		}
		v2, err := field(b.Result, key)
		if err != nil {
			return err
		}
		if err := require(equivalent(v, v2), "different "+api+" result field "+key); err != nil {
			return err
		}
	}
	if err := require(len(a.Trace) == len(b.Trace) && len(a.Bodies) == len(b.Bodies), "different "+api+" trace length"); err != nil {
		return err
	}
	for i := range len(a.Trace) {
		if err := require(equivalent(a.Trace[i], b.Trace[i]), "different "+api+" trace row "+strconv.Itoa(i)); err != nil {
			return err
		}
	}
	for i := range len(a.Bodies) {
		if err := require(equivalent(a.Bodies[i], b.Bodies[i]), "different "+api+" request body "+strconv.Itoa(i)); err != nil {
			return err
		}
	}
	return nil
}

func directSuite(h *Host, pair Pair, base string) error {
	listener, err := localListener(h)
	if err != nil {
		return err
	}
	defer func() {
		h.Net.CloseQuiet(listener)
	}()
	port, err := h.Net.LocalPort(listener)
	if err != nil {
		return err
	}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "openai-completions", B: "/chat/completions"}, rt.Tuple2[string, string]{A: "openai-responses", B: "/responses"}, rt.Tuple2[string, string]{A: "anthropic-messages", B: "/v1/messages"}, rt.Tuple2[string, string]{A: "google-generative-ai", B: "/models/notes:generateContent"}} {
		var expected []DirectRecord
		for _, exe := range []string{pair.Reference, pair.Candidate} {
			var side string
			if exe == pair.Reference {
				side = "reference"
			} else {
				side = "candidate"
			}
			v, err := fixture(h, base, item.A+"-"+side)
			if err != nil {
				return err
			}
			local, err := gitFixture(h, v)
			if err != nil {
				return err
			}
			dir := join(local.Home, ".omp/agent")
			if err := h.Fs.MakeDirAll(dir); err != nil {
				return err
			}
			if err := h.Fs.WriteText(join(dir, "models.yml"), "providers:\n  fixture:\n    baseUrl: http://127.0.0.1:"+strconv.Itoa(int(port))+"/local\n    api: "+item.A+`
    apiKey: local-dummy-key
    models:
      - id: notes
        name: Notes
`); err != nil {
				return err
			}
			db := jsonx.Encode(join(local.Home, "studio.sqlite"))
			trees := jsonx.Encode(join(local.Home, "worktrees"))
			if err := h.Fs.WriteText(join(local.Home, "runtime.json"), "{\"db_path\":"+db+",\"worktrees_dir\":"+trees+`,"default_sandbox":"local","allowed_harnesses":["direct"],"default_harness":"direct","harness_priority":["direct"],"omp_agent_dir":`+jsonx.Encode(dir)+`,"max_iterations":1,"enable_blinded_judge":false}`); err != nil {
				return err
			}
			if err := h.Fs.WriteText(join(local.Home, "outside-fixture.txt"), "Outside marker\n"); err != nil {
				return err
			}
			if err := h.Fs.WriteText(join(local.Repo, "notes.txt"), "One\npurple marker\nThree\n"); err != nil {
				return err
			}
			if _, err := commitFixture(h, local, "Fixture notes"); err != nil {
				return err
			}
			for _, tools := range []bool{false, true} {
				record, err := directTurn(h, listener, local, exe, item.A, item.B, tools)
				if err != nil {
					return err
				}
				if exe == pair.Reference {
					expected = append(expected, record)
				} else {
					var index int
					if tools {
						index = 1
					} else {
						index = 0
					}
					if err := directCompare(record, expected[index], item.A); err != nil {
						return err
					}
				}
			}
			v2, err := gitOutput(h, local, []string{"status", "--porcelain", "--untracked-files=no"})
			if err != nil {
				return err
			}
			if err := require(v2 == "", "direct harness changed tracked files"); err != nil {
				return err
			}
		}
		if err := h.Stdio.Write([]byte("ok: direct " + item.A + " plain and read-only tool turns\n")); err != nil {
			return err
		}
	}
	return nil
}
