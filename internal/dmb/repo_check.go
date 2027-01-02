package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

var repoLocalOnlyDirs []string = []string{".git", ".scratch", ".worktrees", "__pycache__", ".venv", "node_modules", "target"}

var repoWhiteLabelExempt []string = []string{"trending", "evals/workflows", "docs/evidence", "docs/research/community-skills-review.md", "docs/research/popular-skills-gap-audit.md", "plugins/deepmodebot/skills/deepmodebot/assets/repo-references.json", "docs/research/youtube-learning/history-recovery.md", "native/data/repo-references.json"}

var repoLibrarySkills []string = []string{"agent-harnesses", "app-automation-relay", "cloud-devsecops", "deep-learning", "domain-rules", "frontend-ui", "motion-graphics", "office-documents", "secrets-and-auth", "seo-and-geo", "software-architecture"}

type RepoCheck struct {
	OK       bool     `json:"ok"`
	Root     string   `json:"root,required"`
	Problems []string `json:"problems"`
	Notes    []string `json:"notes"`
	Fixed    []string `json:"fixed"`
}

func repoJSON(h *Host, rel string, report *RepoCheck) *jsonx.Value {
	path := nativeJoin(report.Root, rel)
	if !fileExists(h, path) {
		return nil
	}
	text, err := h.Fs.ReadText(path)
	if err != nil {
		report.Problems = append(report.Problems, rel+": unreadable")
		return nil
	}
	subject := rt.Try(jsonx.Parse(text))
	if subject.Err == nil {
		return new(subject.Value)
	}
	bad := subject.Err.(jsonx.Bad)
	report.Problems = append(report.Problems, rel+": "+seoJSONError(text, bad))
	return nil
}

type RepoVersion struct {
	Source string
	Value  *string
}

func repoMarketplaces(h *Host, report *RepoCheck) rt.Map[string, []RepoVersion] {
	var versions rt.Map[string, []RepoVersion]
	for _, rel := range []string{".omp-plugin/marketplace.json", ".claude-plugin/marketplace.json", ".agents/plugins/marketplace.json"} {
		found := repoJSON(h, rel, report)
		if found == nil {
			continue
		}
		var data jsonx.Value = *found
		metadata, _ := data.Get("metadata")
		for _, plugin := range rulesRows(data, "plugins") {
			v, _ := plugin.Get("name")
			name := v.AsString()
			source, _ := plugin.Get("source")
			var path *string
			if source.IsObject() {
				v2, _ := source.Get("path")
				path = v2.AsString()
			} else {
				path = source.AsString()
			}
			if path != nil && !wsIsDir(h, nativeJoin(report.Root, *path)) {
				label := rt.Or(name, "?")
				report.Problems = append(report.Problems, rel+": plugin "+label+" source "+*path+" is missing")
			}
			policy, _ := plugin.Get("policy")
			if rel == ".agents/plugins/marketplace.json" && wsStateText(policy, "authentication") == "NONE" {
				report.Problems = append(report.Problems, rel+": policy.authentication 'NONE' is rejected by codex-cli")
			}
			if name == nil {
				continue
			}
			entries, _ := versions.GetClone(*name)
			v2, _ := metadata.Get("version")
			if found2 := v2.AsString(); found2 != nil {
				entries = append(entries, RepoVersion{Source: rel + "#metadata.version", Value: new(*found2)})
			}
			v4 := rel + "#plugins[" + *name + "].version"
			v3, _ := plugin.Get("version")
			entries = append(entries, RepoVersion{Source: v4, Value: v3.AsString()})
			versions.Insert(*name, entries)
		}
	}
	return versions
}

