package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type StructureSequence struct {
	Folder    string
	Workspace string
	Stages    []rt.Tuple2[int, string]
}

func structureStageNumber(name string) *int {
	if len(name) < 4 || name[2] != 95 || !rt.IsASCIIDigit(name[1]) {
		return nil
	}
	first := name[0]
	if first != 43 && !rt.IsASCIIDigit(first) {
		return nil
	}
	var tens int
	if first == 43 {
		tens = 0
	} else {
		tens = int(first-48) * 10
	}
	return new(tens + int(name[1]-48))
}

func stageChild(folder, name string) string {
	if folder == "" {
		return name
	}
	return folder + "/" + name
}

func stageWorkspace(tree StructureTree, folder string) string {
	current := folder
	for {
		if slices.Contains(tree.Files, stageChild(current, "CONTEXT.md")) {
			return current
		}
		if current == "" {
			break
		}
		current = structureParent(current)
	}
	if structureLeaf(folder) == "stages" {
		return structureParent(folder)
	}
	return folder
}

func stageOrder(a, b rt.Tuple2[int, string]) int {
	if a.A < b.A {
		return -1
	}
	if a.A > b.A {
		return 1
	}
	if a.B < b.B {
		return -1
	}
	if a.B > b.B {
		return 1
	}
	return 0
}

func structureSequences(tree StructureTree) []StructureSequence {
	var grouped rt.Map[string, []rt.Tuple2[int, string]]
	for _, folder := range tree.Folders {
		if structureSkipped(folder) {
			continue
		}
		found := structureStageNumber(structureLeaf(folder))
		if found == nil {
			continue
		}
		parent := structureParent(folder)
		stages, _ := grouped.GetClone(parent)
		stages = append(stages, rt.Tuple2[int, string]{A: *found, B: folder})
		grouped.Insert(parent, stages)
	}
	var folders []string
	for _, key := range grouped.Keys() {
		folders = append(folders, key)
	}
	rt.Sort(folders)
	var sequences []StructureSequence
	for _, folder2 := range folders {
		stages, _ := grouped.GetClone(folder2)
		active := structureLeaf(folder2) == "stages"
		for _, stage := range stages {
			if slices.Contains(tree.Files, stageChild(stage.B, "CONTEXT.md")) {
				active = true
				break
			}
		}
		if !active {
			continue
		}
		slices.SortStableFunc(stages, stageOrder)
		sequences = append(sequences, StructureSequence{Folder: folder2, Workspace: stageWorkspace(tree, folder2), Stages: stages})
	}
	return sequences
}

func stagePath(span string) bool {
	if !strings.Contains(span, "/") && !strings.Contains(span, ".") {
		return false
	}
	for _, part := range []string{"{", "}", "<", ">", "*", "?", "|", ":"} {
		if strings.Contains(span, part) {
			return false
		}
	}
	return true
}

func stageLookupInput(h *Host, tree StructureTree, stage string, workspace, span string, counted *rt.Set[string], bytesValue *int) (bool, bool) {
	found := false
	later := false
	for _, base := range []string{stage, workspace} {
		found2 := mdJoin(base, span)
		if found2 == nil {
			continue
		}
		if treeExists(h, tree, *found2) {
			if counted.Insert(*found2) {
				*bytesValue += treeSize(h, tree, *found2)
			}
			found = true
			break
		}
		folder := structureParent(*found2)
		if !(folder == "") && (treeExists(h, tree, folder) || structureLeaf(folder) == "output" && treeExists(h, tree, structureParent(folder))) {
			later = true
		}
	}
	return found, later
}

func stageInputs(h *Host, tree StructureTree, workspace, stage string, inputs []SlopLine, size, limit int, out *[]SlopFinding) {
	file := stage + "/CONTEXT.md"
	bytesValue := size + treeSize(h, tree, stageChild(workspace, "AGENTS.md"))
	var counted rt.Set[string]
	for _, input := range inputs {
		text := rt.Trim(input.Text)
		if !strings.HasPrefix(text, "-") && !strings.HasPrefix(text, "*") {
			continue
		}
		reference := strings.Contains(rt.AsciiLower(text), "reference")
		for _, span := range mdCodeSpans(text) {
			if !stagePath(span) {
				continue
			}
			found, later := stageLookupInput(h, tree, stage, workspace, span, &counted, &bytesValue)
			if !found && (reference || !later) {
				*out = append(*out, structureFinding("contract-input-missing", file, input.Number, "Input `"+span+"` does not exist.", "Point at the real path. This run's inputs may be missing only while their stage has not run."))
			}
		}
	}
	tokens := bytesValue / 4
	if tokens > limit {
		*out = append(*out, structureFinding("step-context-too-large", file, 1, "This step loads about "+strconv.Itoa(tokens)+" tokens, over the "+strconv.Itoa(limit)+" limit.", "Split the stage, or list only the inputs it needs."))
	}
}

