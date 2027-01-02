package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

var loopScanExts []string = []string{"py", "pyi", "ts", "tsx", "js", "jsx", "mjs", "cjs", "mts", "cts", "rs", "blood", "go", "cpp", "cc", "cxx", "c", "h", "hpp", "cs"}

func loopScanPaths(h *Host, root string, skip rt.Set[string]) []string {
	var names rt.Set[string]
	for _, name := range loopSlopSkipDirs {
		names.Insert(name)
	}
	return loopWalkFiles(h, root, ".", skip, false, names)
}

func loopScannable(h *Host, path string, limit int) bool {
	meta, err := h.Fs.Lstat(path)
	if err != nil {
		return false
	}
	return meta.Kind == sys.KindFile && meta.Len <= limit
}

func loopSnapshotFiles(h *Host, root string, skip rt.Set[string]) rt.Map[string, string] {
	var snap rt.Map[string, string]
	for _, rel := range loopScanPaths(h, root, skip) {
		path := nativeJoin(root, rel)
		if !loopScannable(h, path, 16777216) {
			continue
		}
		digest := boardDigest(h, path)
		if len(digest) == 64 {
			snap.Insert(rel, digest)
		}
	}
	return snap
}

func loopScanExt(rel string) string {
	v, _ := rt.Extension(rel)
	return rt.AsciiLower(v)
}

func loopScanText(rel, text string, reward bool) []SlopFinding {
	var added []SlopLine
	for _, line := range rt.Lines(text) {
		number := len(added) + 1
		added = append(added, SlopLine{Number: number, Text: line})
	}
	if reward {
		return rewardScan(rel, added, []RewardHunk{}, text, false)
	}
	return slopAddedRules(rel, loopScanExt(rel), text, added, false)
}

func loopScanFile(h *Host, root, rel string, reward bool) []SlopFinding {
	if !reward && !slices.Contains(loopScanExts, loopScanExt(rel)) {
		return []SlopFinding{}
	}
	path := nativeJoin(root, rel)
	var v int
	if reward {
		v = 2097152
	} else {
		v = 1048576
	}
	if !loopScannable(h, path, v) {
		return []SlopFinding{}
	}
	text, err := h.Fs.ReadText(path)
	if err != nil {
		return []SlopFinding{}
	}
	return loopScanText(rel, text, reward)
}

func loopScanRepoFiles(h *Host, root string, skip rt.Set[string], reward bool) []rt.Tuple4[string, int, string, string] {
	paths := loopScanPaths(h, root, skip)
	groups := rt.ParMap(h.Tasks, paths, func(rel string) []SlopFinding { return loopScanFile(h, root, rel, reward) })
	var out []rt.Tuple4[string, int, string, string]
	for _, group := range groups {
		for _, f := range group {
			out = append(out, rt.Tuple4[string, int, string, string]{A: f.File, B: f.Line, C: f.Rule, D: f.Message})
		}
	}
	return out
}

func loopScanRepoSlopNative(h *Host, root string, skip rt.Set[string]) []rt.Tuple4[string, int, string, string] {
	return loopScanRepoFiles(h, root, skip, false)
}

func loopScanRepoRewardNative(h *Host, root string, skip rt.Set[string]) []rt.Tuple4[string, int, string, string] {
	return loopScanRepoFiles(h, root, skip, true)
}

func loopSlopKey(file, rule string) string {
	return strconv.Itoa(len(file)) + ":" + file + rule
}

func loopHeadGroup(h *Host, root string, paths []string, counts *rt.Map[string, int]) {
	var blobs rt.Map[string, []byte]
	read := rulesReadBatch(h, root, paths, &blobs, "HEAD:", false)
	var sources []rt.Tuple2[string, string]
	for i := range len(paths) {
		rel := paths[i]
		if i >= read {
			found := boardGit(h, root, []string{"cat-file", "blob", "HEAD:" + rel})
			if found == nil {
				continue
			}
			sources = append(sources, rt.Tuple2[string, string]{A: rel, B: *found})
		} else if found := blobs.Lookup(rel); found != nil {
			sources = append(sources, rt.Tuple2[string, string]{A: rel, B: rt.Lossy(*found)})
		}
	}
	groups := rt.ParMap(h.Tasks, sources, func(pair rt.Tuple2[string, string]) []SlopFinding {
		rel, text := pair.A, pair.B
		return loopScanText(rel, text, false)
	})
	for _, group := range groups {
		for _, row := range group {
			key := loopSlopKey(row.File, row.Rule)
			n, _ := counts.Get(key)
			counts.Insert(key, n+1)
		}
	}
}

