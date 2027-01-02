package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const maxSkillFileBytes int = 2097152

type SkillUriResult struct {
	Uri             string
	Source          string
	ResolvedPath    string
	Content         string
	Entries         *[]string
	Error           string
	AvailableSkills *[]string
}

type SkillRoot struct {
	Dir    string
	Source string
}

type DiscoveredSkill struct {
	Dir         string
	Source      string
	Description string
}

func ompResolvePath(h *Host, cwd string) string {
	var path string
	if rt.IsAbsolute(cwd) {
		path = cwd
	} else {
		v, err := realPath(h, ".")
		if err != nil {
			v = "."
		}
		path = nativeJoin(v, cwd)
	}
	return rt.NormalizePathIn(rt.HostFlavor(), path)
}

func ompPluginRoot(h *Host) string {
	explicit := rt.Or(h.Env.Var("PLUGIN_ROOT"), "")
	if !(rt.Trim(explicit) == "") {
		return explicit
	}
	for _, name := range []string{"CLAUDE_PLUGIN_ROOT", "DMB_PLUGIN_ROOT"} {
		dir := rt.Trim(rt.Or(h.Env.Var(name), ""))
		if !(dir == "") {
			v, _ := h.Fs.Exists(dir)
			if v {
				return dir
			}
		}
	}
	if found := h.Env.Program(); found != nil {
		anc := ompResolvePath(h, rt.Lossy(*found))
		for {
			parent, err := rt.ParentPathIn(rt.HostFlavor(), anc)
			if err != nil {
				break
			}
			if parent == anc {
				break
			}
			anc = parent
			for _, root := range []string{anc, nativeJoin(anc, "plugins/deepmodebot")} {
				stat, err := h.Fs.Stat(nativeJoin(root, "skills/deepmodebot"))
				if err != nil {
					continue
				}
				if stat.Kind == sys.KindDir {
					return root
				}
			}
		}
	}
	if found2 := assetsRoot(h); found2 != nil {
		return nativeJoin(*found2, "plugins/deepmodebot")
	}
	agy := nativeJoin(homeDir(h), ".gemini/config/plugins/deepmodebot")
	v, _ := h.Fs.Exists(agy)
	if v {
		return agy
	}
	v2, err := realPath(h, ".")
	if err != nil {
		v2 = "."
	}
	return v2
}

func ompAgentDir(h *Host) string {
	dir := rt.Or(h.Env.Var("PI_CODING_AGENT_DIR"), "")
	if !(rt.Trim(dir) == "") {
		return dir
	}
	return nativeJoin(homeDir(h), ".omp/agent")
}

func skillFile(h *Host, path string) (string, error) {
	fd, err := h.Fs.Open(path, sys.OpenRead)
	if err != nil {
		return "", UsageError{Message: "cannot open file"}
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	meta, err := h.Fs.StatFd(fd)
	if err != nil {
		return "", UsageError{Message: "cannot inspect file"}
	}
	if meta.Kind != sys.KindFile {
		return "", UsageError{Message: "not a regular file"}
	}
	data := []byte(nil)
	for {
		read, err := h.Fs.ReadSomeMax(fd, &data, maxSkillFileBytes+1-len(data))
		if err != nil {
			return "", UsageError{Message: "cannot read file"}
		}
		if len(data) > maxSkillFileBytes {
			return "", UsageError{Message: "file exceeds maximum size of " + strconv.Itoa(maxSkillFileBytes) + " bytes"}
		}
		if read == 0 {
			break
		}
	}
	v, err := rt.Text(data)
	if err != nil {
		return "", UsageError{Message: "invalid UTF-8: " + promptUTF8Error(data)}
	}
	return v, nil
}

func skillFrontmatter(text string) rt.Map[string, string] {
	var fields rt.Map[string, string]
	var offset int
	if strings.HasPrefix(text, "---\r\n") {
		offset = 5
	} else if strings.HasPrefix(text, "---\n") {
		offset = 4
	} else {
		return fields
	}
	rest := text[offset:len(text)]
	end, ok := rt.Find(rest, "\n---")
	if !ok {
		return fields
	}
	for _, line := range rt.Lines(rest[:end]) {
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			continue
		}
		i, ok2 := rt.Find(line, ":")
		if !ok2 {
			continue
		}
		if i == 0 {
			continue
		}
		val := rt.Trim(line[i+1 : len(line)])
		var from int
		if strings.HasPrefix(val, "'") || strings.HasPrefix(val, "\"") {
			from = 1
		} else {
			from = 0
		}
		to := len(val)
		if to > from && (strings.HasSuffix(val, "'") || strings.HasSuffix(val, "\"")) {
			to--
		}
		fields.Insert(rt.Trim(line[:i]), val[from:to])
	}
	return fields
}

