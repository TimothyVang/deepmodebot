package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const structureUsage string = "dmb gate structure [scan|init|index FOLDER] [--root DIR] [--staged] [--json]"

const structurePolicyValue string = ".deepmodebot/policy.xml"

const structureLedger string = ".deepmodebot/rules/ledger.json"

type StructureTree struct {
	Root    string
	Staged  bool
	Files   []string
	Folders []string
}

type StructurePolicy struct {
	Required   bool
	Entry      string
	EntryLines int
	Glossary   string
	StepTokens int
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *StructurePolicy) SetDefaults() {
	v.Entry = "AGENTS.md"
	v.EntryLines = 60
	v.StepTokens = 8000
}

func structureFinding(rule, file string, line int, message, fix string) SlopFinding {
	return SlopFinding{Severity: "P1", Rule: rule, File: file, Line: line, Message: message, Fix: fix}
}

func structureLeaf(path string) string {
	parts := rt.Split(path, "/")
	v, _ := rt.Pop(&parts)
	return v
}

func structureParent(path string) string {
	parts := rt.Split(path, "/")
	_, _ = rt.Pop(&parts)
	return strings.Join(parts, "/")
}

func structureWithin(path, folder string) bool {
	return folder == "" || strings.HasPrefix(path, folder+"/")
}

func structureSkipped(path string) bool {
	for _, part := range rt.Split(path, "/") {
		if strings.HasPrefix(part, ".") || part == "_archive" || part == "_templates" || part == "raw" || slices.Contains(gateSkipDirs, part) {
			return true
		}
	}
	return false
}

func structureTree(h *Host, root string, staged bool) StructureTree {
	args := []string{"ls-files", "-t", "-z", "--cached"}
	if !staged {
		args = append(args, "--others")
		args = append(args, "--deleted")
		args = append(args, "--exclude-standard")
	}
	var listed rt.Set[string]
	var deleted rt.Set[string]
	for _, item := range slopGitPaths(h, root, args) {
		pos, ok := rt.Find(item, " ")
		if !ok {
			continue
		}
		path := item[pos+1 : len(item)]
		if strings.HasPrefix(item, "R ") {
			deleted.Insert(path)
		} else {
			listed.Insert(path)
		}
	}
	var files []string
	for _, path := range listed.Items() {
		if !deleted.Has(path) {
			files = append(files, path)
		}
	}
	if len(files) == 0 && !staged {
		files = gateWalkFiles(h, root, []string{})
	}
	rt.Sort(files)
	var folders rt.Set[string]
	for _, file := range files {
		parent := structureParent(file)
		for !(parent == "") && !folders.Has(parent) {
			folders.Insert(parent)
			parent = structureParent(parent)
		}
	}
	return StructureTree{Root: root, Staged: staged, Files: files, Folders: slopUnique(folders)}
}

func treeRead(h *Host, tree StructureTree, path string) *string {
	return slopSource(h, tree.Root, path, tree.Staged && slices.Contains(tree.Files, path), 4194304)
}

func treeSize(h *Host, tree StructureTree, path string) int {
	meta, err := h.Fs.Stat(nativeJoin(tree.Root, path))
	if err != nil {
		return 0
	}
	if meta.Kind == sys.KindFile {
		return meta.Len
	}
	return 0
}

func treeExists(h *Host, tree StructureTree, path string) bool {
	if slices.Contains(tree.Files, path) || slices.Contains(tree.Folders, path) {
		return true
	}
	v, _ := h.Fs.Exists(nativeJoin(tree.Root, path))
	if !v {
		return false
	}
	key := rt.AsciiLower(path)
	for _, file := range tree.Files {
		if rt.AsciiLower(file) == key {
			return false
		}
	}
	for _, folder := range tree.Folders {
		if rt.AsciiLower(folder) == key {
			return false
		}
	}
	return true
}