func loopHeadSlopCounts(h *Host, root string, skip rt.Set[string]) rt.Map[string, int] {
	var counts rt.Map[string, int]
	found := boardGit(h, root, []string{"ls-tree", "-r", "--name-only", "HEAD"})
	if found == nil {
		return counts
	}
	var ignored rt.Set[string]
	for _, path := range skip.Items() {
		ignored.Insert(loopNormcaseKey(path))
	}
	var group []string
	for _, line := range rt.Lines(*found) {
		rel := rt.Trim(line)
		if !slices.Contains(loopScanExts, loopScanExt(rel)) || ignored.Has(loopNormcaseKey(rel)) {
			continue
		}
		var skipDir bool
		found2 := false
		for _, part := range rt.Split(rel, "/") {
			if slices.Contains(loopSlopSkipDirs, part) {
				skipDir = true
				found2 = true
				break
			}
		}
		if !found2 {
			skipDir = false
		}
		if skipDir {
			continue
		}
		group = append(group, rel)
		if len(group) == 512 {
			loopHeadGroup(h, root, group, &counts)
			group = []string{}
		}
	}
	if !(len(group) == 0) {
		loopHeadGroup(h, root, group, &counts)
	}
	return counts
}

func loopSkipPrefix(file string, skip rt.Set[string], fold bool) bool {
	var key string
	if fold {
		key = rt.AsciiLower(loopNormcaseKey(file))
	} else {
		key = loopNormcaseKey(file)
	}
	for _, s := range skip.Items() {
		var prefixValue string
		if fold {
			prefixValue = rt.AsciiLower(loopNormcaseKey(s))
		} else {
			prefixValue = loopNormcaseKey(s)
		}
		if strings.HasPrefix(key, prefixValue) {
			return true
		}
	}
	return false
}

func loopHotspotOrder(a, b CqFunction) int {
	if a.Cognitive != b.Cognitive {
		if a.Cognitive > b.Cognitive {
			return -1
		}
		return 1
	}
	if a.Cyclomatic != b.Cyclomatic {
		if a.Cyclomatic > b.Cyclomatic {
			return -1
		}
		return 1
	}
	if a.Lines == b.Lines {
		return 0
	}
	if a.Lines > b.Lines {
		return -1
	}
	return 1
}

func loopFileOrder(a, b CqFileSummary) int {
	if a.Lines == b.Lines {
		return 0
	}
	if a.Lines > b.Lines {
		return -1
	}
	return 1
}

func loopPerfBacklog(h *Host, root string, files []CqFileSummary, skip rt.Set[string], items *[]string) {
	for _, s := range files {
		if s.IsTest || loopSkipPrefix(s.File, skip, true) {
			continue
		}
		text, err := h.Fs.ReadText(nativeJoin(root, s.File))
		if err != nil {
			continue
		}
		for _, p := range perfScan(s.File, text, loopScanExt(s.File)) {
			if p.Severity != "high" {
				continue
			}
			*items = append(*items, "[perf/"+p.Severity+":"+p.Rule+"] "+p.File+":"+strconv.Itoa(p.Line)+" — "+p.Message)
			if len(*items) >= 20 {
				return
			}
		}
	}
}

func loopCollectDeepBacklog(h *Host, root string, skip rt.Set[string]) []string {
	report := cqScan(h, root, []string{}, false)
	var fns []CqFunction
	var files []CqFileSummary
	for _, f := range report.Functions {
		if (f.Cyclomatic > 10 || f.Cognitive > 15) && !loopSkipPrefix(f.File, skip, true) {
			fns = append(fns, f)
		}
	}
	for _, s := range report.Files {
		if !s.IsTest && s.Lines >= 900 && !loopSkipPrefix(s.File, skip, true) {
			files = append(files, s)
		}
	}
	slices.SortStableFunc(fns, loopHotspotOrder)
	slices.SortStableFunc(files, loopFileOrder)
	var items []string
	for _, f2 := range fns {
		if len(items) >= 8 {
			break
		}
		items = append(items, "[hotspot/cog:"+strconv.Itoa(f2.Cognitive)+":cc:"+strconv.Itoa(f2.Cyclomatic)+"] "+f2.File+":"+strconv.Itoa(f2.Line)+" — fn "+f2.Name+" ("+strconv.Itoa(f2.Lines)+" lines)")
	}
	for i := range min(5, len(files)) {
		s2 := files[i]
		items = append(items, "[god-file/"+strconv.Itoa(s2.Lines)+"sloc] "+s2.File+" — "+strconv.Itoa(s2.Functions)+" fns, max_cog "+strconv.Itoa(s2.CognitiveMax))
	}
	loopPerfBacklog(h, root, report.Files, skip, &items)
	return items
}