func repoManifest(h *Host, data jsonx.Value, rel, folder string, report *RepoCheck) {
	name := wsStateText(data, "name")
	if findRule(compileRule("^[a-z0-9]+(-[a-z0-9]+)*$"), name, 0) == nil {
		report.Problems = append(report.Problems, rel+": invalid or missing kebab-case name "+simDebug(name))
	} else if name != folder {
		report.Problems = append(report.Problems, rel+": name "+simDebug(name)+" does not match folder "+simDebug(folder))
	}
	for _, key := range []string{"description", "version"} {
		if rt.Trim(wsStateText(data, key)) == "" {
			report.Problems = append(report.Problems, rel+": missing "+key)
		}
	}
	if found := data.Lookup("logo"); found != nil {
		dir := nativeJoin(report.Root, "plugins/"+folder)
		if !fileExists(h, nativeJoin(dir, rt.Or(found.AsString(), ""))) {
			report.Problems = append(report.Problems, rel+": logo "+orderedJSON(*found)+" does not exist")
		}
	}
}

func repoVersions(folder string, versions []RepoVersion, report *RepoCheck) {
	var parts []string
	var distinct rt.Set[string]
	for _, v := range versions {
		var shown string
		if v.Value != nil {
			shown = "Some(" + simDebug(*v.Value) + ")"
		} else {
			shown = "None"
		}
		parts = append(parts, v.Source+"="+shown)
		distinct.Insert(rt.Or(v.Value, ""))
	}
	if distinct.Has("") || distinct.Len() > 1 {
		detail := strings.Join(parts, ", ")
		report.Problems = append(report.Problems, "plugins/"+folder+": version mismatch across manifests ("+detail+")")
	}
}

func repoPluginFile(h *Host, folder, sub string, report *RepoCheck) *RepoVersion {
	rel := "plugins/" + folder + "/" + sub
	found := repoJSON(h, rel, report)
	if found == nil {
		return nil
	}
	var data jsonx.Value = *found
	if !data.IsObject() {
		report.Problems = append(report.Problems, rel+": root must be a JSON object")
		return nil
	}
	values := data.Items()
	if sub == "hooks.json" {
		for i := range len(values) {
			if !values[i].IsObject() {
				report.Problems = append(report.Problems, rel+": each top-level hook entry must be an object")
				break
			}
		}
	} else if sub == "mcp_config.json" {
		v, _ := data.Get("mcpServers")
		if !v.IsObject() {
			report.Problems = append(report.Problems, rel+": mcpServers must be an object")
		}
	} else if strings.HasSuffix(sub, "plugin.json") {
		if !strings.HasPrefix(sub, ".claude-plugin") {
			repoManifest(h, data, rel, folder, report)
		}
		v, _ := data.Get("version")
		return new(RepoVersion{Source: rel, Value: v.AsString()})
	}
	return nil
}

func repoPlugins(h *Host, report *RepoCheck) {
	market := repoMarketplaces(h, report)
	folders := skillSubdirs(h, nativeJoin(report.Root, "plugins"))
	rt.Sort(folders)
	for _, folder := range folders {
		versions, _ := market.GetClone(folder)
		for _, sub := range []string{".claude-plugin/plugin.json", ".antigravity-plugin/plugin.json", ".codex-plugin/plugin.json", "hooks/hooks.json", "hooks.json", "mcp_config.json"} {
			if found := repoPluginFile(h, folder, sub, report); found != nil {
				versions = append(versions, *found)
			}
		}
		repoVersions(folder, versions, report)
		agents := nativeJoin(report.Root, "plugins/"+folder+"/agents")
		v, _ := h.Fs.List(agents)
		for _, item := range v {
			name := item.Name
			if len(name) <= 3 || !strings.HasSuffix(name, ".md") || !fileExists(h, nativeJoin(agents, name)) {
				continue
			}
			stem := name[:len(name)-3]
			if fileExists(h, nativeJoin(agents, stem+"/agent.md")) {
				report.Problems = append(report.Problems, "plugins/"+folder+"/agents/"+name+" duplicates plugins/"+folder+"/agents/"+stem+"/agent.md")
			}
		}
	}
}

func repoCheckFiles(h *Host, root string) []string {
	stack := []string{""}
	var files []string
	for !(len(stack) == 0) {
		parent, ok := rt.Pop(&stack)
		if !ok {
			break
		}
		v, _ := h.Fs.List(nativeJoin(root, parent))
		for _, item := range v {
			rel := graphJoin(parent, item.Name)
			if item.Kind == sys.KindDir {
				if !slices.Contains(repoLocalOnlyDirs, item.Name) {
					stack = append(stack, rel)
				}
			} else if item.Kind == sys.KindFile {
				files = append(files, rel)
			}
		}
	}
	slices.SortStableFunc(files, gatePathOrder)
	return files
}