func structurePolicy(h *Host, root string) StructurePolicy {
	v, _ := h.Fs.ReadText(nativeJoin(root, structurePolicyValue))
	xml := slopStripComments(v)
	for _, line := range rt.Lines(xml) {
		tag := rt.Trim(line)
		if !strings.HasPrefix(tag, "<structure ") {
			continue
		}
		v3 := rt.Or(slopXMLAttr(tag, "required"), "false") == "true"
		v4 := rt.Or(slopXMLAttr(tag, "entry"), "AGENTS.md")
		v2, err := rt.ParseCount(rt.Or(slopXMLAttr(tag, "entry-lines"), ""))
		if err != nil {
			v2 = 60
		}
		v6 := rt.Or(slopXMLAttr(tag, "glossary"), "")
		v5, err := rt.ParseCount(rt.Or(slopXMLAttr(tag, "step-tokens"), ""))
		if err != nil {
			v5 = 8000
		}
		return StructurePolicy{Required: v3, Entry: v4, EntryLines: v2, Glossary: v6, StepTokens: v5}
	}
	return StructurePolicy{Entry: "AGENTS.md", EntryLines: 60, StepTokens: 8000}
}

func mdProseLines(text string) []SlopLine {
	fence := ""
	var out []SlopLine
	number := 0
	for _, line := range rt.Lines(text) {
		number++
		tValue := rt.Trim(line)
		var marker string
		if strings.HasPrefix(tValue, "```") {
			marker = "```"
		} else if strings.HasPrefix(tValue, "~~~") {
			marker = "~~~"
		} else {
			marker = ""
		}
		if !(fence == "") {
			if fence == marker {
				fence = ""
			}
		} else if !(marker == "") {
			fence = marker
		} else {
			out = append(out, SlopLine{Number: number, Text: line})
		}
	}
	return out
}

func mdHeading(line string) *rt.Tuple2[int, string] {
	level := 0
	for level < len(line) && line[level] == 35 {
		level++
	}
	if level == 0 || level > 6 || level == len(line) || line[level] != 32 {
		return nil
	}
	title := rt.Trim(line[level+1 : len(line)])
	end := len(title)
	for end > 0 && title[end-1] == 35 {
		end--
	}
	return new(rt.Tuple2[int, string]{A: level, B: rt.Trim(title[:end])})
}

func mdSection(lines []SlopLine, name string) *[]SlopLine {
	level := 0
	var body []SlopLine
	for _, line := range lines {
		if found := mdHeading(line.Text); found != nil {
			if level == 0 && rt.AsciiLower(found.B) == rt.AsciiLower(name) {
				level = found.A
				continue
			}
			if found.A <= level {
				break
			}
		}
		if level > 0 {
			body = append(body, line)
		}
	}
	if level > 0 {
		return new(body)
	}
	return nil
}

func mdTrim(text, chars string) string {
	start := 0
	end := len(text)
	for start < end && text[start] < 128 && strings.Contains(chars, text[start:start+1]) {
		start++
	}
	for end > start && text[end-1] < 128 && strings.Contains(chars, text[end-1:end]) {
		end--
	}
	return text[start:end]
}

func mdTableRows(lines []SlopLine, headers []string) []rt.Tuple2[int, []string] {
	var rows []rt.Tuple2[int, []string]
	inTable := false
	wanted := false
	for _, line := range lines {
		if !strings.HasPrefix(rt.Trim(line.Text), "|") {
			inTable = false
			continue
		}
		var cells []string
		for _, cell := range rt.Split(mdTrim(rt.Trim(line.Text), "|"), "|") {
			cells = append(cells, rt.Trim(cell))
		}
		if len(cells) == 0 {
			continue
		}
		if !inTable {
			inTable = true
			header := rt.AsciiLower(cells[0])
			if slices.Contains(headers, "type") {
				header = mdTrim(header, "`")
				for strings.HasSuffix(header, ":") {
					header = header[:len(header)-1]
				}
			}
			wanted = slices.Contains(headers, header)
		} else if wanted && !(mdTrim(cells[0], ":- ") == "") {
			rows = append(rows, rt.Tuple2[int, []string]{A: line.Number, B: cells})
		}
	}
	return rows
}

