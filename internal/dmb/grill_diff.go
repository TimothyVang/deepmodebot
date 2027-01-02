package dmb

import (
	"math"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func grillExplicitStats(h *Host, root string, files []string) (rt.Map[string, rt.Tuple2[int, int]], error) {
	var stats rt.Map[string, rt.Tuple2[int, int]]
	for _, raw := range files {
		path, err := boardContained(h, root, raw)
		if err != nil {
			return rt.Map[string, rt.Tuple2[int, int]]{}, err
		}
		if !fileExists(h, path) {
			continue
		}
		found := fenceRelative(root, path)
		if found == nil {
			return rt.Map[string, rt.Tuple2[int, int]]{}, DbError{Message: "path " + path + " escapes project root " + root}
		}
		rel := *found
		stats.Insert(rel, rt.Tuple2[int, int]{A: diffUntracked(h, root, rel).Added, B: 0})
	}
	return stats, nil
}

// Keep the reported base distinct from HEAD used as the implicit patch baseline.
func grillMeasure(h *Host, root string, rules rt.Map[string, Pattern], requested *string, git, staged bool, explicit *[]string, limit int) (PromptDiff, []string, *string, *string, error) {
	var head *string
	base := requested
	var stats rt.Map[string, rt.Tuple2[int, int]]
	if explicit != nil {
		v, err := grillExplicitStats(h, root, *explicit)
		if err != nil {
			return PromptDiff{}, nil, nil, nil, err
		}
		stats = v
	} else if git {
		sha := rt.Trim(rt.Or(quotaGit(h, root, []string{"rev-parse", "--short", "HEAD"}), ""))
		if !(sha == "") {
			head = new(sha)
		}
		changes, effective := promptDiffStats(h, root, rules, requested, staged, head)
		stats = changes
		base = effective
	} else {
		files := proofTreeFiles(h, root, false)
		for i := range min(len(files), 150) {
			stats.Insert(files[i], rt.Tuple2[int, int]{A: diffUntracked(h, root, files[i]).Added, B: 0})
		}
	}
	files2 := slices.Clone(stats.Keys())
	rt.Sort(files2)
	report := promptDiffSummary(rules, stats)
	if git {
		found := base
		if found == nil {
			var v string
			if !staged && head != nil {
				v = "HEAD"
			} else {
				v = ""
			}
			found = new(v)
		}
		patchBase := *found
		targets := promptScanTargets(files2, rules)
		promptScanAdded(h, root, rules, targets, patchBase, staged, &report, limit)
	}
	return report, files2, head, base, nil
}

func grillMotionFile(h *Host, root string, path, ext string) bool {
	if !ciIn([]string{"ts", "tsx", "js", "jsx", "mjs", "cjs", "css", "scss"}, ext) {
		return false
	}
	low := rt.AsciiLower(rt.Replace(path, "\\", "/"))
	if strings.HasPrefix(low, "tests/") || strings.Contains(low, "/tests/") || strings.HasPrefix(low, "plugins/deepmodebot/") {
		return false
	}
	if strings.HasPrefix(low, "remotion/") || strings.Contains(low, "/remotion/") || strings.HasPrefix(low, "compositions/") || strings.Contains(low, "/compositions/") {
		return true
	}
	found := grillText(h, root, path)
	if found == nil {
		return false
	}
	text := *found
	for _, marker := range []string{"from 'remotion'", "from \"remotion\"", "@remotion/", "useCurrentFrame(", "@react-three/rapier", "@react-three/postprocessing", "p5.brush", "pixelfx", "hyperframes"} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

type GrillDetails struct {
	Root                        string        `json:"root,required"`
	InGit                       bool          `json:"in_git,required"`
	HeadSha                     *string       `json:"head_sha"`
	TreeDigest                  string        `json:"tree_digest,required"`
	Base                        *string       `json:"base"`
	Staged                      bool          `json:"staged,required"`
	TotalLines                  int           `json:"total_lines,required"`
	Files                       []string      `json:"files,required"`
	ProofPaths                  []string      `json:"proof_paths"`
	ShellPaths                  []string      `json:"shell_paths"`
	SchemaPaths                 []string      `json:"schema_paths"`
	SkillPaths                  []string      `json:"skill_paths"`
	UIPaths                     []string      `json:"ui_paths"`
	MotionPaths                 []string      `json:"motion_paths"`
	RecommendCrossFamilySkeptic bool          `json:"recommend_cross_family_skeptic"`
	BackendPerfCount            int           `json:"backend_perf_count"`
	BackendPerfFindings         []jsonx.Value `json:"backend_perf_findings"`
	ProofEscapeCount            int           `json:"proof_escape_count"`
	ProofEscapes                []jsonx.Value `json:"proof_escapes"`
	RewardHackCount             int           `json:"reward_hack_count"`
	RewardHacks                 []jsonx.Value `json:"reward_hacks"`
	UIFindingCount              int           `json:"ui_finding_count"`
	UIFindings                  []jsonx.Value `json:"ui_findings"`
	UIReceiptStatus             string        `json:"ui_receipt_status"`
}

func grillCategorize(h *Host, data *GrillDetails, rules rt.Map[string, Pattern]) {
	skill := compileRule(`(?i)(?:^|/)(?:SKILL\.md$|commands/|references/|agents/|prompts?/|\.claude-plugin/|\.antigravity-plugin/|\.omp-plugin/)`)
	for _, path := range data.Files {
		v, _ := rt.Extension(path)
		ext := rt.AsciiLower(v)
		if !matches(rules, "test_path", path) {
			if slices.Contains(proofExts, ext) {
				data.ProofPaths = append(data.ProofPaths, path)
			}
			if ciIn([]string{"html", "htm", "css", "scss", "jsx", "tsx", "vue", "svelte", "astro"}, ext) {
				data.UIPaths = append(data.UIPaths, path)
			}
		}
		if ciIn([]string{"sh", "bash", "zsh", "ps1", "cmd", "bat", "py", "mjs", "cjs", "ts", "js"}, ext) {
			data.ShellPaths = append(data.ShellPaths, path)
		}
		if ciIn([]string{"json", "yaml", "yml", "toml", "sql", "ini", "cfg"}, ext) {
			data.SchemaPaths = append(data.SchemaPaths, path)
		}
		if findRule(skill, path, 0) != nil {
			data.SkillPaths = append(data.SkillPaths, path)
		}
		if grillMotionFile(h, data.Root, path, ext) {
			data.MotionPaths = append(data.MotionPaths, path)
		}
	}
}

func grillCompleteReport(summary PromptDiff, data GrillDetails) (jsonx.Value, error) {
	v, err := jsonx.Parse(jsonx.Encode(summary))
	if err != nil {
		return jsonx.Value{}, DbError{Message: "cannot encode diff summary"}
	}
	fields := decisionFields(v)
	details, err := jsonx.Parse(jsonx.Encode(data))
	if err != nil {
		return jsonx.Value{}, DbError{Message: "cannot encode diff findings"}
	}
	if details.IsObject() {
		keys := details.Keys()
		values := details.Items()
		for i := range len(keys) {
			fields.Insert(keys[i], values[i])
		}
	}
	// Questions consider all findings, including critical hits beyond the displayed sample.
	full := rulesObj(fields)
	questions := grillQuestions("checks", full)
	v2, err := jsonx.Parse(jsonx.Encode(questions))
	if err != nil {
		v2 = jsonx.Value{}
	}
	fields.Insert("questions", v2)
	for _, key := range []string{"added_comments", "workaround_smells", "toy_shortcuts", "backend_perf_findings", "proof_escapes", "reward_hacks", "ui_findings"} {
		v3, _ := full.Get(key)
		if !v3.IsList() {
			continue
		}
		items := v3.Items()
		if len(items) <= 25 {
			continue
		}
		var sample []jsonx.Value
		for i := range 25 {
			sample = append(sample, items[i])
		}
		v4, err := jsonx.Parse(jsonx.Encode(sample))
		if err != nil {
			v4 = jsonx.Value{}
		}
		fields.Insert(key, v4)
	}
	return rulesObj(fields), nil
}

func grillReport(h *Host, root string, base *string, staged bool, explicit *[]string) (jsonx.Value, error) {
	safe, err := proofRoot(h, root)
	if err != nil {
		return jsonx.Value{}, err
	}
	if base != nil {
		if err := grillValidateBase(*base); err != nil {
			return jsonx.Value{}, err
		}
	}
	rules := promptDiffRules()
	git := proofGitRoot(h, safe)
	summary, files, head, effective, err := grillMeasure(h, safe, rules, base, git, staged, explicit, math.MaxInt)
	if err != nil {
		return jsonx.Value{}, err
	}
	data := GrillDetails{
		Root:       safe,
		InGit:      git,
		HeadSha:    head,
		TreeDigest: "",
		Base:       effective,
		Staged:     staged,
		TotalLines: summary.LinesAdded + summary.LinesDeleted,
		Files:      slices.Clone(files),
	}
	grillCategorize(h, &data, rules)
	data.RecommendCrossFamilySkeptic = summary.MeasuredSize == "L" || !(len(summary.SensitivePaths) == 0) || !(len(data.ProofPaths) == 0)
	data.BackendPerfFindings = grillBackendPerfTraps(h, safe, files)
	data.BackendPerfCount = len(data.BackendPerfFindings)
	data.ProofEscapes = grillProofEscapes(h, safe, files)
	data.ProofEscapeCount = len(data.ProofEscapes)
	data.RewardHacks = grillRewardHacks(h, safe, files, effective, staged)
	data.RewardHackCount = len(data.RewardHacks)
	data.UIFindings = grillUIFindings(h, safe, data.UIPaths)
	data.UIFindingCount = len(data.UIFindings)
	data.UIReceiptStatus = grillUIReceiptStatus(h, safe, data.UIPaths)
	v, err := grillDigest(h, safe)
	if err != nil {
		return jsonx.Value{}, err
	}
	data.TreeDigest = v
	v2, err := grillCompleteReport(summary, data)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}
