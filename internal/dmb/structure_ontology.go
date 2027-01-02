package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

var structureCatalog []string = []string{"AGENTS.md", "CLAUDE.md", "CONTEXT.md", "GEMINI.md", "README.md", "_index.md", "index.md", "log.md"}

type Glossary struct {
	Terms    rt.Set[string]
	Rejected rt.Map[string, string]
}

// One spelling for PascalCase, snake_case, kebab-case and words with spaces.
func glossaryWord(name string) string {
	var word strings.Builder
	afterLower := false
	for c := range rt.Chars(rt.Trim(name)) {
		lower := rt.LowerChar(c)
		sep := c == 95 || c == 32 || c == 45
		if c != lower && afterLower || sep && !strings.HasSuffix(word.String(), "-") {
			word.WriteString("-")
		}
		if !sep {
			word.WriteRune(rune(lower))
			if c == 0x130 {
				word.WriteRune(rune(uint32(0x307)))
			}
		}
		afterLower = c != rt.UpperChar(c) || c >= 48 && c <= 57
	}
	return word.String()
}

func glossaryParse(text, file string, out *[]SlopFinding) Glossary {
	glossary := Glossary{}
	current := ""
	for _, row := range mdProseLines(text) {
		line := row.Text
		if strings.HasPrefix(line, "**") {
			rest := line[2:len(line)]
			stop, ok := rt.Find(rest, "**:")
			if !ok {
				continue
			}
			current = rt.Trim(rest[:stop])
			if !glossary.Terms.Insert(glossaryWord(current)) {
				*out = append(*out, structureFinding("glossary-term-duplicate", file, row.Number, "`"+current+"` is defined twice.", "Keep one definition per term."))
			}
		} else if strings.HasPrefix(line, "Not:") && !(current == "") {
			end := len(line)
			for end > 4 && line[end-1] == 46 {
				end--
			}
			for _, name := range rt.Split(line[4:end], ",") {
				if !(rt.Trim(name) == "") {
					glossary.Rejected.Insert(glossaryWord(name), current)
				}
			}
		}
	}
	return glossary
}

func glossaryLoad(h *Host, tree StructureTree, file string, out *[]SlopFinding) Glossary {
	if found := treeRead(h, tree, file); found != nil {
		return glossaryParse(*found, file, out)
	}
	*out = append(*out, structureFinding("glossary-missing", file, 1, "There is no `"+file+"`, so nothing fixes what the project's words mean.", "Run `dmb gate structure init`, then define each project-specific term once."))
	return Glossary{}
}

func glossaryCanonical(glossary Glossary, name string) *string {
	key := glossaryWord(name)
	if glossary.Terms.Has(key) {
		return nil
	}
	v, ok := glossary.Rejected.Get(key)
	if !ok {
		return nil
	}
	return new(v)
}

func glossaryPaths(glossary Glossary, files []string, out *[]SlopFinding) {
	var seen rt.Set[string]
	for _, file := range files {
		if structureSkipped(file) {
			continue
		}
		path := file
		for !(path == "") && seen.Insert(path) {
			name := rt.Split(structureLeaf(path), ".")[0]
			if found := glossaryCanonical(glossary, name); found != nil {
				*out = append(*out, structureFinding("rejected-synonym", path, 1, "`"+name+"` is a rejected word for `"+*found+"`.", "Use the glossary's word in the name, or change the glossary first."))
			}
			path = structureParent(path)
		}
	}
}

func glossaryTypes(glossary Glossary, file string, added []SlopLine, out *[]SlopFinding) {
	if glossary.Rejected.Len() == 0 {
		return
	}
	declared := compileRule(`^\s*(?:(?:pub(?:\([a-z]+\))?|export|default|abstract|public|final)\s+)*(?:struct|enum|trait|class|interface|type)\s+([A-Z]\w*)`)
	for _, row := range added {
		found := findRule(declared, row.Text, 0)
		if found == nil {
			continue
		}
		name := found.Groups[1]
		if found2 := glossaryCanonical(glossary, name); found2 != nil {
			*out = append(*out, structureFinding("rejected-synonym", file, row.Number, "Type `"+name+"` uses a rejected word for `"+*found2+"`.", "Use the glossary's word in the name, or change the glossary first."))
		}
	}
}

