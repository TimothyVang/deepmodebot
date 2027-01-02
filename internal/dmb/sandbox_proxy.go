package dmb

import (
	"math"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Only the port travels back over stdout. The proxy owns the header rules.
func proxyStart(h *Host, child *sys.Child, payload string) uint16 {
	if rt.TryUnit(child.WriteAll([]byte(payload))).Err != nil {
		return 0
	}
	child.CloseStdin()
	end := h.Clock.Now() + 5000000000
	line := []byte(nil)
	for len(line) < 6 {
		now := h.Clock.Now()
		if now >= end {
			return 0
		}
		chunk := []byte(nil)
		count, err := child.ReadStdoutWithin(&chunk, end-now)
		if err != nil {
			return 0
		}
		if count == 0 {
			return 0
		}
		line = append(line, chunk...)
		text, err := rt.Text(line)
		if err != nil {
			return 0
		}
		if strings.HasSuffix(text, "\n") {
			v, _ := rt.ParseUint(rt.Trim(text), uint16(math.MaxUint16))
			return v
		}
	}
	return 0
}

func proxyBoxCreate(h *Host, workers *[]HttpWorker, server *StudioMcp, req HttpRequest) (HttpResponse, error) {
	if len(req.Body) > 2097152 {
		return httpError(400, "length limit exceeded"), nil
	}
	input, err := jsonx.Decode[BoxRequest](req.Body)
	if err != nil {
		return httpError(400, "invalid sandbox request"), nil
	}
	if rt.Equal(input.ProxyRules, jsonx.Value{}) || input.ProxyRules.Encode() == "{}" {
		v, err := boxCreate(h, server, req, 0, "")
		if err != nil {
			return HttpResponse{}, err
		}
		return v, nil
	}
	if !ciIn([]string{"", "local", "worktree"}, input.Tier) {
		return httpError(400, "proxy requires a local or worktree sandbox"), nil
	}
	if !proxyRulesValid(input.ProxyRules) {
		return httpError(400, "invalid sandbox proxy rules"), nil
	}
	v2, v3 := server.Workspaces.Get(input.Name)
	if rt.TryOK(v2, v3, rt.NotFound{}).Err == nil {
		return httpError(400, "sandbox already exists"), nil
	}
	token, err := oauthRandom(h, 24)
	if err != nil {
		return HttpResponse{}, err
	}
	payload := jsonx.Encode(ProxySetup{Rules: input.ProxyRules, Token: token})
	if len(payload) > 1048576 {
		return httpError(400, "proxy configuration too large"), nil
	}
	v4, err := studioExecutable(h)
	if err != nil {
		return HttpResponse{}, err
	}
	cmd := sys.NewCommand(v4)
	cmd.Args = []string{"__studio-box-proxy"}
	cmd.Env = new(sandboxEnvironment(h))
	options := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Discard, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		return httpError(503, "cannot launch sandbox proxy"), nil
	}
	port := proxyStart(h, child, payload)
	if port == 0 {
		child.Abort()
		return httpError(503, "sandbox proxy failed to start"), nil
	}
	reply, err := boxCreate(h, server, req, port, token)
	if err != nil {
		errValue := err.(DbError)
		child.Abort()
		return HttpResponse{}, errValue
	}
	if reply.Status != 201 {
		child.Abort()
		return reply, nil
	}
	v5, err := jsonx.Parse(reply.Body)
	if err != nil {
		v5 = jsonx.Value{}
	}
	name := boardDisplay(v5, "name", "")
	var handles []*sys.Child
	handles = append(handles, child)
	*workers = append(*workers, HttpWorker{
		Thread:    "@proxy/" + name,
		ID:        name,
		Handles:   handles,
		Sequence:  0,
		Mode:      "async",
		Origin:    "",
		Sockets:   []*sys.File{},
		Cron:      "@proxy",
		Buffer:    []byte(nil),
		LastWrite: h.Clock.Now(),
		Decoder:   EventDecoder{Partial: []byte(nil)},
	})
	return reply, nil
}

func proxyReconcile(h *Host, workers *[]HttpWorker, server *StudioMcp) {
	var live rt.Map[string, bool]
	i := 0
	for i < len(*workers) {
		if (*workers)[i].Cron != "@proxy" {
			i++
			continue
		}
		name := (*workers)[i].ID
		v, v2 := server.Workspaces.Get(name)
		if rt.TryOK(v, v2, rt.NotFound{}).Err == nil {
			live.Insert(name, true)
			i++
		} else {
			worker, ok := rt.SwapRemove(workers, i)
			if !ok {
				break
			}
			httpStop(h, worker)
		}
	}
	var stale []string
	for _, ws := range server.Workspaces.Values() {
		if ws.ProxyPort != 0 {
			v, v2 := live.Get(ws.Name)
			if !(rt.TryOK(v, v2, rt.NotFound{}).Err == nil) {
				stale = append(stale, ws.Name)
			}
		}
	}
	for _, name := range stale {
		ws2, ok := server.Workspaces.Get(name)
		if !ok {
			continue
		}
		ws2.ProxyPort = 0
		server.Workspaces.Insert(name, ws2)
	}
}