func mdCodeSpans(line string) []string {
	parts := rt.Split(line, "`")
	var spans []string
	i := 1
	for i+1 < len(parts) {
		var valid bool
		found := false
		for c := range rt.Chars(parts[i]) {
			if rt.IsSpace(c) {
				valid = false
				found = true
				break
			}
		}
		if !found {
			valid = true
		}
		if valid {
			spans = append(spans, parts[i])
		}
		i += 2
	}
	return spans
}

func mdWithoutCode(line string) string {
	parts := rt.Split(line, "`")
	var prose []string
	i := 0
	for i < len(parts) {
		prose = append(prose, parts[i])
		i += 2
	}
	return strings.Join(prose, "``")
}

func mdHasPlaceholder(line string) bool {
	if !strings.Contains(line, "{") {
		return false
	}
	return findRule(compileRule("\\{[A-Za-z][^{}]*\\}"), mdWithoutCode(line), 0) != nil
}

func mdRelative(target string) bool {
	if strings.HasPrefix(target, "#") || strings.HasPrefix(target, "/") || strings.Contains(target, "{") {
		return false
	}
	v, v2 := rt.Find(target, ":")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		for i := range result.Value {
			if !rt.IsASCIIAlnum(target[i]) {
				return true
			}
		}
		return false
	}
	return true
}

func mdRelativeLinks(line string) []string {
	var out []string
	if strings.Contains(line, "](") {
		var rules rt.Map[string, Pattern]
		rules.Insert("link", compileRule(`\]\((<[^>]+>|[^)\s]+)[^)]*\)`))
		for _, hit := range captures(rules, "link", mdWithoutCode(line)) {
			target := mdTrim(hit.Groups[1], "<>")
			if mdRelative(target) {
				out = append(out, target)
			}
		}
	}
	if strings.HasPrefix(rt.Trim(line), "@") {
		if found := findRule(compileRule(`^@([^~/\s][^\s:]*\.md)$`), rt.Trim(line), 0); found != nil && mdRelative(found.Groups[1]) {
			out = append(out, found.Groups[1])
		}
	}
	return out
}

func mdFrontMatter(text string) string {
	i := 0
	for i < len(text) && strings.HasPrefix(text[i:len(text)], "\ufeff") {
		i += 3
	}
	if !strings.HasPrefix(text[i:len(text)], "---") {
		return ""
	}
	i += 3
	end, ok := rt.Find(text[i:len(text)], "\n---")
	if !ok {
		return ""
	}
	return text[i : i+end]
}

func mdField(text, name string) *string {
	for _, line := range rt.Lines(mdFrontMatter(text)) {
		if !strings.HasPrefix(line, name+":") {
			continue
		}
		value := rt.Trim(line[len(name)+1 : len(line)])
		var result string
		if strings.HasPrefix(value, "\"") || strings.HasPrefix(value, "'") {
			result = rt.Split(value[1:len(value)], value[:1])[0]
		} else {
			result = rt.Trim(rt.Split(value, " #")[0])
		}
		if result == "" {
			return nil
		}
		return new(result)
	}
	return nil
}

func mdTypedLinks(text string) []string {
	var out []string
	for _, line := range rt.Lines(mdFrontMatter(text)) {
		if !strings.HasPrefix(line, "consumes:") && !strings.HasPrefix(line, "produces:") {
			continue
		}
		words := rt.Replace(rt.Replace(rt.Replace(rt.Replace(rt.Replace(line, "[", " "), "]", " "), ",", " "), "\"", " "), "'", " ")
		for _, target := range rt.Split(words, " ") {
			if strings.HasSuffix(target, ".md") && mdRelative(target) {
				out = append(out, target)
			}
		}
	}
	return out
}