func repoHeader(text string) *rt.Tuple2[rt.Map[string, string], int] {
	if !strings.HasPrefix(text, "---\n") {
		return nil
	}
	rest := text[4:len(text)]
	end, ok := rt.Find(rest, "\n---\n")
	if !ok {
		return nil
	}
	var fields rt.Map[string, string]
	for _, line := range rt.Lines(rest[:end]) {
		if strings.HasPrefix(line, " ") {
			continue
		}
		pair := rt.SplitN(line, ":", 2)
		if len(pair) == 2 {
			fields.Insert(rt.Trim(pair[0]), mdTrim(rt.Trim(pair[1]), "\""))
		}
	}
	return new(rt.Tuple2[rt.Map[string, string], int]{A: fields, B: len(rest) - end - 5})
}

func repoSkills(h *Host, files []string, report *RepoCheck) {
	var siblings rt.Set[string]
	var skills []string
	for _, rel := range files {
		if strings.HasSuffix(rel, "/SKILL.md") && (strings.HasPrefix(rel, "plugins/") || strings.HasPrefix(rel, ".omp/skills/") || strings.HasPrefix(rel, ".agents/skills/")) {
			v, _ := rt.FileName(graphParent(rel))
			siblings.Insert(v)
			skills = append(skills, rel)
		}
	}
	for _, rel2 := range skills {
		raw, err := h.Fs.ReadText(nativeJoin(report.Root, rel2))
		if err != nil {
			continue
		}
		norm := rt.Replace(raw, "\r\n", "\n")
		body := len(norm)
		dir := graphParent(rel2)
		folder, _ := rt.FileName(dir)
		if found := repoHeader(norm); found != nil {
			body = found.B
			name, _ := found.A.Get("name")
			ok3 := name == ""
			if !ok3 {
				v, _ := found.A.Get("description")
				ok3 = v == ""
			}
			if ok3 {
				report.Problems = append(report.Problems, rel2+": frontmatter needs name and description")
			} else if name != folder {
				report.Problems = append(report.Problems, rel2+": name "+simDebug(name)+" does not match folder "+simDebug(folder))
			}
		} else {
			report.Problems = append(report.Problems, rel2+": missing frontmatter")
		}
		if !strings.HasPrefix(rel2, "plugins/") {
			continue
		}
		if body > 24000 {
			report.Problems = append(report.Problems, rel2+": body is "+strconv.Itoa(body)+" bytes (max 24000 under Antigravity's 24 KB limit)")
		}
		for _, issue := range checkOneSkill(h, nativeJoin(report.Root, dir), siblings) {
			if !strings.Contains(issue, "not installed here") {
				report.Problems = append(report.Problems, "skill-check: "+issue)
			}
		}
	}
}

func repoSkillRoots(h *Host, root, rel string) []string {
	parent := graphParent(rel)
	dir := parent
	for !fileExists(h, nativeJoin(root, graphJoin(dir, "SKILL.md"))) {
		if dir == "" {
			return []string{}
		}
		dir = graphParent(dir)
	}
	skill := nativeJoin(root, dir)
	dirs := []string{nativeJoin(root, parent), skill}
	parents := []string{nativeJoin(root, "plugins/deepmodebot/skills")}
	if result := rt.Try(rt.ParentPathIn(rt.HostFlavor(), skill)); result.Err == nil {
		parents = append(parents, result.Value)
	}
	for _, base := range parents {
		v, _ := h.Fs.List(base)
		for _, item := range v {
			path := nativeJoin(base, item.Name)
			if fileExists(h, nativeJoin(path, "SKILL.md")) {
				dirs = append(dirs, path)
			}
		}
	}
	return dirs
}

