package dmb

import (
	"encoding/hex"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type PromptEntry struct {
	Path      string `json:"path,required"`
	Sha256    string `json:"sha256,required"`
	SizeBytes int    `json:"size_bytes,required"`
	Preview   string `json:"preview,required"`
	UpdatedAt string `json:"updated_at,required"`
}

type PromptSnapshot struct {
	Path string `json:"path"`
	Note string `json:"note"`
}

func promptFolder(h *Host, repo, rel string) []string {
	path, err := h.Fs.Resolve(nativeJoin(repo, rel))
	if err != nil {
		return []string{}
	}
	v, _ := inside(h, path, repo)
	if !v {
		return []string{}
	}
	var dirs []string
	v2, _ := h.Fs.List(path)
	for _, entry := range v2 {
		dirs = append(dirs, rel+"/"+entry.Name)
	}
	return dirs
}

func promptFiles(h *Host, repo string) []string {
	paths := []string{"AGENTS.md", "CLAUDE.md", "instructions.md"}
	for _, plugin := range promptFolder(h, repo, "plugins") {
		for _, skill := range promptFolder(h, repo, plugin+"/skills") {
			paths = append(paths, skill+"/SKILL.md")
		}
	}
	for _, dir := range promptFolder(h, repo, "integrations") {
		paths = append(paths, dir+"/instructions.md")
	}
	for _, dir2 := range promptFolder(h, repo, ".agents/skills") {
		paths = append(paths, dir2+"/SKILL.md")
	}
	return paths
}

func promptRead(h *Host, repo, path string) (PromptEntry, string, error) {
	if repo == "" {
		return PromptEntry{}, "", DbError{Message: "no workspace root configured"}
	}
	if strings.HasPrefix(path, "/") || strings.HasPrefix(path, "\\") || strings.Contains(path, ":") {
		return PromptEntry{}, "", DbError{Message: "relative path required"}
	}
	full, err := h.Fs.Resolve(nativeJoin(repo, path))
	if err != nil {
		return PromptEntry{}, "", DbError{Message: "prompt file not found"}
	}
	v, _ := inside(h, full, repo)
	if !v {
		return PromptEntry{}, "", DbError{Message: "path escapes workspace root via symlink"}
	}
	info, err := h.Fs.Stat(full)
	if err != nil {
		return PromptEntry{}, "", DbError{Message: "prompt file not found"}
	}
	if info.Kind != sys.KindFile {
		return PromptEntry{}, "", DbError{Message: "prompt file not found"}
	}
	fd, err := h.Fs.Open(full, sys.OpenRead)
	if err != nil {
		return PromptEntry{}, "", DbError{Message: "prompt file not found"}
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	opened, err := h.Fs.StatFd(fd)
	if err != nil {
		return PromptEntry{}, "", DbError{Message: "prompt file not found"}
	}
	ok := opened.Kind != sys.KindFile || opened.Inode != info.Inode || opened.InodeHi != info.InodeHi || opened.Dev != info.Dev
	if !ok {
		v2, _ := inside(h, full, repo)
		ok = !v2
	}
	if ok {
		return PromptEntry{}, "", DbError{Message: "file changed while opening"}
	}
	data := []byte(nil)
	for {
		if opened.Len > 1048576 || len(data) > 1048576 {
			return PromptEntry{}, "", DbError{Message: "prompt file exceeds 1 MiB snapshot limit"}
		}
		n, err := h.Fs.ReadSomeMax(fd, &data, 1048577-len(data))
		if err != nil {
			return PromptEntry{}, "", DbError{Message: "cannot read file"}
		}
		if n == 0 {
			break
		}
	}
	hash := hex.EncodeToString(rt.SHA256(data))
	text := rt.Lossy(data)
	var preview string
	if len(text) > 400 {
		cut := 400
		for cut > 0 && text[cut] >= 128 && text[cut] < 192 {
			cut--
		}
		preview = text[:cut] + "\n..."
	} else {
		preview = text
	}
	updated := rt.FormatTime(rt.Timestamp{Ns: opened.Modified.Ns / 1000000000 * 1000000000})
	return PromptEntry{Path: path, Sha256: hash[:16], SizeBytes: len(data), Preview: preview, UpdatedAt: updated}, text, nil
}

func promptAllowed(path string) bool {
	parts := rt.Split(rt.AsciiLower(rt.Replace(path, "\\", "/")), "/")
	name := parts[len(parts)-1]
	for _, ext := range []string{".md", ".txt", ".xml", ".yml", ".yaml", ".json"} {
		if len(name) > len(ext) && strings.HasSuffix(name, ext) {
			return true
		}
	}
	return false
}

func httpPrompts(h *Host, server StudioMcp, req HttpRequest) (HttpResponse, error) {
	v, _ := req.Query.Get("repo")
	repo, err := httpThreadRepo(h, server.Cfg, v)
	if err != nil {
		failure := err.(DbError)
		return httpError(403, failure.Message), nil
	}
	if req.Method != "POST" {
		var entries []PromptEntry
		if !(repo == "") {
			for _, rel := range promptFiles(h, repo) {
				entry, _, err := promptRead(h, repo, rel)
				if err != nil {
					continue
				}
				entries = append(entries, entry)
			}
		}
		return httpJSON(200, "{\"repo\":"+jsonx.Encode(repo)+",\"prompts\":"+jsonx.Encode(entries)+"}"), nil
	}
	if len(req.Body) > 2097152 {
		return httpError(400, "length limit exceeded"), nil
	}
	snap, err := jsonx.Decode[PromptSnapshot](req.Body)
	if err != nil {
		snap = PromptSnapshot{}
	}
	if snap.Path == "" {
		return httpError(400, "path required"), nil
	}
	if !promptAllowed(snap.Path) {
		return httpError(403, "only prompt/instruction files (.md/.txt/.xml/.yml/.yaml/.json) may be snapshotted"), nil
	}
	entry, content, err := promptRead(h, repo, snap.Path)
	if err != nil {
		failure := err.(DbError)
		var code uint16
		if strings.Contains(failure.Message, "snapshot limit") {
			code = 413
		} else if failure.Message == "prompt file not found" {
			code = 404
		} else {
			code = 403
		}
		return httpError(code, failure.Message), nil
	}
	key := snap.Path + "@" + entry.Sha256
	fields := "\"path\":" + jsonx.Encode(snap.Path) + `,"sha256":"` + entry.Sha256 + "\""
	value := "{" + fields + ",\"note\":" + jsonx.Encode(snap.Note) + ",\"content\":" + jsonx.Encode(content) + `,"created_at":"` + traceIso(h.Clock.Wall()) + "\"}"
	item := `{"namespace":["prompt_snapshots"],"key":` + jsonx.Encode(key) + ",\"value\":" + value + "}"
	stored, err := httpStoreItem(h, server.DB, HttpRequest{Method: "PUT", Body: item, Raw: []byte(nil), Path: "/"})
	if err != nil {
		return HttpResponse{}, err
	}
	if stored.Status != 200 {
		return stored, nil
	}
	return httpJSON(200, "{\"ok\":true,"+fields+"}"), nil
}