func mdJoin(folder, target string) *string {
	var parts []string
	for _, part := range rt.Split(folder, "/") {
		if !(part == "") {
			parts = append(parts, part)
		}
	}
	path := rt.Replace(rt.Split(target, "#")[0], "%20", " ")
	for _, part2 := range rt.Split(path, "/") {
		if part2 == ".." {
			if _, ok := rt.Pop(&parts); !ok {
				return nil
			}
		} else if part2 != "" && part2 != "." {
			parts = append(parts, part2)
		}
	}
	return new(strings.Join(parts, "/"))
}

func structureOwnLines(text string) int {
	generated := false
	count := 0
	for _, line := range rt.Lines(text) {
		if strings.HasPrefix(line, "<!-- deepmodebot:begin") {
			generated = true
		} else if strings.HasPrefix(line, "<!-- deepmodebot:end") {
			generated = false
		} else if !generated {
			count++
		}
	}
	return count
}

func structureTop(tree StructureTree) []string {
	var result []string
	for _, folder := range tree.Folders {
		if !strings.Contains(folder, "/") && !structureSkipped(folder) {
			result = append(result, folder)
		}
	}
	return result
}

func structureMap(h *Host, tree StructureTree, entry, text string, out *[]SlopFinding) {
	rows := folderRows(text)
	var listed rt.Set[string]
	for _, row := range rows {
		listed.Insert(row.B)
	}
	vague := []string{"misc", "miscellaneous", "other", "random", "stuff", "various"}
	for _, folder := range structureTop(tree) {
		if slices.Contains(vague, rt.AsciiLower(folder)) {
			*out = append(*out, structureFinding("folder-name-vague", folder, 1, "`"+folder+"/` does not name one job.", "Move its files to the folders that own them, or name the folder for what it holds."))
		} else if !listed.Has(folder) {
			*out = append(*out, structureFinding("folder-unlisted", folder, 1, "`"+folder+"/` has no row in the folder map in `"+entry+"`.", "Put the files in an existing folder, or add a row that gives the new folder its one job."))
		}
	}
	var jobs rt.Map[string, string]
	for _, row2 := range rows {
		path := row2.B
		job := row2.C
		if !treeExists(h, tree, path) {
			*out = append(*out, structureFinding("folder-map-stale", entry, row2.A, "The folder map lists `"+path+"/`, which does not exist.", "Remove the row, or correct the path."))
		}
		if job == "" || mdHasPlaceholder(job) {
			*out = append(*out, structureFinding("folder-job-missing", entry, row2.A, "`"+path+"/` has no job in the folder map.", "Say in one line what the folder holds or does."))
		} else {
			var key strings.Builder
			for c := range rt.Chars(job) {
				key.WriteRune(rune(rt.LowerChar(c)))
			}
			if found := jobs.Lookup(key.String()); found != nil {
				*out = append(*out, structureFinding("folder-job-duplicate", entry, row2.A, "`"+*found+"/` and `"+path+"/` have the same job.", "Merge the folders, or say how their jobs differ."))
			}
			jobs.Insert(key.String(), path)
		}
	}
}

func structureEntry(h *Host, tree StructureTree, policy StructurePolicy, out *[]SlopFinding) {
	entry := policy.Entry
	found := treeRead(h, tree, entry)
	if found == nil {
		*out = append(*out, structureFinding("entry-missing", entry, 1, "There is no `"+entry+"`, so an agent cannot tell where anything lives.", "Run `dmb gate structure init`, then write one job per folder."))
		return
	}
	count := structureOwnLines(*found)
	if count > policy.EntryLines {
		*out = append(*out, structureFinding("entry-too-long", entry, 1, "The entry file has "+strconv.Itoa(count)+" lines of its own, over the limit of "+strconv.Itoa(policy.EntryLines)+".", "Keep it a map. Move content into the folder it describes and link to it."))
	}
	for _, pointer := range []string{"CLAUDE.md", "GEMINI.md"} {
		if slices.Contains(tree.Files, pointer) && !strings.Contains(rt.Or(treeRead(h, tree, pointer), ""), entry) {
			*out = append(*out, structureFinding("entry-pointer-missing", pointer, 1, "`"+pointer+"` does not point at `"+entry+"`, so agents read two different maps.", "Replace its content with a one-line pointer such as `@AGENTS.md`."))
		}
	}
	structureMap(h, tree, entry, *found, out)
}