func repoMarkdown(h *Host, rel, text string, patterns rt.Map[string, Pattern], report *RepoCheck) {
	ln := 0
	for _, line := range rt.Lines(text) {
		ln++
		if len(line) > 760 {
			report.Problems = append(report.Problems, rel+":"+strconv.Itoa(ln)+": line is "+strconv.Itoa(len(line))+" bytes (max 760)")
		}
	}
	if !strings.Contains(text, "references/") && !strings.Contains(text, ".md#") {
		return
	}
	dirs := repoSkillRoots(h, report.Root, rel)
	if len(dirs) == 0 {
		return
	}
	for _, hit := range captures(patterns, "link", text) {
		link := hit.Groups[0]
		var exists bool
		found := false
		for _, dir := range dirs {
			if fileExists(h, nativeJoin(dir, link)) {
				exists = true
				found = true
				break
			}
		}
		if !found {
			exists = false
		}
		if !exists {
			report.Problems = append(report.Problems, rel+": broken link "+link)
		}
	}
	for _, hit2 := range captures(patterns, "anchor", text) {
		report.Problems = append(report.Problems, rel+": anchor link "+hit2.Groups[0]+" (omp can't read anchors; link the file)")
	}
}

func repoExempt(rel, name string) bool {
	upper := rt.AsciiUpper(name)
	if strings.HasPrefix(upper, "LICENSE") || strings.HasPrefix(upper, "NOTICE") {
		return true
	}
	for _, prefixValue := range repoWhiteLabelExempt {
		if rel == prefixValue || strings.HasPrefix(rel, prefixValue+"/") {
			return true
		}
	}
	return false
}

// The scanner's own inputs are allowed only as exact declarations. Comments,
// other statements and every other file still go through the full matcher.
func repoIdentityDeclaration(line string) bool {
	for _, item := range []struct{ name, value string }{
		{"wfPlugin", wfPlugin}, {"wfSkills", wfSkills}, {"wfPluginRepo", wfPluginRepo}, {"wfSkillsRepo", wfSkillsRepo},
		{"wfMode", wfMode}, {"repoReviewTool", repoReviewTool}, {"repoMatchHints", repoMatchHints}, {"repoBanned", repoBanned},
	} {
		head := "const " + item.name + " string = "
		if line == head+strconv.Quote(item.value) || line == head+"`"+item.value+"`" || line == head+"\""+item.value+"\"" {
			return true
		}
	}
	return false
}

func repoBannedCandidate(text string, hints []string) bool {
	low := rt.AsciiLower(text)
	for _, needle := range hints {
		if strings.Contains(low, needle) {
			return true
		}
	}
	return false
}

func repoCheckNames(h *Host, rel, path string, banned Pattern, hints []string, report *RepoCheck) {
	if findRule(banned, rel, 0) != nil {
		report.Problems = append(report.Problems, rel+": banned name in path")
	}
	raw, err := h.Fs.Read(path)
	if err != nil {
		return
	}
	bytesValue := raw
	for i := range min(4096, len(bytesValue)) {
		if bytesValue[i] == 0 {
			return
		}
	}
	text := rt.Lossy(bytesValue)
	if !repoBannedCandidate(text, hints) {
		return
	}
	ln := 0
	for _, line := range rt.Lines(text) {
		ln++
		if !repoBannedCandidate(line, hints) {
			continue
		}
		if rel == "internal/dmb/upstream.go" && repoIdentityDeclaration(line) {
			continue
		}
		if found := findRule(banned, line, 0); found != nil {
			report.Problems = append(report.Problems, rel+":"+strconv.Itoa(ln)+": banned name "+simDebug(rt.Trim(found.Groups[0])))
		}
	}
}

func repoSources(h *Host, files []string, report *RepoCheck) {
	var patterns rt.Map[string, Pattern]
	patterns.Insert("link", compileRule(`references/[\w\-/]+\.md`))
	patterns.Insert("anchor", compileRule(`[\w\-]+\.md#[\w\-]+`))
	banned := compileRule(repoBanned)
	hints := rt.Split(repoMatchHints, "|")
	for _, rel := range files {
		name, _ := rt.FileName(rel)
		path := nativeJoin(report.Root, rel)
		if strings.HasSuffix(name, ".md") && len(name) > 3 {
			if result := rt.Try(devRead(h, path)); result.Err == nil {
				repoMarkdown(h, rel, result.Value, patterns, report)
			}
		}
		if repoExempt(rel, name) {
			continue
		}
		repoCheckNames(h, rel, path, banned, hints, report)
	}
}