func notePatterns(cell string) []string {
	var result []string
	parts := rt.Split(cell, "`")
	i := 1
	for i < len(parts) {
		span := parts[i]
		i += 2
		if !strings.Contains(span, "/") && !strings.Contains(span, ".") {
			continue
		}
		var pattern strings.Builder
		insideValue := false
		for c := range rt.Chars(span) {
			if c == 60 || c == 123 {
				insideValue = true
				pattern.WriteString("*")
			} else if c == 62 || c == 125 {
				insideValue = false
			} else if !insideValue {
				pattern.WriteRune(rune(c))
			}
		}
		result = append(result, pattern.String())
	}
	return result
}

func noteTypes(text string) rt.Map[string, []string] {
	lines := mdProseLines(text)
	var types rt.Map[string, []string]
	for _, row := range lines {
		if !strings.HasPrefix(row.Text, "types:") {
			continue
		}
		for _, item := range rt.Split(row.Text[6:len(row.Text)], ",") {
			name := rt.Trim(item)
			if !(name == "") {
				types.Insert(name, []string{})
			}
		}
	}
	for _, row2 := range mdTableRows(lines, []string{"type"}) {
		name := mdTrim(row2.B[0], "`")
		homes, _ := types.GetClone(name)
		if len(row2.B) > 1 {
			for _, pattern := range notePatterns(row2.B[1]) {
				homes = append(homes, pattern)
			}
		}
		types.Insert(name, homes)
	}
	return types
}

func schemaFolders(tree StructureTree) []string {
	var folders []string
	for _, file := range tree.Files {
		if structureSkipped(file) {
			continue
		}
		if file == "_meta/schema.md" {
			folders = append(folders, "")
		} else if strings.HasSuffix(file, "/_meta/schema.md") {
			folders = append(folders, structureParent(structureParent(file)))
		}
	}
	return folders
}

func schemaNote(path string) bool {
	if !strings.HasSuffix(path, ".md") || slices.Contains(structureCatalog, structureLeaf(path)) {
		return false
	}
	for _, part := range rt.Split(path, "/") {
		if strings.HasPrefix(part, "_") {
			return false
		}
	}
	return true
}

func schemaNoteCheck(h *Host, tree StructureTree, file string, types rt.Map[string, []string], homes []string, allowed string, out *[]SlopFinding) {
	text := rt.Or(treeRead(h, tree, file), "")
	rule := ""
	message := ""
	if found := mdField(text, "type"); found != nil {
		if found2 := types.Lookup(*found); found2 != nil {
			if len(*found2) == 0 || slices.Contains(homes, *found) {
				return
			}
			choices := strings.Join(*found2, "` or `")
			rule = "note-misplaced"
			message = "A `" + *found + "` note lives at `" + choices + "`."
		} else {
			rule = "note-type-unknown"
			message = "`type: " + *found + "` is not in the schema. It allows " + allowed + "."
		}
	} else {
		if len(homes) == 0 {
			return
		}
		choices := strings.Join(homes, "` or `")
		rule = "note-untyped"
		message = "This note has no `type:`. Its folder holds `" + choices + "` notes."
	}
	*out = append(*out, structureFinding(rule, file, 1, message, "Fix the note. If the schema is out of date, change the schema first."))
}

func schemaHomes(names []string, types rt.Map[string, []string], path string) []string {
	var homes []string
	for _, name := range names {
		v, _ := types.GetClone(name)
		for _, glob := range v {
			if slopGlob(glob, path) {
				homes = append(homes, name)
				break
			}
		}
	}
	return homes
}