func structureWorkspaces(h *Host, tree StructureTree, policy StructurePolicy, out *[]SlopFinding) {
	schemas := schemaFolders(tree)
	var roots rt.Set[string]
	for _, sequence := range structureSequences(tree) {
		structureCheckStages(h, tree, sequence, policy.StepTokens, out)
		if !(sequence.Workspace == "") {
			roots.Insert(sequence.Workspace)
		}
		if !(sequence.Folder == "") {
			roots.Insert(sequence.Folder)
		}
	}
	for _, base := range schemas {
		structureCheckSchema(h, tree, base, schemas, out)
		if !(base == "") {
			roots.Insert(base)
		}
	}
	for _, file := range tree.Files {
		if !strings.HasSuffix(file, ".md") || structureSkipped(file) {
			continue
		}
		var governed bool
		found := false
		for _, folder := range roots.Items() {
			if structureWithin(file, folder) {
				governed = true
				found = true
				break
			}
		}
		if !found {
			governed = file == policy.Entry
		}
		if governed {
			structureCheckLinks(h, tree, file, out)
		}
		if structureLeaf(file) == "_index.md" {
			structureCheckIndex(h, tree, file, out)
		}
	}
}

func structureScan(h *Host, root string, policy StructurePolicy, staged bool, changed *[]string) []SlopFinding {
	tree := structureTree(h, root, staged)
	var out []SlopFinding
	structureEntry(h, tree, policy, &out)
	structureWorkspaces(h, tree, policy, &out)
	if !(policy.Glossary == "") {
		glossary := glossaryLoad(h, tree, policy.Glossary, &out)
		if changed != nil {
			var targets []string
			for _, file := range *changed {
				if slices.Contains(tree.Files, file) {
					targets = append(targets, file)
				}
			}
			glossaryPaths(glossary, targets, &out)
		} else {
			glossaryPaths(glossary, tree.Files, &out)
		}
	}
	return out
}

func structureRequired(h *Host, root string, staged bool, changed []string) []SlopFinding {
	policy := structurePolicy(h, root)
	if !policy.Required {
		return []SlopFinding{}
	}
	return structureScan(h, root, policy, staged, new(slices.Clone(changed)))
}

func requiredGlossary(h *Host, root string) *Glossary {
	policy := structurePolicy(h, root)
	if !policy.Required || policy.Glossary == "" || !fileExists(h, nativeJoin(root, policy.Glossary)) {
		return nil
	}
	var ignored []SlopFinding
	return new(glossaryLoad(h, StructureTree{Root: root}, policy.Glossary, &ignored))
}

func structureWithRows(tree StructureTree, text string) string {
	rows := folderRows(text)
	var listed rt.Set[string]
	for _, row := range rows {
		listed.Insert(row.B)
	}
	var missing strings.Builder
	for _, folder := range structureTop(tree) {
		if !listed.Has(folder) {
			missing.WriteString("| `" + folder + "/` | {one job} |\n")
		}
	}
	if missing.String() == "" {
		return text
	}
	if len(rows) == 0 {
		var gap string
		if text == "" {
			gap = ""
		} else if strings.HasSuffix(text, "\n") {
			gap = "\n"
		} else {
			gap = "\n\n"
		}
		return text + gap + `## Where things live

| Folder | Its one job |
|---|---|
` + missing.String()
	}
	last := rows[len(rows)-1].A
	current := 0
	for i := range len(text) {
		if text[i] != 10 {
			continue
		}
		current++
		if current == last {
			return text[:i+1] + missing.String() + text[i+1:len(text)]
		}
	}
	return text + "\n" + missing.String()
}