const repoSkill string = "plugins/deepmodebot/skills/deepmodebot"

func repoMdNames(h *Host, dir string) []string {
	var out []string
	v, _ := h.Fs.List(dir)
	for _, item := range v {
		if len(item.Name) > 3 && strings.HasSuffix(item.Name, ".md") {
			out = append(out, item.Name)
		}
	}
	return out
}

func repoReadmeCounts(text string) *string {
	pat := compileRule(`(\d+) playbooks, (\d+) principles and (\d+) techniques`)
	found := findRule(pat, text, 0)
	if found == nil {
		return nil
	}
	m := *found
	a, err := rt.ParseCount(m.Groups[1])
	if err != nil {
		return nil
	}
	b, err := rt.ParseCount(m.Groups[2])
	if err != nil {
		return nil
	}
	c, err := rt.ParseCount(m.Groups[3])
	if err != nil {
		return nil
	}
	return new("(" + strconv.Itoa(a) + ", " + strconv.Itoa(b) + ", " + strconv.Itoa(c) + ")")
}

func repoReferenceCriteria(h *Host, refs string, groups rt.Map[string, []string], report *RepoCheck) {
	for _, kind := range []string{"playbooks", "techniques"} {
		v, _ := groups.GetClone(kind)
		for _, name := range v {
			rel := refs + "/" + kind + "/" + name
			text, err := h.Fs.ReadText(nativeJoin(report.Root, rel))
			if err != nil {
				continue
			}
			if !strings.Contains(text, "Done when") {
				report.Problems = append(report.Problems, rel+": no 'Done when' completion criterion")
			}
		}
	}
}

func repoReferenceCatalog(h *Host, refs string, groups rt.Map[string, []string], report *RepoCheck) {
	catalog := refs + "/catalog.md"
	file := nativeJoin(report.Root, catalog)
	if !fileExists(h, file) {
		report.Problems = append(report.Problems, catalog+": missing catalog.md")
	} else if result := rt.Try(devRead(h, file)); result.Err == nil {
		for _, kind := range []string{"playbooks", "principles", "techniques"} {
			v, _ := groups.GetClone(kind)
			for _, name := range v {
				stem := name[:len(name)-3]
				if !strings.Contains(result.Value, name) && !strings.Contains(result.Value, "`"+stem+"`") {
					report.Problems = append(report.Problems, catalog+": missing entry for "+kind+"/"+name)
				}
			}
		}
	}
}

func repoReferences(h *Host, report *RepoCheck) {
	refs := repoSkill + "/references"
	var groups rt.Map[string, []string]
	var counts []string
	for _, kind := range []string{"playbooks", "principles", "techniques"} {
		names := repoMdNames(h, nativeJoin(report.Root, refs+"/"+kind))
		counts = append(counts, strconv.Itoa(len(names)))
		groups.Insert(kind, names)
	}
	if result := rt.Try(devRead(h, nativeJoin(report.Root, "README.md"))); result.Err == nil {
		actual := "(" + strings.Join(counts, ", ") + ")"
		count := repoReadmeCounts(result.Value)
		if !rt.Equal(count, new(actual)) {
			var said string
			if count != nil {
				said = "Some(" + *count + ")"
			} else {
				said = "None"
			}
			report.Problems = append(report.Problems, "README.md: says "+said+" playbooks, principles, techniques; folders hold "+actual)
		}
	}
	repoReferenceCriteria(h, refs, groups, report)
	repoReferenceCatalog(h, refs, groups, report)
	skill, err := h.Fs.ReadText(nativeJoin(report.Root, repoSkill+"/SKILL.md"))
	if err != nil {
		return
	}
	v, v2 := rt.Find(rt.Replace(skill, "\r\n", "\n"), "\n## Routes\n")
	at := rt.TryOK(v, v2, rt.NotFound{})
	if at.Err == nil && at.Value <= 20000 {
		return
	}
	var offset string
	if at.Err == nil {
		offset = "Some(" + strconv.Itoa(at.Value) + ")"
	} else {
		offset = "None"
	}
	report.Problems = append(report.Problems, repoSkill+"/SKILL.md: '## Routes' starts at byte "+offset+"; rules before it must fit in 20000 bytes")
}

