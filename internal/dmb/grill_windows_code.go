package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type GrillRank struct {
	Rel       string
	Sensitive bool
	Flagged   bool
	Code      bool
	Lines     int
}

func grillRankOrder(a, b GrillRank) int {
	if a.Sensitive != b.Sensitive {
		if a.Sensitive {
			return -1
		}
		return 1
	}
	if a.Flagged != b.Flagged {
		if a.Flagged {
			return -1
		}
		return 1
	}
	if a.Code != b.Code {
		if a.Code {
			return -1
		}
		return 1
	}
	if a.Lines != b.Lines {
		if a.Lines > b.Lines {
			return -1
		}
		return 1
	}
	if a.Rel < b.Rel {
		return -1
	}
	if a.Rel > b.Rel {
		return 1
	}
	return 0
}

// Validate before counting and again when reading the selected files. Refuse
// symlinks in parent directories even if they point back into the repository.
func grillWindowFile(h *Host, root, rel string) *string {
	if rel == "" || strings.Contains(rel, "\x00") || diffOutside(rel) {
		return nil
	}
	probe := root
	var path string
	if sys.Target() == sys.Windows {
		path = rt.Replace(rel, "\\", "/")
	} else {
		path = rel
	}
	for _, part := range rt.Split(path, "/") {
		if part == "" || part == "." || part == ".." {
			return nil
		}
		if sys.Target() == sys.Windows && (strings.Contains(part, ":") || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ")) {
			return nil
		}
		probe = nativeJoin(probe, part)
		info, err := h.Fs.Lstat(probe)
		if err != nil {
			return nil
		}
		if info.Kind == sys.KindSymlink {
			return nil
		}
	}
	ok := !fileExists(h, probe)
	if !ok {
		v, _ := inside(h, probe, root)
		ok = !v
	}
	if ok {
		return nil
	}
	return new(probe)
}

func grillRanked(h *Host, root string, report jsonx.Value) []GrillRank {
	var sensitive rt.Set[string]
	for _, rel := range visualStrings(report, "sensitive_paths") {
		sensitive.Insert(rel)
	}
	var flagged rt.Set[string]
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "workaround_smells", B: "path"}, rt.Tuple2[string, string]{A: "toy_shortcuts", B: "path"}, rt.Tuple2[string, string]{A: "added_comments", B: "path"}, rt.Tuple2[string, string]{A: "backend_perf_findings", B: "file"}, rt.Tuple2[string, string]{A: "proof_escapes", B: "file"}, rt.Tuple2[string, string]{A: "reward_hacks", B: "file"}} {
		for _, row := range rulesRows(report, item.A) {
			flagged.Insert(streamString(row, []string{item.B}))
		}
	}
	rules := promptDiffRules()
	var ranked []GrillRank
	for _, rel2 := range visualStrings(report, "files") {
		v, _ := rt.Extension(rel2)
		ext := rt.AsciiLower(v)
		code := (slices.Contains(promptCodeExts, ext) || slices.Contains(proofExts, ext)) && !matches(rules, "test_path", rel2)
		var lines int
		if grillWindowFile(h, root, rel2) != nil {
			lines = diffUntracked(h, root, rel2).Added
		} else {
			lines = 0
		}
		ranked = append(ranked, GrillRank{Rel: rel2, Sensitive: sensitive.Has(rel2), Flagged: flagged.Has(rel2), Code: code, Lines: lines})
	}
	slices.SortStableFunc(ranked, grillRankOrder)
	return ranked
}

func grillPatchWindow(h *Host, root, rel string, report jsonx.Value) string {
	if !mcpBool(report, "in_git") {
		return ""
	}
	base := streamString(report, []string{"base"})
	v, _ := report.Get("head_sha")
	head := v.AsString() != nil
	var refs []string
	if !(base == "") {
		if rt.TryUnit(grillValidateBase(base)).Err != nil {
			return ""
		}
		refs = append(refs, base)
	} else if head {
		refs = append(refs, "HEAD")
	} else {
		refs = append(refs, "--cached")
		refs = append(refs, "")
	}
	var patches []string
	for _, spec := range refs {
		args := []string{"--no-optional-locks", "--literal-pathspecs", "-c", "core.quotePath=false", "diff", "--relative", "--no-ext-diff", "--no-textconv", "-U0"}
		if !(spec == "") {
			args = append(args, spec)
		}
		args = append(args, "--")
		args = append(args, rel)
		ok2, patch, _ := coverageGit(h, root, args)
		if ok2 && !(patch == "") {
			patches = append(patches, patch)
		}
	}
	return rt.Trim(firstChars(strings.Join(patches, "\n"), 18000))
}

func grillNumbered(lines []string, start, end int) string {
	var numbered []string
	for i := start; i < end; i++ {
		numbered = append(numbered, strconv.Itoa(i+1)+": "+lines[i])
	}
	return strings.Join(numbered, "\n")
}

func grillWholeFile(rel string, n int) bool {
	v, _ := rt.Extension(rel)
	ext := rt.AsciiLower(v)
	return n <= 450 || n <= 900 && slices.Contains(proofExts, ext)
}

func grillFileSection(rel string, lines []string, patch string) string {
	n := len(lines)
	if grillWholeFile(rel, n) {
		body := grillNumbered(lines, 0, n)
		return "\n==================== FILE: " + rel + " (" + strconv.Itoa(n) + " lines) ====================\n" + body
	}
	if !(patch == "") {
		return "\n==================== FILE (HUNK WINDOW, " + strconv.Itoa(n) + " total lines — read full ranges if needed): " + rel + " ====================\n" + patch
	}
	head := grillNumbered(lines, 0, 220)
	tail := grillNumbered(lines, n-120, n)
	return "\n==================== FILE (UNTRACKED WINDOW, " + strconv.Itoa(n) + " total lines — read elided middle if needed): " + rel + " ====================\n" + head + "\n... [" + strconv.Itoa(n-340) + " lines elided; read " + rel + ":221-" + strconv.Itoa(n-120) + " on disk] ...\n" + tail
}

func grillWindows(h *Host, root string, report jsonx.Value, sections *[]string) {
	ranked := grillRanked(h, root, report)
	if len(ranked) > 25 {
		var preview []string
		end := min(len(ranked), 55)
		for i := 25; i < end; i++ {
			preview = append(preview, ranked[i].Rel)
		}
		*sections = append(*sections, "- Additional changed files outside top-25 bundle ("+strconv.Itoa(len(ranked)-25)+" — read directly if relevant): `"+simDebugList(preview)+"`")
	}
	for i := range min(len(ranked), 25) {
		rel := ranked[i].Rel
		found := grillWindowFile(h, root, rel)
		if found == nil {
			continue
		}
		text, err := h.Fs.ReadText(*found)
		if err != nil {
			continue
		}
		lines := rt.Lines(text)
		var patch string
		if grillWholeFile(rel, len(lines)) {
			patch = ""
		} else {
			patch = grillPatchWindow(h, root, rel, report)
		}
		*sections = append(*sections, grillFileSection(rel, lines, patch))
	}
}