func loopCollectProjectAudit(h *Host, root string, auditReport jsonx.Value, skip rt.Set[string]) ([]string, string) {
	var items []string
	for _, gap := range rulesRows(auditReport, "gaps") {
		if found := gap.AsString(); found != nil {
			items = append(items, "[audit-gap] "+*found)
		}
	}
	catalog, _ := guardCatalog(h, root)
	changes := guardScope(h, GateScan{Root: root, AllFiles: true, NoLinters: true, Command: "scan"})
	rows := guardFiles(h, changes, true, catalog, true)
	for i := range min(40, len(rows)) {
		f := rows[i]
		if !loopSkipPrefix(f.File, skip, false) {
			items = append(items, "[guardrail/"+f.Severity+":"+f.Rule+"] "+f.File+":"+strconv.Itoa(f.Line)+" — "+f.Message)
		}
	}
	_, gaps := gapScan(h, root)
	for i := range min(40, len(gaps)) {
		g := gaps[i]
		if !loopSkipPrefix(g.File, skip, false) {
			items = append(items, "[gap/"+g.Severity+":"+g.Rule+"] "+g.File+":"+strconv.Itoa(g.Line)+" — "+g.Message)
		}
	}
	if len(items) < 15 {
		for _, item := range loopCollectDeepBacklog(h, root, skip) {
			items = append(items, item)
		}
	}
	if len(items) == 0 {
		return items, "No static gaps or guardrail findings detected; focus on deep behavioral robustness, edge-case tests, and clarity."
	}
	var lines []string
	for i := range min(50, len(items)) {
		lines = append(lines, "- "+items[i])
	}
	return items, strings.Join(lines, "\n")
}

func loopAddGuard(selected *[]int, index *int) {
	if index != nil && len(*selected) < 8 && !slices.Contains(*selected, *index) {
		*selected = append(*selected, *index)
	}
}

func loopOutputGuards(catalog []GuardRule, output string, hints []rt.Tuple2[Pattern, string], selected *[]int) {
	bracket := compileRule("\\[(?:P[012]:)?([A-Za-z0-9_.-]+)(?::([A-Za-z0-9_.-]+))?\\]")
	n := 0
	for _, line := range rt.Lines(output) {
		if n >= 400 || len(*selected) >= 8 {
			break
		}
		n++
		for _, hit := range craftHits(line, bracket) {
			for i := 1; i < 3; i++ {
				loopAddGuard(selected, guardMatch(catalog, hit.Groups[i], line, hints))
			}
		}
	}
	for _, pair := range hints {
		re, id := pair.A, pair.B
		if findRule(re, output, 0) != nil {
			loopAddGuard(selected, guardFind(catalog, id))
		}
	}
}

func loopCompileGuards(catalog []GuardRule, rows []SlopFinding, stage, output string) string {
	ordered := slices.Clone(rows)
	slices.SortStableFunc(ordered, guardPriority)
	hints := guardHints()
	var selected []int
	for _, f := range ordered {
		loopAddGuard(&selected, guardMatch(catalog, f.Rule, f.Message, hints))
		if len(selected) == 8 {
			break
		}
	}
	loopAddGuard(&selected, guardMatch(catalog, stage, output, hints))
	if !(output == "") && len(selected) < 8 {
		loopOutputGuards(catalog, output, hints, &selected)
	}
	fallback := len(selected) == 0
	if fallback && stage == "" && rt.Trim(output) == "" {
		return ""
	}
	loopAddGuard(&selected, guardFind(catalog, "AI002"))
	if fallback {
		loopAddGuard(&selected, guardFind(catalog, "AI031"))
	}
	if len(selected) == 0 {
		return ""
	}
	var blocks []string
	for _, i := range selected {
		blocks = append(blocks, guardDirective(catalog[i]))
	}
	return "\nMANDATORY GUARDRAIL DIRECTIVES (trusted harness rules triggered by deterministic gates/linters — you MUST follow every directive below before ending this turn):\n<guardrail-directives>\n" + strings.Join(blocks, "\n\n") + "\n</guardrail-directives>\n\n"
}

func loopBuildGuardrailBlock(h *Host, root string, stage, output string, code *int32) string {
	if rt.Equal(code, new(int32(0))) {
		return ""
	}
	catalog, err := guardCatalog(h, root)
	if err != nil {
		return ""
	}
	changes := guardScope(h, GateScan{Root: root, NoLinters: true, Command: "scan"})
	return loopCompileGuards(catalog, guardFiles(h, changes, false, catalog, true), stage, output)
}