func repoSlashes(text string) rt.Set[string] {
	var out rt.Set[string]
	pat := compileRule(`(?:activation:\s*Regex::new|active\s*:=\s*compileRule)\(\s*(?:r#?)?"[^"]*\(\?:deepmodebot:\)\?\(\?:([a-z0-9|-]+)\)`)
	if found := findRule(pat, text, 0); found != nil {
		for _, name := range rt.Split(found.Groups[1], "|") {
			if !(rt.Trim(name) == "") {
				out.Insert("/" + rt.Trim(name))
			}
		}
	}
	if out.Len() == 0 {
		list := compileRule(`const\s+SLASH_COMMANDS\s*=\s*\[([\s\S]*?)\];`)
		if found2 := findRule(list, text, 0); found2 != nil {
			var patterns rt.Map[string, Pattern]
			patterns.Insert("cmd", compileRule(`"(/[^"]+)"`))
			for _, m := range captures(patterns, "cmd", found2.Groups[1]) {
				out.Insert(m.Groups[1])
			}
		}
	}
	return out
}

func repoCommands(h *Host, report *RepoCheck) {
	legacy := "native/crates/dmb-hooks/src/agy.rs"
	rel := "internal/dmb/hook_agy_session.go"
	if !wsIsDir(h, nativeJoin(report.Root, "internal/dmb")) && fileExists(h, nativeJoin(report.Root, legacy)) {
		rel = legacy
	}
	path := nativeJoin(report.Root, rel)
	dir := nativeJoin(report.Root, "plugins/deepmodebot/commands")
	if fileExists(h, path) {
		v, err := h.Fs.ReadText(path)
		if err != nil {
			report.Problems = append(report.Problems, rel+": unreadable")
			return
		}
		commands := repoSlashes(v)
		for _, name := range repoMdNames(h, dir) {
			token := "/" + name[:len(name)-3]
			if !commands.Has(token) {
				report.Problems = append(report.Problems, rel+": activation slash commands missing "+simDebug(token))
			}
		}
	} else if wsIsDir(h, dir) && wsIsDir(h, nativeJoin(report.Root, "native")) {
		report.Problems = append(report.Problems, rel+": missing Antigravity hook guard for slash-command parity check")
	}
}

// Compare checkout versions to one another, not to the checking executable.
func repoRuntimeVersions(h *Host, report *RepoCheck) {
	source := "internal/dmb/version.go"
	if !fileExists(h, nativeJoin(report.Root, source)) {
		return
	}
	found := repoJSON(h, "package.json", report)
	if found == nil {
		return
	}
	var packageValue jsonx.Value = *found
	version := wsStateText(packageValue, "version")
	if version == "" {
		report.Problems = append(report.Problems, "package.json: missing version")
		return
	}
	if text, err := h.Fs.ReadText(nativeJoin(report.Root, source)); err != nil {
		report.Problems = append(report.Problems, source+": unreadable")
	} else {
		rule := compileRule(`^const\s+dmbVersion\b[^"]*"([^"]+)"`)
		declared := ""
		for _, line := range rt.Lines(text) {
			if match := findRule(rule, rt.Trim(line), 0); match != nil {
				declared = match.Groups[1]
				break
			}
		}
		if declared != version {
			report.Problems = append(report.Problems, source+": version mismatch with package.json (expected "+version+", found "+simDebug(declared)+")")
		}
	}
	if found2 := repoJSON(h, "prebuilt/manifest.json", report); found2 != nil {
		if wsStateText(*found2, "version") != version {
			report.Problems = append(report.Problems, "prebuilt/manifest.json: version mismatch with package.json (expected "+version+")")
		}
		if wsStateText(*found2, "runtime") != runtimeName {
			report.Problems = append(report.Problems, "prebuilt/manifest.json: expected Go runtime")
		}
	}
}

