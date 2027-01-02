package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type MenuEntry struct {
	Kind    string
	File    string
	Summary string
	Dir     string
}

type MenuCatalog struct {
	Playbooks        rt.Map[string, MenuEntry]
	Modes            rt.Map[string, MenuEntry]
	Skills           rt.Map[string, MenuEntry]
	Techniques       int
	References       int
	TechniqueEntries rt.Map[string, MenuEntry]
	ReferenceEntries rt.Map[string, MenuEntry]
}

func menuUnquote(text string, quote byte) string {
	i := 0
	end := len(text)
	for i < end && text[i] == quote {
		i++
	}
	for i < end && text[end-1] == quote {
		end--
	}
	return text[i:end]
}

func menuDescription(lines []string, end int) string {
	for i := 1; i < end; i++ {
		line := lines[i]
		if !strings.HasPrefix(line, "description:") {
			continue
		}
		val := menuUnquote(menuUnquote(rt.Trim(line[12:len(line)]), 34), 39)
		if !ciIn([]string{"", ">", "|", ">-", "|-"}, val) {
			return firstChars(val, 140)
		}
		var collected []string
		for j := i + 1; j < end; j++ {
			part := lines[j]
			if !strings.HasPrefix(part, " ") && !strings.HasPrefix(part, "\t") || rt.Trim(part) == "" {
				break
			}
			collected = append(collected, rt.Trim(part))
		}
		if !(len(collected) == 0) {
			return firstChars(strings.Join(collected, " "), 140)
		}
	}
	return ""
}

func menuSummary(raw string) string {
	lines := rt.Split(raw, "\n")
	body := 0
	if !(len(lines) == 0) && rt.Trim(lines[0]) == "---" {
		end := 1
		for end < len(lines) && end < 30 && rt.Trim(lines[end]) != "---" {
			end++
		}
		if end < len(lines) && end < 30 {
			body = end + 1
			description := menuDescription(lines, end)
			if !(description == "") {
				return description
			}
		}
	}
	end := len(lines)
	for i := body; i < end; i++ {
		if i >= body+15 {
			break
		}
		line := rt.Trim(lines[i])
		if !(line == "") && !strings.HasPrefix(line, "#") && line != "---" {
			return firstChars(line, 140)
		}
	}
	return ""
}

func readMenuEntry(h *Host, kind, file string, paths rt.Tuple2[string, string]) MenuEntry {
	path, dir := paths.A, paths.B
	raw, _ := h.Fs.ReadText(path)
	return MenuEntry{Kind: kind, File: file, Summary: menuSummary(raw), Dir: dir}
}

func menuCollectSkills(h *Host, catalog *MenuCatalog, dir string, skip, kind string) {
	v, _ := h.Fs.List(dir)
	for _, entry := range v {
		name := entry.Name
		if name == skip {
			continue
		}
		mode := "skill://" + name
		if catalog.Skills.Lookup(mode) != nil {
			continue
		}
		path := nativeJoin(dir, name+"/SKILL.md")
		if fileExists(h, path) {
			skill := readMenuEntry(h, kind, mode, rt.Tuple2[string, string]{A: path, B: nativeJoin(dir, name)})
			catalog.Skills.Insert(mode, skill)
		}
	}
}

func menuPlaybooks(h *Host, catalog *MenuCatalog, base string) {
	for _, kind := range []string{"playbook", "technique"} {
		var rel string
		if kind == "playbook" {
			rel = "references/playbooks"
		} else {
			rel = "references/techniques"
		}
		dir := nativeJoin(base, rel)
		v, _ := h.Fs.List(dir)
		for _, entry := range v {
			name := entry.Name
			if !strings.HasSuffix(name, ".md") || len(name) <= 3 {
				continue
			}
			mode := name[:len(name)-3]
			item := readMenuEntry(h, kind, rel+"/"+name, rt.Tuple2[string, string]{A: nativeJoin(dir, name), B: base})
			if kind == "playbook" {
				catalog.Playbooks.Insert(mode, item)
			} else {
				catalog.TechniqueEntries.Insert(mode, item)
				catalog.Techniques++
			}
			catalog.Modes.Insert(mode, item)
		}
	}
}

func menuCatalog(h *Host, repo string) MenuCatalog {
	catalog := MenuCatalog{Playbooks: rt.Map[string, MenuEntry]{}, Modes: rt.Map[string, MenuEntry]{}, Skills: rt.Map[string, MenuEntry]{}}
	if found := skillsParent(h, repo); found != nil {
		override := rt.Or(h.Env.Var("DEEPMODEBOT_SKILL_DIR"), "")
		var base string
		if !(override == "") && fileExists(h, nativeJoin(override, "SKILL.md")) {
			base = override
		} else {
			base = nativeJoin(*found, "deepmodebot")
		}
		menuPlaybooks(h, &catalog, base)
		flows := nativeJoin(base, "references/flows.md")
		if fileExists(h, flows) {
			catalog.References = 1
			entry := readMenuEntry(h, "reference", "references/flows.md", rt.Tuple2[string, string]{A: flows, B: base})
			catalog.ReferenceEntries.Insert("flows", entry)
			catalog.Modes.Insert("flows", entry)
		}
		parts := rt.Split(rt.Replace(base, "\\", "/"), "/")
		menuCollectSkills(h, &catalog, *found, parts[len(parts)-1], "skill")
	}
	if repo == "" {
		return catalog
	}
	for _, rel := range []string{".omp/skills", ".claude/skills", ".agents/skills"} {
		menuCollectSkills(h, &catalog, nativeJoin(repo, rel), "deepmodebot", "project-skill")
	}
	return catalog
}
