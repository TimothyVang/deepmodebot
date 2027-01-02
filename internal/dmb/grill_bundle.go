package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func grillClaims(text string) []string {
	var warnings []string
	if text == "" {
		return warnings
	}
	var rules rt.Map[string, Pattern]
	rules.Insert("overclaim", compileRule(`(?i)(?:^|[^A-Za-z0-9_])(100%|always\s+works|never\s+fails|zero\s+(?:bugs|errors|failures|gaps)|completely\s+bug[- ]free|supports?\s+all|handles?\s+every|guaranteed\s+to)(?:$|[^A-Za-z0-9_])`))
	for _, hit := range captures(rules, "overclaim", text) {
		warnings = append(warnings, hit.Groups[1])
	}
	return warnings
}

func grillBundle(h *Host, rootArg string, opts GrillArgs, claims string) (jsonx.Value, error) {
	root, err := proofRoot(h, rootArg)
	if err != nil {
		return jsonx.Value{}, err
	}
	f := opts.Flags
	slug, ok := f.Get("--slug")
	if !ok {
		slug = "prosecutor"
	}
	if !gapSlug(slug) {
		return jsonx.Value{}, DbError{Message: "invalid slug " + simDebug(slug) + ": use lowercase kebab-case"}
	}
	scratch, err := grillScratch(h, root)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, v2 := f.Get("--base")
	base := rt.TryOK(v, v2, rt.NotFound{}).Option()
	v3, err := grillReport(h, root, base, false, opts.Files)
	if err != nil {
		return jsonx.Value{}, err
	}
	path, err := proofContained(h, nativeJoin(scratch, "self-grill/"+slug+"/prosecutor-bundle.md"), root)
	if err != nil {
		return jsonx.Value{}, err
	}
	warnings := grillClaims(claims)
	sections := []string{"# Adaptive Hotspot Prosecutor Bundle", "- Project root: `" + root + "`", "- Measured diff size: `" + boardDisplay(v3, "measured_size", "none") + "` (" + jsonField(v3, "file_count") + " files, +" + jsonField(v3, "lines_added") + "/-" + jsonField(v3, "lines_deleted") + " lines)", "- Tree digest: `" + boardDisplay(v3, "tree_digest", "") + "`", "- Sensitive paths: `" + jsonField(v3, "sensitive_paths") + "`", "- Mechanical flags: comments=" + jsonField(v3, "added_comment_count") + ", workaround_smells=" + jsonField(v3, "workaround_smell_count") + ", toy_shortcuts=" + jsonField(v3, "toy_shortcut_count") + ", reward_hacks=" + jsonField(v3, "reward_hack_count")}
	if !(rt.Trim(claims) == "") {
		sections = append(sections, "\n## Draft Claims Under Audit\n"+rt.Trim(claims))
		if len(warnings) > 0 {
			sections = append(sections, "\nMechanical universal-claim triggers to verify strictly: "+simDebugList(warnings))
		}
	}
	confession, _ := f.Get("--confession")
	if !(rt.Trim(confession) == "") {
		sections = append(sections, "\n## Part B1 — Builder Confession (Known Shortcuts & Risks)\n"+rt.Trim(confession))
	}
	v4, v5 := f.Get("--spec-rubric")
	rubric := rt.TryOK(v4, v5, rt.NotFound{}).Option()
	spec, score := grillScoreboard(h, root, rubric)
	if !(spec == "") {
		sections = append(sections, spec)
	}
	quality, meta := grillQuality(h, root, base, opts.Files)
	if !(quality == "") {
		sections = append(sections, quality)
	}
	grillWindows(h, root, v3, &sections)
	if err := proofWrite(h, path, root, strings.Join(sections, "\n")+"\n"); err != nil {
		return jsonx.Value{}, err
	}
	prompt := "Read ONLY `" + path + "` first (read additional ranges in `" + root + "` only for `[HUNK WINDOW]` files).\nRun the 3-step Adaptive Hotspot Prosecutor + Independent Sieve in a SINGLE pass:\n1. Adaptive Hotspot Map (5 lines): weight ~75% of probes on the highest-complexity code/regex/state/concurrency/security modules in the bundle and ~25% on Draft Claims & Docs vs literal code.\n2. Exhaustive Divergent Hunt: push past surface checks to brainstorm 50+ concrete candidate bugs, Goodhart reward hacks (weakened thresholds/tests, skipped references, procedural box/cone stand-ins, unverified provenance), false positives, false negatives, edge cases, and overclaims (do NOT filter early).\n3. Independent Prosecutor Sieve: keep ONLY 100% code-provable P0/P1/P2 Gaps, Reward Hacks, and text-vs-code Overclaims with exact `<file>:<line>`, concrete trigger input, and root-cause fix. Drop hypothetical '$90 trillion' filler."
	var fields rt.Map[string, jsonx.Value]
	for _, key := range []string{"measured_size", "file_count", "tree_digest"} {
		v6, _ := v3.Get(key)
		fields.Insert(key, v6)
	}
	fields.Insert("bundle_path", cockpitStr(path))
	v6, err := jsonx.Parse(jsonx.Encode(warnings))
	if err != nil {
		v6 = jsonx.Value{}
	}
	fields.Insert("claim_warnings", v6)
	fields.Insert("spec_rubric", score)
	fields.Insert("code_quality", meta)
	fields.Insert("prosecutor_prompt", cockpitStr(prompt))
	v7, err := jsonx.Parse(jsonx.Encode(fields))
	if err != nil {
		v7 = jsonx.Value{}
	}
	return v7, nil
}