func repoLibrary(h *Host, today int64, report *RepoCheck) {
	pat := compileRule(`^\s+as-of:\s*"?(\d{4}-\d{2}-\d{2})"?\s*$`)
	for _, name := range repoLibrarySkills {
		rel := "plugins/deepmodebot/skills/" + name + "/SKILL.md"
		text, err := h.Fs.ReadText(nativeJoin(report.Root, rel))
		if err != nil {
			continue
		}
		head := rt.SplitN(text, "\n---\n", 2)
		var date string
		found := false
		for _, line := range rt.Lines(head[0]) {
			if found2 := findRule(pat, line, 0); found2 != nil {
				date = found2.Groups[1]
				found = true
				break
			}
		}
		if !found {
			date = ""
		}
		if date == "" {
			report.Problems = append(report.Problems, rel+": frontmatter needs metadata.as-of: YYYY-MM-DD")
			continue
		}
		when, err := rt.ParseTime(date + "T00:00:00Z")
		if err != nil {
			continue
		}
		if today-when.Ns/86400000000000 > 120 {
			report.Notes = append(report.Notes, name+" facts are as of "+date+", over 120 days old")
		}
	}
}

func repoEmbedded(h *Host, fix bool, report *RepoCheck) {
	rel := "docs/llms-full.txt"
	path := nativeJoin(report.Root, rel)
	if !fileExists(h, path) {
		return
	}
	text, err := h.Fs.ReadText(path)
	if err != nil {
		return
	}
	norm := rt.Replace(text, "\r\n", "\n")
	brand := ompReadJSON(h, nativeJoin(report.Root, "brand/brand.json"))
	repo := mdTrim(rt.Trim(wsStateText(brand, "repo")), "/")
	if repo == "" {
		repo = "TimothyVang/deepmodebot"
	}
	base := "https://github.com/" + repo + "/blob/main/"
	var patterns rt.Map[string, Pattern]
	patterns.Insert("source", compileRule(`\n\n---\n\nSource: (\S+)\n\n`))
	entries := captures(patterns, "source", norm)
	if len(entries) == 0 {
		return
	}
	var fresh strings.Builder
	fresh.WriteString(norm[:entries[0].Start])
	allFound := true
	for _, entry := range entries {
		url := entry.Groups[1]
		if !strings.HasPrefix(url, base) {
			allFound = false
			report.Problems = append(report.Problems, rel+": Source URL does not match expected repo base "+base+": "+url)
			continue
		}
		source := url[len(base):len(url)]
		file := nativeJoin(report.Root, source)
		v, _ := inside(h, file, report.Root)
		if !v {
			allFound = false
			report.Problems = append(report.Problems, rel+": embedded source file outside project: "+source)
			continue
		}
		raw, err := h.Fs.ReadText(file)
		if err != nil {
			allFound = false
			report.Problems = append(report.Problems, rel+": embedded source file missing: "+source)
			continue
		}
		fresh.WriteString(`

---

Source: ` + url + "\n\n" + rt.Trim(rt.Replace(raw, "\r\n", "\n")) + "\n")
	}
	if !allFound || fresh.String() == norm {
		return
	}
	if !fix {
		report.Problems = append(report.Problems, rel+": embedded files are stale; run `dmb check --fix`")
		return
	}
	ok := cqSymlink(h, path)
	if !ok {
		v, _ := inside(h, path, report.Root)
		ok = !v
	}
	if ok {
		report.Problems = append(report.Problems, rel+": refusing to replace linked or external file")
		return
	}
	if err := h.Fs.WriteAtomic(path, []byte(fresh.String())); err != nil {
		failure := err.(sys.IoError)
		report.Problems = append(report.Problems, rel+": "+gateMapError(failure.Kind))
		return
	}
	report.Fixed = append(report.Fixed, rel)
}

