package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func refPunctuation(b byte) bool {
	return b == 34 || b == 39 || b == 40 || b == 41 || b == 44 || b == 59 || b == 58
}

func cleanSkillRef(raw string) string {
	start := 0
	end := len(raw)
	for start < end && refPunctuation(raw[start]) {
		start++
	}
	for start < end && refPunctuation(raw[end-1]) {
		end--
	}
	for start < end && raw[end-1] == 46 {
		end--
	}
	if strings.HasPrefix(raw[start:end], "./") {
		start += 2
	}
	split, ok := rt.Find(raw[start:end], ">/")
	if !ok {
		split = end
	}
	if split < end {
		start += split + 2
	}
	tok := raw[start:end]
	if !strings.HasPrefix(tok, "references/") && !strings.HasPrefix(tok, "scripts/") && !strings.HasPrefix(tok, "assets/") && !strings.HasPrefix(tok, "skill://") {
		return ""
	}
	for _, marker := range []string{"<", ">", "*", "{", "}", "[", "]", "..."} {
		if strings.Contains(tok, marker) {
			return ""
		}
	}
	return tok
}

func skillRefs(text string) []string {
	var seen rt.Set[string]
	var refs []string
	for _, line := range rt.Split(text, "\n") {
		spans := rt.Split(line, "`")
		i := 1
		for i+1 < len(spans) {
			span := spans[i]
			var words []string
			if strings.Contains(span, " ") {
				words = rt.Fields(span)
			} else {
				words = []string{span}
			}
			for _, word := range words {
				tok := cleanSkillRef(word)
				if !(tok == "") && seen.Insert(tok) {
					refs = append(refs, tok)
				}
			}
			i += 2
		}
	}
	return refs
}

func skillRefExists(h *Host, dir, target string) bool {
	parent, err := rt.ParentPathIn(rt.HostFlavor(), dir)
	if err != nil {
		return false
	}
	v, _ := h.Fs.Exists(nativeJoin(parent, target))
	if v {
		return true
	}
	container, err := rt.ParentPathIn(rt.HostFlavor(), parent)
	if err != nil {
		return false
	}
	plugin, err := rt.ParentPathIn(rt.HostFlavor(), container)
	if err != nil {
		return false
	}
	v2, _ := h.Fs.Exists(nativeJoin(plugin, "skills/"+target))
	return v2
}

func checkSkillRefs(h *Host, dir, name string, siblings rt.Set[string], source, text string, problems *[]string) {
	for _, tok := range skillRefs(text) {
		if strings.HasPrefix(tok, "skill://") {
			target := tok[8:len(tok)]
			i, ok := rt.Find(target, "/")
			if !ok {
				i = len(target)
			}
			if i == 0 {
				continue
			}
			if !siblings.Has(target[:i]) {
				if !(siblings.Len() == 0) {
					*problems = append(*problems, name+" ("+source+"): unknown sibling skill `"+tok+"`")
				}
			} else if i < len(target) && !skillRefExists(h, dir, target) {
				*problems = append(*problems, name+" ("+source+"): missing sibling target `"+tok+"`")
			}
		} else {
			checkSkillFileRef(h, dir, name, source, problems, tok)
		}
	}
}

func checkSkillFileRef(h *Host, dir, name, source string, problems *[]string, tok string) {
	for _, ext := range []string{".md", ".py", ".sh", ".json", ".mjs", ".ts", ".js"} {
		if !strings.HasSuffix(tok, ext) {
			continue
		}
		v, _ := h.Fs.Exists(nativeJoin(dir, tok))
		if !v {
			*problems = append(*problems, name+" ("+source+"): missing referenced file `"+tok+"`")
		}

	}
}

func skillRefDocs(h *Host, dir string) []string {
	var docs []string
	stack := []string{"references"}
	var visited rt.Set[string]
	for !(len(stack) == 0) {
		rel, ok := rt.Pop(&stack)
		if !ok {
			break
		}
		path := nativeJoin(dir, rel)
		key, err := h.Fs.Resolve(path)
		if err != nil {
			continue
		}
		if !visited.Insert(key) {
			continue
		}
		v, _ := h.Fs.List(path)
		for _, entry := range v {
			sub := rel + "/" + entry.Name
			meta, err := h.Fs.StatFollow(nativeJoin(dir, sub))
			if err != nil {
				continue
			}
			if meta.Kind == sys.KindDir {
				stack = append(stack, sub)
			} else if meta.Kind == sys.KindFile {
				v2, _ := rt.Extension(entry.Name)
				if v2 == "md" {
					docs = append(docs, sub)
				}
			}
		}
	}
	slices.SortStableFunc(docs, gatePathOrder)
	return docs
}

func skillRequiredFields(name, header string, problems *[]string) {
	hasName := false
	hasDescription := false
	for _, line := range rt.Lines(header) {
		if strings.HasPrefix(line, "name:") {
			hasName = true
		}
		if strings.HasPrefix(line, "description:") {
			hasDescription = true
		}
	}
	if !hasName {
		*problems = append(*problems, name+": frontmatter missing `name:`")
	}
	if !hasDescription {
		*problems = append(*problems, name+": frontmatter missing `description:`")
	}
}