func stageContract(h *Host, tree StructureTree, workspace string, stage, text string, limit int, out *[]SlopFinding) {
	file := stage + "/CONTEXT.md"
	lines := mdProseLines(text)
	var missing []string
	for _, name := range []string{"Inputs", "Process", "Outputs", "Check"} {
		var filled bool
		found := mdSection(lines, name)
		if found == nil {
			found = new([]SlopLine{})
		}
		found2 := false
		for _, row := range *found {
			if !(rt.Trim(row.Text) == "") {
				filled = true
				found2 = true
				break
			}
		}
		if !found2 {
			filled = false
		}
		if !filled {
			missing = append(missing, name)
		}
	}
	if !(len(missing) == 0) {
		names := strings.Join(missing, "`, `## ")
		*out = append(*out, structureFinding("contract-section-missing", file, 1, "The contract has no filled `## "+names+"` section.", "Every stage states what it reads, what it does, what it writes and how that is checked."))
	}
	for _, row := range lines {
		if mdHasPlaceholder(row.Text) {
			*out = append(*out, structureFinding("contract-placeholder", file, row.Number, "The contract still holds a template `{placeholder}`.", "Replace it with the real text, or delete the line."))
			break
		}
	}
	words := 0
	first := 0
	command := false
	found := mdSection(lines, "Check")
	if found == nil {
		found = new([]SlopLine{})
	}
	for _, row2 := range *found {
		if first == 0 && !(rt.Trim(row2.Text) == "") {
			first = row2.Number
		}
		words += len(rt.Fields(row2.Text))
		if strings.Contains(row2.Text, "`") {
			command = true
		}
	}
	if first != 0 && words < 4 && !command {
		*out = append(*out, structureFinding("contract-check-vague", file, first, "The check does not say who or what checks, or for what.", "Name one concrete act, such as a person reading the draft aloud or a command that must exit 0."))
	}
	found2 := mdSection(lines, "Inputs")
	if found2 == nil {
		found2 = new([]SlopLine{})
	}
	stageInputs(h, tree, workspace, stage, *found2, len(text), limit, out)
}

func stageProduct(h *Host, tree StructureTree, stage string) bool {
	dir := nativeJoin(tree.Root, stage+"/output")
	v, _ := h.Fs.List(dir)
	for _, entry := range v {
		if entry.Name != "check.md" && entry.Name != ".gitkeep" && entry.Name != ".keep" {
			return true
		}
	}
	return false
}

func stageVerdicts(h *Host, tree StructureTree, sequence StructureSequence, out *[]SlopFinding) {
	failed := ""
	reason := ""
	for _, item := range sequence.Stages {
		stage := item.B
		if !(failed == "") && stageProduct(h, tree, stage) {
			name := structureLeaf(stage)
			*out = append(*out, structureFinding("check-bypassed", stage+"/output", 1, "`"+failed+"` failed ("+reason+"), but the later stage `"+name+"` has output.", "Fix the failed stage and check it again. Clear later output that was built on the failed result."))
		}
		file := stage + "/output/check.md"
		found := treeRead(h, tree, file)
		if found == nil {
			continue
		}
		v, _ := rt.At(rt.Lines(*found), 0)
		first := rt.Trim(v)
		if strings.HasPrefix(first, "fail:") && !(rt.Trim(first[5:len(first)]) == "") {
			if failed == "" {
				failed = file
				reason = rt.Trim(first[5:len(first)])
			}
		} else if first != "pass" {
			*out = append(*out, structureFinding("check-verdict-invalid", file, 1, "The first line is `"+first+"`, not a verdict.", "Write `pass`, or `fail: <why>`, on the first line."))
		}
	}
}

func structureCheckStages(h *Host, tree StructureTree, sequence StructureSequence, stepTokens int, out *[]SlopFinding) {
	end := len(sequence.Stages)
	for i := 1; i < end; i++ {
		left := sequence.Stages[i-1]
		right := sequence.Stages[i]
		if left.A == right.A {
			a := structureLeaf(left.B)
			b := structureLeaf(right.B)
			*out = append(*out, structureFinding("stage-number-duplicate", right.B, 1, "`"+a+"` and `"+b+"` have the same number, so their order is unclear.", "Renumber one of them. The number is the order the steps run in."))
		}
	}
	for _, item := range sequence.Stages {
		stage := item.B
		if found := treeRead(h, tree, stage+"/CONTEXT.md"); found != nil {
			stageContract(h, tree, sequence.Workspace, stage, *found, stepTokens, out)
		} else {
			*out = append(*out, structureFinding("stage-contract-missing", stage, 1, "Stage `"+stage+"` has no `CONTEXT.md`.", "Copy assets/structure/stage-CONTEXT.md into the stage and fill in its inputs, process, outputs and check."))
		}
	}
	stageVerdicts(h, tree, sequence, out)
}

func stageLink(h *Host, tree StructureTree, file string, line int, target string, out *[]SlopFinding) {
	found := mdJoin(structureParent(file), target)
	if found == nil {
		return
	}
	if !(*found == "") && !treeExists(h, tree, *found) {
		*out = append(*out, structureFinding("link-broken", file, line, "Link `"+target+"` does not resolve.", "Point it at the file's current path, or remove it."))
	}
}

func structureCheckLinks(h *Host, tree StructureTree, file string, out *[]SlopFinding) {
	found := treeRead(h, tree, file)
	if found == nil {
		return
	}
	for _, target := range mdTypedLinks(*found) {
		stageLink(h, tree, file, 1, target, out)
	}
	for _, row := range mdProseLines(*found) {
		for _, target2 := range mdRelativeLinks(row.Text) {
			stageLink(h, tree, file, row.Number, target2, out)
		}
	}
}