func repoAgents(h *Host, report *RepoCheck) {
	if !fileExists(h, nativeJoin(report.Root, "AGENTS.md")) {
		return
	}
	var issues []string
	for _, rel := range []string{"AGENTS.md", "CLAUDE.md", ".omp/RULES.md"} {
		text, err := h.Fs.ReadText(nativeJoin(report.Root, rel))
		if err != nil {
			issues = append(issues, rel+" is missing")
			continue
		}
		lines := rt.Lines(text)
		if rel == "CLAUDE.md" {
			var found bool
			found2 := false
			for _, line := range lines {
				if rt.Trim(line) == "@AGENTS.md" {
					found = true
					found2 = true
					break
				}
			}
			if !found2 {
				found = false
			}
			if !found {
				issues = append(issues, "CLAUDE.md does not import @AGENTS.md")
			}
			continue
		}
		var budget int
		if rel == "AGENTS.md" {
			budget = 200
		} else {
			budget = 120
		}
		if len(lines) > budget {
			issues = append(issues, rel+" has "+strconv.Itoa(len(lines))+" lines (> "+strconv.Itoa(budget)+" budget)")
		}
		if !strings.Contains(text, "<!-- deepmodebot:begin") || !strings.Contains(text, "<!-- deepmodebot:end -->") {
			issues = append(issues, rel+" missing managed deepmodebot block markers")
		}
	}
	if !(len(issues) == 0) {
		report.Notes = append(report.Notes, "AGENTS.md generated block may need refresh (`dmb gate agents build`): "+strings.Join(issues, "; "))
	}
}

func repoCheck(h *Host, root string, fix bool, today int64) RepoCheck {
	report := RepoCheck{Root: root}
	repoPlugins(h, &report)
	repoRuntimeVersions(h, &report)
	files := repoCheckFiles(h, root)
	repoSkills(h, files, &report)
	repoSources(h, files, &report)
	if wsIsDir(h, nativeJoin(root, repoSkill)) {
		repoReferences(h, &report)
		repoCommands(h, &report)
		repoLibrary(h, today, &report)
	}
	repoEmbedded(h, fix, &report)
	repoAgents(h, &report)
	report.OK = len(report.Problems) == 0
	return report
}

func repoCheckCLI(h *Host, args []string) (byte, error) {
	var root *string
	fix := false
	json := false
	i := 0
	for i < len(args) {
		arg := args[i]
		i++
		if arg == "-h" || arg == "--help" {
			if err := h.Stdio.Write([]byte("Usage: dmb check [--root DIR] [--fix] [--json]\n")); err != nil {
				return 0, err
			}
			return 0, nil
		}
		if arg == "--root" && i < len(args) {
			root = new(args[i])
			i++
		} else if arg == "--fix" {
			fix = true
		} else if arg == "--json" {
			json = true
		} else {
			h.Stdio.Eprintln("check: unknown option or missing value " + arg)
			return 2, nil
		}
	}
	if root != nil && (*root == "" || strings.HasPrefix(*root, "-")) {
		h.Stdio.Eprintln("check: --root requires a directory")
		return 2, nil
	}
	report := repoCheck(h, devRoot(h, root), fix, h.Clock.Wall().Ns/86400000000000)
	if json {
		if err := h.Stdio.Write([]byte(prettyJSON(jsonx.Encode(report)) + "\n")); err != nil {
			return 0, err
		}
	} else {
		for _, file := range report.Fixed {
			if err := h.Stdio.Write([]byte("fixed: " + file + "\n")); err != nil {
				return 0, err
			}
		}
		for _, note := range report.Notes {
			if err := h.Stdio.Write([]byte("note: " + note + "\n")); err != nil {
				return 0, err
			}
		}
		if report.OK {
			if err := h.Stdio.Write([]byte("OK\n")); err != nil {
				return 0, err
			}
		}
		for _, issue := range report.Problems {
			if err := h.Stdio.Write([]byte(issue + "\n")); err != nil {
				return 0, err
			}
		}
	}
	if report.OK {
		return 0, nil
	}
	return 1, nil
}