func structureCheckSchema(h *Host, tree StructureTree, base string, nested []string, out *[]SlopFinding) {
	schema := stageChild(base, "_meta/schema.md")
	types := noteTypes(rt.Or(treeRead(h, tree, schema), ""))
	if types.Len() == 0 {
		*out = append(*out, structureFinding("schema-has-no-types", schema, 1, "The schema names no note types.", "Add a `types: a, b` line, or a table with `type` and `Lives at` columns."))
		return
	}
	var names []string
	for _, key := range types.Keys() {
		names = append(names, key)
	}
	rt.Sort(names)
	allowed := strings.Join(names, ", ")
	for _, file := range tree.Files {
		if !structureWithin(file, base) || structureSkipped(file) {
			continue
		}
		var elsewhere bool
		found := false
		for _, other := range nested {
			if len(other) > len(base) && structureWithin(file, other) {
				elsewhere = true
				found = true
				break
			}
		}
		if !found {
			elsewhere = false
		}
		if elsewhere {
			continue
		}
		path := mdTrim(file[len(base):len(file)], "/")
		if !schemaNote(path) {
			continue
		}
		homes := schemaHomes(names, types, path)
		schemaNoteCheck(h, tree, file, types, homes, allowed, out)
	}
}

func noteTitle(text, path string) string {
	if found := mdField(text, "title"); found != nil {
		return *found
	}
	for _, line := range rt.Lines(text) {
		if strings.HasPrefix(line, "# ") {
			return rt.Trim(line[2:len(line)])
		}
	}
	name := structureLeaf(path)
	end := len(name)
	for strings.HasSuffix(name[:end], ".md") {
		end -= 3
	}
	return name[:end]
}

func renderIndex(h *Host, tree StructureTree, folder string) string {
	name := structureLeaf(folder)
	var title strings.Builder
	if !(name == "") && name[0] < 128 {
		title.WriteString(rt.AsciiUpper(name[:1]))
		for c := range rt.Chars(name[1:len(name)]) {
			title.WriteRune(rune(rt.LowerChar(c)))
		}
	}
	var out strings.Builder
	out.WriteString("<!-- generated by dmb gate structure index; do not edit -->\n# " + title.String() + "\n\n")
	for _, file := range tree.Files {
		if !structureWithin(file, folder) {
			continue
		}
		path := mdTrim(file[len(folder):len(file)], "/")
		record := len(rt.Split(path, "/")) == 2 && strings.HasSuffix(path, "/CONTEXT.md")
		if !record && (strings.Contains(path, "/") || !strings.HasSuffix(path, ".md") || slices.Contains(structureCatalog, path)) {
			continue
		}
		text := rt.Or(treeRead(h, tree, file), "")
		label := noteTitle(text, path)
		link := rt.Replace(path, " ", "%20")
		out.WriteString("- [" + label + "](" + link + ")")
		if found := mdField(text, "description"); found != nil {
			out.WriteString(" - " + *found)
		}
		if found2 := mdField(text, "status"); found2 != nil {
			out.WriteString(" (" + *found2 + ")")
		}
		out.WriteString("\n")
	}
	return out.String()
}

func indexBody(text string) []string {
	lines := rt.Lines(text)
	var body []string
	end := len(lines)
	for i := 1; i < end; i++ {
		body = append(body, rt.TrimEnd(lines[i]))
	}
	return body
}

func structureCheckIndex(h *Host, tree StructureTree, file string, out *[]SlopFinding) {
	found := treeRead(h, tree, file)
	if found == nil {
		return
	}
	if !strings.HasPrefix(*found, "<!-- generated by") {
		return
	}
	if !rt.Equal(indexBody(*found), indexBody(renderIndex(h, tree, structureParent(file)))) {
		*out = append(*out, structureFinding("index-stale", file, 1, "This generated index does not match the notes beside it.", "Run `dmb gate structure index <folder>`. Never edit an index by hand."))
	}
}

func folderRows(text string) []rt.Tuple3[int, string, string] {
	var rows []rt.Tuple3[int, string, string]
	for _, row := range mdTableRows(mdProseLines(text), []string{"folder"}) {
		name, ok := rt.At(mdCodeSpans(row.B[0]), 0)
		if !ok {
			name = row.B[0]
		}
		start := 0
		end := len(name)
		for strings.HasPrefix(name[start:end], "./") {
			start += 2
		}
		for end > start && name[end-1] == 47 {
			end--
		}
		v2 := name[start:end]
		v, _ := rt.At(row.B, 1)
		rows = append(rows, rt.Tuple3[int, string, string]{A: row.A, B: v2, C: v})
	}
	return rows
}
