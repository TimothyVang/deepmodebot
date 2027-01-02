package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type StudioWorkspace struct {
	ProxyPort   uint16
	ProxyToken  string
	ContainerID string
	SshHost     string
	ID          string
	Name        string
	Tier        string
	Thread      string
	Repo        string
	Dir         string
	Base        string
	Created     string
}

func boxTime(h *Host) string {
	now := h.Clock.Wall()
	return rt.FormatTime(rt.Timestamp{Ns: now.Ns / 1000000000 * 1000000000})
}

// Only register paths returned by creation in this process. Persisted thread
// records alone never authorize removing a checkout.
func studioRegister(h *Host, server *StudioMcp, id string, repo, tier string, sb LiveSandbox) error {
	if sb.RootPath == "" || repo == "" && tier != "ssh" {
		return nil
	}
	name, err := sandboxName(id)
	if err != nil {
		return err
	}
	if server.Workspaces.Lookup(name) != nil {
		return DbError{Message: "sandbox \"" + name + "\" already exists"}
	}
	v, err := liveID(server.DB)
	if err != nil {
		return err
	}
	ws := StudioWorkspace{
		ID:          v,
		Name:        name,
		Tier:        tier,
		Thread:      id,
		Repo:        repo,
		Dir:         sb.RootPath,
		Base:        sb.BaseCommit,
		Created:     boxTime(h),
		ContainerID: sb.ContainerID,
		SshHost:     sb.SshHost,
	}
	server.Workspaces.Insert(name, ws)
	return nil
}

func studioForget(h *Host, server *StudioMcp, id string) {
	name, err := sandboxName(id)
	if err != nil {
		return
	}
	ws, ok := server.Workspaces.Get(name)
	if !ok {
		return
	}
	if ws.Thread != id {
		return
	}
	boxForget(h, server, name)
}

func boxForget(h *Host, server *StudioMcp, name string) {
	found := server.Workspaces.Remove(name)
	if found == nil {
		return
	}
	ws := *found
	if ws.Tier == "docker" {
		boxDockerRemove(h, ws.ContainerID)
		return
	}
	if ws.Tier != "worktree" {
		return
	}
	if sameWorkspace(ws.Repo, ws.Dir) {
		return
	}
	for _, key := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE"} {
		if h.Env.Var(key) != nil {
			return
		}
	}
	tValue := LiveThread{
		ID:        ws.Thread,
		Repo:      ws.Repo,
		Dir:       ws.Dir,
		Model:     "",
		Harness:   "",
		Base:      "",
		Assistant: "deepmode-worker",
		Values:    "{\"messages\":[]}",
	}
	dir, err := mcpWorkspace(h, server.Cfg, tValue, name)
	if err != nil {
		return
	}
	if !sameWorkspace(dir, ws.Dir) || !fileExists(h, nativeJoin(dir, ".git")) {
		return
	}
	// Let Git refuse a dirty or locked worktree. Never recursively delete a path.
	gitText(h, ws.Repo, []string{"worktree", "remove", "--", dir})
}

func httpWorkspace(h *Host, server *StudioMcp, req HttpRequest, reply HttpResponse) error {
	if reply.Status != 200 {
		return nil
	}
	if req.Method == "DELETE" {
		doc, err := jsonx.Parse(reply.Body)
		if err != nil {
			return nil
		}
		studioForget(h, server, streamString(doc, []string{"deleted"}))
	} else if req.Method == "POST" && (req.Path == "/threads" || strings.HasSuffix(req.Path, "/copy")) {
		doc, err := jsonx.Parse(reply.Body)
		if err != nil {
			return nil
		}
		requested := streamString(httpBody(req), []string{"sandbox_tier"})
		var tier string
		if requested == "" || strings.HasSuffix(req.Path, "/copy") {
			tier = server.Cfg.DefaultSandbox
		} else {
			tier = requested
		}
		if tier != "none" {
			if reply.Sandbox == nil {
				return nil
			}
			if err := studioRegister(h, server, streamString(doc, []string{"thread_id"}), streamString(doc, []string{"repo_root"}), tier, *reply.Sandbox); err != nil {
				errValue := err.(DbError)
				boxDockerRemove(h, reply.Sandbox.ContainerID)
				return errValue
			}
		}
	}
	return nil
}