func checkSkillFrontmatter(name, text string, problems *[]string) {
	var offset int
	if strings.HasPrefix(text, "---\r\n") {
		offset = 5
	} else if strings.HasPrefix(text, "---\n") {
		offset = 4
	} else {
		offset = 0
	}
	if offset == 0 {
		*problems = append(*problems, name+": SKILL.md missing YAML frontmatter")
	} else {
		rest := text[offset:len(text)]
		v, v2 := rt.Find(rest, "\n---")
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			skillRequiredFields(name, rest[:result.Value], problems)
		} else {
			*problems = append(*problems, name+": unclosed YAML frontmatter")
		}
	}
}

func checkOneSkill(h *Host, dir string, siblings rt.Set[string]) []string {
	name, err := rt.FileNameIn(rt.HostFlavor(), dir)
	if err != nil {
		name = dir
	}
	text, err := h.Fs.ReadText(nativeJoin(dir, "SKILL.md"))
	if err != nil {
		return []string{name + ": missing SKILL.md"}
	}
	var problems []string
	if len(text) > 24000 {
		problems = append(problems, name+": SKILL.md is "+strconv.Itoa(len(text))+" bytes (> 24000 max)")
	}
	checkSkillFrontmatter(name, text, &problems)
	checkSkillRefs(h, dir, name, siblings, "SKILL.md", text, &problems)
	for _, path := range skillRefDocs(h, dir) {
		doc, err := h.Fs.ReadText(nativeJoin(dir, path))
		if err != nil {
			continue
		}
		checkSkillRefs(h, dir, name, siblings, path, doc, &problems)
	}
	return problems
}

func skillSubdirs(h *Host, parent string) []string {
	var names []string
	v, _ := h.Fs.List(parent)
	for _, entry := range v {
		path := nativeJoin(parent, entry.Name)
		stat, err := h.Fs.StatFollow(path)
		if err != nil {
			continue
		}
		if stat.Kind == sys.KindDir {
			names = append(names, entry.Name)
		}
	}
	return names
}

func gateSkillDirs(h *Host, root string, args []string) []string {
	var dirs []string
	if len(args) == 0 {
		parent := nativeJoin(root, "plugins/deepmodebot/skills")
		for _, name := range skillSubdirs(h, parent) {
			path := nativeJoin(parent, name)
			v, err := realPath(h, path)
			if err != nil {
				v = path
			}
			dirs = append(dirs, v)
		}
		rt.Sort(dirs)
	} else {
		for _, arg := range args {
			path := nativeJoin(root, arg)
			v, err := realPath(h, path)
			if err != nil {
				v = path
			}
			dirs = append(dirs, v)
		}
	}
	return dirs
}

func gateSkillProblems(h *Host, dirs []string) []string {
	if len(dirs) == 0 {
		return []string{"no skill directories found"}
	}
	var siblings rt.Set[string]
	var parents rt.Set[string]
	for _, dir := range dirs {
		parent, err := rt.ParentPathIn(rt.HostFlavor(), dir)
		if err != nil {
			continue
		}
		if !parents.Insert(parent) {
			continue
		}
		for _, name := range skillSubdirs(h, parent) {
			siblings.Insert(name)
		}
	}
	checked := rt.ParMap(h.Tasks, dirs, func(dir2 string) []string { return checkOneSkill(h, dir2, siblings) })
	var problems []string
	for _, row := range checked {
		for _, problem := range row {
			problems = append(problems, problem)
		}
	}
	return problems
}

func gateSkills(h *Host, args []string) (byte, error) {
	json := false
	root := "."
	var paths []string
	i := 0
	for i < len(args) {
		arg := args[i]
		i++
		if arg == "--json" {
			json = true
		} else if arg == "--root" {
			if i >= len(args) || strings.HasPrefix(args[i], "-") {
				h.Stdio.Eprintln("skill-check: --root needs a directory")
				return 2, nil
			}
			root = args[i]
			i++
		} else {
			if strings.HasPrefix(arg, "-") {
				h.Stdio.Eprintln("skill-check: unknown skill-check option")
				return 2, nil
			}
			paths = append(paths, arg)
		}
	}
	dirs := gateSkillDirs(h, root, paths)
	problems := gateSkillProblems(h, dirs)
	ok := len(problems) == 0
	if json {
		if err := h.Stdio.Write([]byte(`{"engine":"rust-parallel","skills":` + strconv.Itoa(len(dirs)) + ",\"ok\":" + strconv.FormatBool(ok) + ",\"problems\":" + jsonx.Encode(problems) + "}\n")); err != nil {
			return 0, err
		}
	} else if ok {
		if err := h.Stdio.Write([]byte("dmb-gate skill-check [OK]: " + strconv.Itoa(len(dirs)) + " skill(s) validated\n")); err != nil {
			return 0, err
		}
	} else if len(dirs) == 0 {
		if err := h.Stdio.Write([]byte("dmb-gate skill-check [FAIL]: no skill directories found\n")); err != nil {
			return 0, err
		}
	} else {
		if err := h.Stdio.Write([]byte("dmb-gate skill-check [FAIL]: " + strconv.Itoa(len(problems)) + " problem(s)\n")); err != nil {
			return 0, err
		}
		for _, problem := range problems {
			if err := h.Stdio.Write([]byte("  - " + problem + "\n")); err != nil {
				return 0, err
			}
		}
	}
	if ok {
		return 0, nil
	}
	return 1, nil
}