func structureWrite(h *Host, root string, path, text string) error {
	target := nativeJoin(root, path)
	parent, err := rt.ParentPathIn(rt.HostFlavor(), target)
	if err != nil {
		parent = root
	}
	var link bool
	if result := rt.Try(h.Fs.Lstat(target)); result.Err == nil {
		link = result.Value.Kind == sys.KindSymlink
	} else {
		link = false
	}
	ok := link
	if !ok {
		v, _ := inside(h, parent, root)
		ok = !v
	}
	ok2 := ok
	if !ok2 {
		v2, _ := inside(h, target, root)
		ok2 = !v2
	}
	if ok2 {
		return UsageError{Message: "refusing to write " + path + ": it is a link or lies outside the project"}
	}
	if err := h.Fs.WriteText(target, text); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: "cannot write " + path + ": " + gateMapError(failure.Kind)}
	}
	return nil
}

func structureInit(h *Host, root string) ([]string, error) {
	if fileExists(h, nativeJoin(root, structureLedger)) {
		return nil, UsageError{Message: "this project's rule files need owner approval; draft the change in .scratch/ and run `dmb rules propose`"}
	}
	var actions []string
	xml, _ := h.Fs.ReadText(nativeJoin(root, structurePolicyValue))
	if !strings.Contains(xml, "<structure ") {
		v, v2 := rt.Find(xml, "  </enforcement>")
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			line := "    <structure required=\"true\" entry=\"AGENTS.md\" glossary=\"GLOSSARY.md\"/>\n"
			if err := structureWrite(h, root, structurePolicyValue, xml[:result.Value]+line+xml[result.Value:len(xml)]); err != nil {
				return nil, err
			}
			actions = append(actions, "updated "+structurePolicyValue)
		}
	}
	policy := structurePolicy(h, root)
	if !(policy.Glossary == "") {
		v3, _ := h.Fs.Exists(nativeJoin(root, policy.Glossary))
		if !v3 {
			v4, _ := realPath(h, root)
			name := structureLeaf(rt.Replace(v4, "\\", "/"))
			if err := structureWrite(h, root, policy.Glossary, "# "+name+` glossary

The project's own words, one per concept.

## Terms
`); err != nil {
				return nil, err
			}
			actions = append(actions, "updated "+policy.Glossary)
		}
	}
	text, _ := h.Fs.ReadText(nativeJoin(root, policy.Entry))
	updated := structureWithRows(structureTree(h, root, false), text)
	if updated != text {
		if err := structureWrite(h, root, policy.Entry, updated); err != nil {
			return nil, err
		}
		actions = append(actions, "updated "+policy.Entry)
	}
	return actions, nil
}

func structureSeedRequired(h *Host, root string) ([]string, error) {
	if fileExists(h, nativeJoin(root, structureLedger)) || !structurePolicy(h, root).Required {
		return []string{}, nil
	}
	v, err := structureInit(h, root)
	if err != nil {
		return nil, err
	}
	return v, nil
}

func structureIndex(h *Host, root, raw string) error {
	found := mdJoin("", rt.Replace(raw, "\\", "/"))
	if found == nil {
		return UsageError{Message: "the folder is outside the project"}
	}
	folder := *found
	dir := nativeJoin(root, folder)
	var valid bool
	if result := rt.Try(h.Fs.Stat(dir)); result.Err == nil {
		valid = result.Value.Kind == sys.KindDir
	} else {
		valid = false
	}
	if folder == "" || !valid {
		return UsageError{Message: "no such folder: " + folder}
	}
	if err := structureWrite(h, root, folder+"/_index.md", renderIndex(h, structureTree(h, root, false), folder)); err != nil {
		return err
	}
	return nil
}