func ompEntries(h *Host, path string) []string {
	var names []string
	v, _ := h.Fs.List(path)
	for _, entry := range v {
		names = append(names, entry.Name)
	}
	rt.Sort(names)
	return names
}

func ompKeys(obj jsonx.Value) []string {
	var names []string
	if obj.IsObject() {
		keys := obj.Keys()
		for i := range len(keys) {
			names = append(names, keys[i])
		}
	}
	rt.Sort(names)
	return names
}

func ompReadJSON(h *Host, path string) jsonx.Value {
	raw, err := h.Fs.ReadText(path)
	if err != nil {
		return jsonx.Value{}
	}
	v, err := jsonx.Parse(raw)
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func ompWorkspaceRoots(h *Host, cwd string, roots *[]SkillRoot) {
	if cwd == "" {
		return
	}
	v, _ := h.Fs.Exists(cwd)
	if !v {
		return
	}
	anc := ompResolvePath(h, cwd)
	for {
		for _, sub := range []string{".omp", ".agents"} {
			dir := nativeJoin(anc, sub+"/skills")
			v2, _ := h.Fs.Exists(dir)
			if v2 {
				v3, _ := inside(h, dir, anc)
				if v3 {
					*roots = append(*roots, SkillRoot{Dir: dir, Source: "workspace-" + sub})
				}
			}
		}
		v2, _ := h.Fs.Exists(nativeJoin(anc, ".git"))
		if v2 {
			break
		}
		parent, err := rt.ParentPathIn(rt.HostFlavor(), anc)
		if err != nil {
			break
		}
		if parent == anc {
			break
		}
		anc = parent
	}

}

func skillRoots(h *Host, cwd string) []SkillRoot {
	var roots []SkillRoot
	ompWorkspaceRoots(h, cwd, &roots)
	plugin := ompPluginRoot(h)
	roots = append(roots, SkillRoot{Dir: nativeJoin(ompAgentDir(h), "skills"), Source: "user-omp"})
	roots = append(roots, SkillRoot{Dir: nativeJoin(plugin, "skills"), Source: "plugin"})
	roots = append(roots, SkillRoot{Dir: nativeJoin(plugin, ".antigravity-plugin/skills"), Source: "plugin-antigravity"})
	plugins := nativeJoin(homeDir(h), ".omp/plugins")
	mods := nativeJoin(plugins, "node_modules")
	for _, name := range ompEntries(h, mods) {
		dir := nativeJoin(mods, name)
		if strings.HasPrefix(name, "@") {
			for _, pkg := range ompEntries(h, dir) {
				roots = append(roots, SkillRoot{Dir: nativeJoin(dir, pkg+"/skills"), Source: "omp-node_modules:" + name + "/" + pkg})
			}
		} else {
			roots = append(roots, SkillRoot{Dir: nativeJoin(dir, "skills"), Source: "omp-node_modules:" + name})
		}
	}
	installed, _ := ompReadJSON(h, nativeJoin(plugins, "installed_plugins.json")).Get("plugins")
	for _, key := range ompKeys(installed) {
		installs, _ := installed.Get(key)
		if installs.IsList() {
			items := installs.Items()
			for i := range len(items) {
				path := streamString(items[i], []string{"installPath"})
				if !(path == "") {
					roots = append(roots, SkillRoot{Dir: nativeJoin(path, "skills"), Source: "omp-marketplace:" + key})
				}
			}
		}
	}
	return roots
}

func discoverSkills(h *Host, cwd string) rt.Map[string, DiscoveredSkill] {
	var skills rt.Map[string, DiscoveredSkill]
	for _, root := range skillRoots(h, cwd) {
		workspace := strings.HasPrefix(root.Source, "workspace-")
		base := ompResolvePath(h, root.Dir)
		for _, entry := range ompEntries(h, base) {
			dir := nativeJoin(base, entry)
			file := nativeJoin(dir, "SKILL.md")
			if workspace {
				v, _ := inside(h, dir, base)
				ok := !v
				if !ok {
					v2, _ := inside(h, file, dir)
					ok = !v2
				}
				if ok {
					continue
				}
			}
			meta, err := h.Fs.StatFollow(file)
			if err != nil {
				continue
			}
			if meta.Kind != sys.KindFile {
				continue
			}
			v3, _ := skillFile(h, file)
			fields := skillFrontmatter(v3)
			name, _ := fields.Get("name")
			if name == "" {
				name = entry
			}
			if skills.Lookup(name) == nil {
				v4, _ := fields.Get("description")
				skills.Insert(name, DiscoveredSkill{Dir: dir, Source: root.Source, Description: v4})
			}
		}
	}
	return skills
}

func skillNames(skills rt.Map[string, DiscoveredSkill]) []string {
	var names []string
	for _, name := range skills.Keys() {
		names = append(names, name)
	}
	rt.Sort(names)
	return names
}

func resolveSkillUri(h *Host, uri, cwd string) SkillUriResult {
	trimmed := rt.Trim(uri)
	if !strings.HasPrefix(rt.AsciiLower(trimmed), "skill://") {
		return SkillUriResult{Error: "Expected a skill://<name>[/<path>] URI, got " + jsonx.Encode(uri) + "."}
	}
	start := 8
	for start < len(trimmed) && trimmed[start] == 47 {
		start++
	}
	if start == len(trimmed) {
		return SkillUriResult{Error: "Missing skill name in `skill://` URI."}
	}
	rest := trimmed[start:len(trimmed)]
	i, ok := rt.Find(rest, "/")
	if !ok {
		i = len(rest)
	}
	name := rest[:i]
	var sub string
	if i+1 < len(rest) {
		sub = rest[i+1 : len(rest)]
	} else {
		sub = "SKILL.md"
	}
	if name == "." || name == ".." || strings.Contains(name, "\\") {
		return SkillUriResult{Error: "Invalid skill name " + jsonx.Encode(name) + "."}
	}
	first := sub[0]
	drive := (first >= 65 && first <= 90 || first >= 97 && first <= 122) && len(sub) > 1 && sub[1] == 58
	if strings.HasPrefix(sub, "/") || strings.HasPrefix(sub, "\\") || drive {
		return SkillUriResult{Error: "Skill subpath must be relative."}
	}
	skills := discoverSkills(h, cwd)
	found, ok2 := skills.Get(name)
	if !ok2 {
		return SkillUriResult{Error: "Skill " + jsonx.Encode(name) + " not found.", AvailableSkills: new(skillNames(skills))}
	}
	path := ompResolvePath(h, nativeJoin(found.Dir, rt.Replace(sub, "\\", "/")))
	v, _ := inside(h, path, found.Dir)
	if !v {
		return SkillUriResult{Error: "Refusing path traversal outside skill://" + name + "."}
	}
	meta, err := h.Fs.StatFollow(path)
	if err != nil {
		return SkillUriResult{Error: "Path " + jsonx.Encode(sub) + " does not exist in skill://" + name + "."}
	}
	canonical := "skill://" + name + "/" + sub
	if meta.Kind == sys.KindDir {
		return SkillUriResult{Uri: canonical, Source: found.Source, ResolvedPath: path, Entries: new(ompEntries(h, path))}
	}
	if meta.Kind != sys.KindFile {
		return SkillUriResult{Error: "Path " + jsonx.Encode(sub) + " is not a regular file in skill://" + name + "."}
	}
	content, err := skillFile(h, path)
	if err != nil {
		failure := err.(UsageError)
		return SkillUriResult{Error: "Failed to read " + canonical + ": " + failure.Message}
	}
	return SkillUriResult{Uri: canonical, Source: found.Source, ResolvedPath: path, Content: content}
}

func ompTruthy(value jsonx.Value) bool {
	if value.IsNull() {
		return false
	}
	if found := value.AsBool(); found != nil {
		return *found
	}
	if found2 := value.AsString(); found2 != nil {
		return !(*found2 == "")
	}
	if found3 := value.AsFloat(); found3 != nil {
		return *found3 != 0.0
	}
	return true
}

// Only names are exposed. Commands, arguments, URLs and values never enter the response.
func inspectMcpServers(h *Host, cwd string) []jsonx.Value {
	var files []SkillRoot
	if !(cwd == "") {
		files = append(files, SkillRoot{Dir: nativeJoin(cwd, ".omp/mcp.json"), Source: "workspace-.omp"})
		files = append(files, SkillRoot{Dir: nativeJoin(cwd, ".mcp.json"), Source: "workspace-.mcp"})
		files = append(files, SkillRoot{Dir: nativeJoin(cwd, "mcp.json"), Source: "workspace-mcp"})
	}
	files = append(files, SkillRoot{Dir: nativeJoin(ompAgentDir(h), "mcp.json"), Source: "user-omp"})
	var seen rt.Set[string]
	var servers []jsonx.Value
	for _, file := range files {
		doc := ompReadJSON(h, file.Dir)
		mapValue, _ := doc.Get("mcpServers")
		if !mapValue.IsObject() {
			v, _ := doc.Get("servers")
			mapValue = v
		}
		for _, name := range ompKeys(mapValue) {
			cfg, _ := mapValue.Get(name)
			if !cfg.IsObject() || !seen.Insert(name) {
				continue
			}
			var transport string
			v2, _ := cfg.Get("command")
			if v2.AsString() != nil {
				transport = "stdio"
			} else {
				transport = inspectMcpTransport(cfg, transport)
			}
			v5, _ := cfg.Get("env")
			env := ompKeys(v5)
			v6, _ := cfg.Get("headers")
			headers := ompKeys(v6)
			v7, _ := cfg.Get("disabled")
			disabled := ompTruthy(v7)
			raw := "{\"disabled\":" + strconv.FormatBool(disabled) + ",\"envKeys\":" + jsonx.Encode(env) + ",\"headerKeys\":" + jsonx.Encode(headers) + ",\"name\":" + jsonx.Encode(name) + ",\"scope\":" + jsonx.Encode(file.Source) + `,"transport":"` + transport + "\"}"
			v8, err := jsonx.Parse(raw)
			if err != nil {
				v8 = jsonx.Value{}
			}
			servers = append(servers, v8)
		}
	}
	return servers
}

func inspectMcpTransport(cfg jsonx.Value, transport string) string {
	v3, _ := cfg.Get("url")
	ok7 := v3.AsString() != nil
	if !ok7 {
		v4, _ := cfg.Get("serverUrl")
		ok7 = v4.AsString() != nil
	}
	if ok7 {
		transport = "http"
	} else {
		transport = "unknown"
	}
	return transport
}

func ompResolution(text string, failed bool) jsonx.Value {
	v, err := jsonx.Parse("{\"isError\":" + strconv.FormatBool(failed) + `,"content":[{"type":"text","text":` + jsonx.Encode(text) + "}]}")
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func ompUriResponse(result SkillUriResult) jsonx.Value {
	if !(result.Error == "") {
		var extra string
		if result.AvailableSkills != nil {
			extra = "\"availableSkills\":" + jsonx.Encode(*result.AvailableSkills) + ","
		} else {
			extra = ""
		}
		return ompResolution(prettyJSON("{"+extra+"\"error\":"+jsonx.Encode(result.Error)+"}"), true)
	}
	if result.Entries != nil {
		raw := "{\"entries\":" + jsonx.Encode(*result.Entries) + ",\"resolvedPath\":" + jsonx.Encode(result.ResolvedPath) + ",\"source\":" + jsonx.Encode(result.Source) + ",\"uri\":" + jsonx.Encode(result.Uri) + "}"
		return ompResolution(prettyJSON(raw), false)
	}
	return ompResolution(result.Content, false)
}

func ompSummary(h *Host, cwd, cli string) jsonx.Value {
	skills := discoverSkills(h, cwd)
	var rows []string
	for _, name := range skillNames(skills) {
		skill, ok := skills.Get(name)
		if !ok {
			continue
		}
		rows = append(rows, "{\"description\":"+jsonx.Encode(skill.Description)+",\"name\":"+jsonx.Encode(name)+",\"source\":"+jsonx.Encode(skill.Source)+"}")
	}
	servers := inspectMcpServers(h, cwd)
	plugin := ompPluginRoot(h)
	json := "{\"mcpServers\":" + jsonx.Encode(servers) + ",\"omp\":" + cli + ",\"pluginRoot\":" + jsonx.Encode(plugin) + ",\"skills\":[" + strings.Join(rows, ",") + "],\"skillsCount\":" + strconv.Itoa(len(rows)) + "}"
	return ompResolution(prettyJSON(json), false)
}

func handleOmpResolve(h *Host, args jsonx.Value) jsonx.Value {
	raw := rt.Trim(streamString(args, []string{"cwd"}))
	var cwd string
	if raw == "" {
		cwd = ""
	} else {
		cwd = ompResolvePath(h, raw)
	}
	uri := rt.Trim(streamString(args, []string{"uri"}))
	if !(uri == "") {
		return ompUriResponse(resolveSkillUri(h, uri, cwd))
	}
	return ompSummary(h, cwd, jsonx.Encode(inspectOmpCLI(h)))
}
