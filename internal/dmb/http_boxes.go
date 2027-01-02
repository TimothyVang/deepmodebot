package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type BoxRequest struct {
	Name       string      `json:"name"`
	Tier       string      `json:"tier"`
	RepoRoot   string      `json:"repo_root"`
	ThreadID   string      `json:"thread_id"`
	ProxyRules jsonx.Value `json:"proxy_rules"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *BoxRequest) SetDefaults() {
	v.ProxyRules = jsonx.Value{}
}

type BoxCommand struct {
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

func boxValidName(name string) bool {
	if name == "" || len(name) > 64 || strings.Contains(name, "..") || !rt.IsASCIIAlnum(name[0]) {
		return false
	}
	for _, b := range []byte(name) {
		if !rt.IsASCIIAlnum(b) && b != 46 && b != 45 && b != 95 {
			return false
		}
	}
	return true
}

func boxJSON(ws StudioWorkspace) string {
	fields := []string{"\"id\":" + jsonx.Encode(ws.ID), "\"name\":" + jsonx.Encode(ws.Name), "\"tier\":" + jsonx.Encode(ws.Tier), "\"root_path\":" + jsonx.Encode(ws.Dir), `"status":"running"`, "\"created_at\":" + jsonx.Encode(ws.Created)}
	if ws.ProxyPort != 0 {
		fields = append(fields, "\"proxy_port\":"+strconv.Itoa(int(ws.ProxyPort)))
	}
	if !(ws.Thread == "") {
		fields = append(fields, "\"thread_id\":"+jsonx.Encode(ws.Thread))
	}
	if !(ws.Repo == "") {
		fields = append(fields, "\"repo_root\":"+jsonx.Encode(ws.Repo))
	}
	if !(ws.Base == "") {
		fields = append(fields, "\"base_commit\":"+jsonx.Encode(ws.Base))
	}
	if !(ws.ContainerID == "") {
		fields = append(fields, "\"container_id\":"+jsonx.Encode(ws.ContainerID))
	}
	if !(ws.SshHost == "") {
		fields = append(fields, "\"ssh_host\":"+jsonx.Encode(ws.SshHost))
	}
	return "{" + strings.Join(fields, ",") + "}"
}

func boxCreate(h *Host, server *StudioMcp, req HttpRequest, proxyPort uint16, proxyToken string) (HttpResponse, error) {
	if len(req.Body) > 2097152 {
		return httpError(400, "length limit exceeded"), nil
	}
	input, err := jsonx.Decode[BoxRequest](req.Body)
	if err != nil {
		bad := err.(jsonx.Bad)
		return httpError(400, guardJSONError(req.Body, bad)), nil
	}
	name := input.Name
	if name == "" {
		v, err := liveID(server.DB)
		if err != nil {
			return HttpResponse{}, err
		}
		name = "dmb-" + firstChars(v, 8)
	}
	var tier string
	if input.Tier == "" {
		tier = "worktree"
	} else {
		tier = input.Tier
	}
	var repo string
	if tier == "ssh" {
		repo = rt.Trim(input.RepoRoot)
	} else {
		v2, err := httpThreadRepo(h, server.Cfg, input.RepoRoot)
		if err != nil {
			failure := err.(DbError)
			return httpError(403, failure.Message), nil
		}
		repo = v2
	}
	if !boxValidName(name) {
		return httpError(400, "invalid sandbox name \""+name+"\""), nil
	}
	if tier == "ssh" && !sshAllowed(h) {
		return httpError(400, "ssh sandbox tier is disabled; set DEEPMODE_STUDIO_ALLOW_SSH=1 or allow_ssh_sandbox=true to opt in"), nil
	}
	if !ciIn([]string{"local", "worktree", "docker", "ssh"}, tier) {
		return httpError(400, "unsupported sandbox tier \""+tier+"\""), nil
	}
	if proxyPort == 0 && !rt.Equal(input.ProxyRules, jsonx.Value{}) && input.ProxyRules.Encode() != "{}" {
		return httpError(400, "sandbox proxy rules are unavailable"), nil
	}
	v3, v4 := server.Workspaces.Get(name)
	if result := rt.TryOK(v3, v4, rt.NotFound{}); result.Err == nil {
		if proxyPort != 0 || result.Value.Tier != tier || !(repo == "") && result.Value.Repo != repo {
			return httpError(400, "sandbox \""+name+"\" already exists with different configuration"), nil
		}
		return httpJSON(201, boxJSON(result.Value)), nil
	}
	id, err := liveID(server.DB)
	if err != nil {
		return HttpResponse{}, err
	}
	sb, err := namedSandbox(h, repo, tier, name)
	if err != nil {
		failure := err.(DbError)
		return httpError(400, failure.Message), nil
	}
	ws := StudioWorkspace{
		ProxyPort:   proxyPort,
		ProxyToken:  proxyToken,
		ID:          id,
		Name:        name,
		Tier:        tier,
		Thread:      input.ThreadID,
		Repo:        repo,
		Dir:         sb.RootPath,
		Base:        sb.BaseCommit,
		Created:     boxTime(h),
		ContainerID: sb.ContainerID,
		SshHost:     sb.SshHost,
	}
	body := boxJSON(ws)
	server.Workspaces.Insert(name, ws)
	return httpJSON(201, body), nil
}

func httpBoxes(h *Host, server *StudioMcp, req HttpRequest) (*HttpResponse, error) {
	prefixValue := "/api/v2/sandboxes/boxes"
	if req.Path == prefixValue || req.Path == "/api/sandbox" {
		if req.Method == "POST" {
			v, err := boxCreate(h, server, req, 0, "")
			if err != nil {
				return nil, err
			}
			return new(v), nil
		}
		if req.Method != "GET" {
			return new(httpError(405, "GET or POST required")), nil
		}
		var items []string
		for _, ws := range server.Workspaces.Values() {
			items = append(items, boxJSON(ws))
		}
		return new(httpJSON(200, "{\"sandboxes\":["+strings.Join(items, ",")+"]}")), nil
	}
	if !strings.HasPrefix(req.Path, prefixValue+"/") {
		return nil, nil
	}
	parts := rt.Split(req.Path, "/")
	if parts[5] == "" {
		return nil, nil
	}
	name := parts[5]
	if len(parts) == 7 && parts[6] == "execute" {
		if req.Method != "POST" {
			return new(HttpResponse{Status: 405, ContentType: ""}), nil
		}
		if len(req.Body) > 2097152 {
			return new(httpError(400, "length limit exceeded")), nil
		}
		input, err := jsonx.Decode[BoxCommand](req.Body)
		if err != nil {
			bad := err.(jsonx.Bad)
			return new(httpError(400, guardJSONError(req.Body, bad))), nil
		}
		ws, ok := server.Workspaces.Get(name)
		if !ok {
			return new(httpError(400, "sandbox \""+name+"\" not found")), nil
		}
		raw, err := mcpExec(h, ws, input.Command, input.Timeout)
		if err != nil {
			failure := err.(DbError)
			return new(httpError(400, failure.Message)), nil
		}
		return new(httpJSON(200, raw)), nil
	}
	if len(parts) != 6 {
		return nil, nil
	}
	if req.Method == "DELETE" {
		boxForget(h, server, name)
		return new(httpJSON(200, "{\"deleted\":"+jsonx.Encode(name)+"}")), nil
	}
	if req.Method != "GET" {
		return new(httpError(405, "GET or DELETE required")), nil
	}
	ws2, ok2 := server.Workspaces.Get(name)
	if !ok2 {
		return new(httpError(404, "sandbox not found")), nil
	}
	return new(httpJSON(200, boxJSON(ws2))), nil
}