type StructureIssue struct {
	File     string `json:"file,required"`
	Fix      string `json:"fix,required"`
	Line     int    `json:"line,required"`
	Message  string `json:"message,required"`
	Rule     string `json:"rule,required"`
	Severity string `json:"severity,required"`
}

func structureReport(rows []SlopFinding, required, json bool) string {
	ok := len(rows) == 0
	if json {
		var items []StructureIssue
		for _, row := range rows {
			items = append(items, StructureIssue{File: row.File, Fix: row.Fix, Line: row.Line, Message: row.Message, Rule: row.Rule, Severity: row.Severity})
		}
		return "{\"findings\":" + jsonx.Encode(items) + ",\"ok\":" + strconv.FormatBool(ok) + ",\"required\":" + strconv.FormatBool(required) + "}\n"
	}
	var status string
	if ok {
		status = "OK"
	} else {
		status = "BLOCKED"
	}
	var result strings.Builder
	result.WriteString("dmb-gate structure [" + status + "]: required=" + strconv.FormatBool(required) + " findings:" + strconv.Itoa(len(rows)) + "\n")
	for _, row := range rows {
		result.WriteString("  " + row.File + ":" + strconv.Itoa(row.Line) + " [" + row.Severity + ":" + row.Rule + "] " + row.Message + " -> " + row.Fix + "\n")
	}
	return result.String()
}

func structureArgs(h *Host, args []string, help *bool, root *string, words *[]string) bool {
	i := 0
	for i < len(args) {
		arg := args[i]
		i++
		if arg == "--help" || arg == "-h" {
			*help = true
			continue
		}
		if arg == "--staged" || arg == "--json" {
			continue
		}
		if arg == "--root" {
			if i == len(args) || args[i] == "" || strings.HasPrefix(args[i], "-") {
				h.Stdio.Eprintln("dmb-gate structure: expected a value after " + arg + "\nUsage: " + structureUsage)
				return false
			}
			*root = args[i]
			i++
		} else if strings.HasPrefix(arg, "--root=") && len(arg) > 7 && arg[7] != 45 {
			*root = arg[7:len(arg)]
		} else if !strings.HasPrefix(arg, "-") && !(arg == "") && len(*words) < 2 {
			*words = append(*words, arg)
		} else {
			h.Stdio.Eprintln("dmb-gate structure: unexpected argument " + arg + "\nUsage: " + structureUsage)
			return false
		}
	}
	return true
}

func structureCLI(h *Host, args []string) (byte, error) {
	root := "."
	var words []string
	help := false
	if !structureArgs(h, args, &help, &root, &words) {
		return 2, nil
	}
	if help {
		if err := h.Stdio.Write([]byte("Usage: " + structureUsage + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if len(words) == 0 || len(words) == 1 && words[0] == "scan" {
		policy := structurePolicy(h, root)
		rows := structureScan(h, root, policy, slices.Contains(args, "--staged"), nil)
		if err := h.Stdio.Write([]byte(structureReport(rows, policy.Required, slices.Contains(args, "--json")))); err != nil {
			return 0, err
		}
		if len(rows) == 0 {
			return 0, nil
		}
		return 1, nil
	}
	if len(words) == 1 && words[0] == "init" {
		actions, err := structureInit(h, root)
		if err != nil {
			failure := err.(UsageError)
			h.Stdio.Eprintln("dmb-gate structure: " + failure.Message)
			return 1, nil
		}
		var output string
		if len(actions) == 0 {
			output = "nothing to add"
		} else {
			output = strings.Join(actions, "\n")
		}
		if err := h.Stdio.Write([]byte(output + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if len(words) == 2 && words[0] == "index" {
		if err := structureIndex(h, root, words[1]); err != nil {
			failure := err.(UsageError)
			h.Stdio.Eprintln("dmb-gate structure: " + failure.Message)
			return 1, nil
		}
		return 0, nil
	}
	h.Stdio.Eprintln("Usage: " + structureUsage)
	return 2, nil
}
