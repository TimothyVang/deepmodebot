package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Only settings from the user's home participate. A repository cannot
// register an executable by supplying a project-local MCP file.
func bridgeDiscover(h *Host, home string) rt.Map[string, BridgeServer] {
	var out rt.Map[string, BridgeServer]
	sources := []string{"agy", "omp", "claude"}
	paths := []string{".gemini/config/mcp_config.json", ".omp/agent/mcp.json", ".claude.json"}
	for i := range len(paths) {
		raw, err := h.Fs.ReadText(nativeJoin(home, paths[i]))
		if err != nil {
			continue
		}
		doc, err := jsonx.Parse(raw)
		if err != nil {
			continue
		}
		servers, ok := doc.Get("mcpServers")
		if !ok {
			continue
		}
		configs, err := jsonx.Decode[rt.Map[string, BridgeServer]](servers.Encode())
		if err != nil {
			continue
		}
		for _, name := range configs.Keys() {
			if name == "deepmode-studio" || out.Lookup(name) != nil {
				continue
			}
			cfg, ok2 := configs.GetClone(name)
			if !ok2 {
				continue
			}
			if cfg.Command == "" || strings.Contains(rt.AsciiLower(cfg.Command), "dmb-studio") {
				continue
			}
			cfg.Name = name
			cfg.Source = sources[i]
			out.Insert(name, cfg)
		}
	}
	return out
}

func bridgeList(servers rt.Map[string, BridgeServer]) string {
	var rows []string
	for _, cfg := range servers.Values() {
		fields := []string{"\"name\":" + jsonx.Encode(cfg.Name), "\"command\":" + jsonx.Encode(cfg.Command), "\"source\":" + jsonx.Encode(cfg.Source)}
		if !(len(cfg.Args) == 0) {
			fields = append(fields, "\"args\":"+jsonx.Encode(cfg.Args))
		}
		if !(cfg.URL == "") {
			fields = append(fields, "\"url\":"+jsonx.Encode(cfg.URL))
		}
		rows = append(rows, "{"+strings.Join(fields, ",")+"}")
	}
	return "{\"servers\":[" + strings.Join(rows, ",") + "]}"
}

func bridgeTools(server string, result jsonx.Value) string {
	var tools []string
	rows, _ := result.Get("tools")
	if rows.IsList() {
		items := rows.Items()
		for i := range len(items) {
			var item jsonx.Value = items[i]
			name := streamString(item, []string{"name"})
			full := "mcp__" + server + "__" + name
			desc := streamString(item, []string{"description"})
			schema, _ := item.Get("inputSchema")
			var raw string
			if rt.Equal(schema, jsonx.Value{}) {
				raw = `{"properties":{},"type":"object"}`
			} else {
				raw = orderedJSON(schema)
			}
			fields := []string{"\"server\":" + jsonx.Encode(server), "\"name\":" + jsonx.Encode(name), "\"full_name\":" + jsonx.Encode(full), "\"input_schema\":" + raw}
			if !(desc == "") {
				fields = append(fields, "\"description\":"+jsonx.Encode(desc))
			}
			tools = append(tools, "{"+strings.Join(fields, ",")+"}")
		}
	}
	return "{\"server\":" + jsonx.Encode(server) + ",\"tools\":[" + strings.Join(tools, ",") + "]}"
}

type BridgeJob struct {
	Cfg    BridgeServer `json:"cfg,required"`
	Method string       `json:"method,required"`
	Params jsonx.Value  `json:"params,required"`
}

func bridgeWorker(h *Host, raw string) (string, error) {
	job, err := jsonx.Decode[BridgeJob](raw)
	if err != nil {
		return "", DbError{Message: "invalid MCP request"}
	}
	result, err := bridgeCall(h, job.Cfg, job.Method, job.Params)
	if err != nil {
		return "", err
	}
	if job.Method == "tools/list" {
		return bridgeTools(job.Cfg.Name, result), nil
	}
	output := prettyJSON(orderedJSON(result))
	return `{"ok":true,"output":` + jsonx.Encode(output) + "}", nil
}

func httpBridgeRequest(h *Host, workers *[]HttpWorker, server StudioMcp, req HttpRequest, origin string) (HttpResponse, error) {
	name := ""
	method := "tools/list"
	params, err := jsonx.Parse("{}")
	if err != nil {
		params = jsonx.Value{}
	}
	if req.Path == "/api/studio/mcp/tools" {
		if req.Method != "GET" && req.Method != "HEAD" {
			return HttpResponse{Status: 405, ContentType: ""}, nil
		}
		v, _ := req.Query.Get("server")
		name = v
		if name == "" {
			return httpError(400, "server query param required"), nil
		}
	} else {
		if req.Method != "POST" {
			return httpError(405, "POST required"), nil
		}
		if len(req.Body) > 4194304 {
			return httpError(400, "length limit exceeded"), nil
		}
		doc, err := jsonx.Parse(req.Body)
		if err != nil {
			doc = jsonx.Value{}
		}
		name = streamString(doc, []string{"server"})
		tool := streamString(doc, []string{"tool"})
		args, ok := doc.Get("arguments")
		if !ok {
			args = params
		}
		if name == "" || tool == "" || !args.IsObject() {
			return httpError(400, "server and tool required"), nil
		}
		method = "tools/call"
		v, err := jsonx.Parse("{\"name\":" + jsonx.Encode(tool) + ",\"arguments\":" + orderedJSON(args) + "}")
		if err != nil {
			return httpError(400, "server and tool required"), nil
		}
		params = v
	}
	cfg, ok2 := server.Bridge.GetClone(name)
	if !ok2 {
		return httpError(502, "mcp server \""+name+"\" not configured"), nil
	}
	payload := jsonx.Encode(BridgeJob{Cfg: cfg, Method: method, Params: params})
	job, err := jsonx.Parse(payload)
	if err != nil {
		return httpError(400, "invalid MCP request"), nil
	}
	v2, err := liveID(server.DB)
	if err != nil {
		return HttpResponse{}, err
	}
	key := "bridge-" + v2
	v3, err := httpSchedule(h, workers, server, key, job, "bridge", origin, "")
	if err != nil {
		return HttpResponse{}, err
	}
	return v3, nil
}
