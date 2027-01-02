package dmb

import (
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type GrillLeak struct {
	Kind    string
	Line    int
	Excerpt string
}

func grillExcerpt(collapsed string, hit Hit) string {
	var start int
	if hit.Start >= 12 {
		start = hit.Start - 12
	} else {
		start = 0
	}
	end := min(hit.End+12, len(collapsed))
	for start > 0 && collapsed[start]&192 == 128 {
		start--
	}
	for end < len(collapsed) && collapsed[end]&192 == 128 {
		end++
	}
	return firstChars(rt.Trim(collapsed[start:end]), 100)
}

func grillLeaks(text string, rules rt.Map[string, Pattern]) []GrillLeak {
	normalized := grillNormalize(text)
	collapsed, origin := grillFold(normalized, true)
	var leaks []GrillLeak
	patterns := []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "receipt_key", B: "worker-receipt"}, rt.Tuple2[string, string]{A: "receipt_words", B: "worker-receipt"}, rt.Tuple2[string, string]{A: "thinking_tag", B: "reasoning-marker"}}
	kinds := grillKinds()
	for i := range len(kinds) {
		patterns = append(patterns, rt.Tuple2[string, string]{A: "signal" + strconv.Itoa(i), B: kinds[i]})
	}
	for _, pattern := range patterns {
		key, kind := pattern.A, pattern.B
		cursor := 0
		line := 1
		for _, hit := range captures(rules, key, collapsed) {
			for cursor < origin[hit.Start] {
				if normalized[cursor] == 10 {
					line++
				}
				cursor++
			}
			leaks = append(leaks, GrillLeak{Kind: kind, Line: line, Excerpt: grillExcerpt(collapsed, hit)})
		}
	}
	lines := rt.Split(grillFolded(normalized), "\n")
	for i := range len(lines) {
		line := lines[i]
		trimmed := workerNorm(line)
		reasoning := matches(rules, "label_line", line)
		if found := grillFirst(rules, "fence", line); found != nil {
			reasoning = reasoning || matches(rules, "thinking_fence_info", found.Groups[2])
		}
		if found2 := grillFirst(rules, "heading", line); found2 != nil {
			reasoning = reasoning || matches(rules, "label_heading", found2.Groups[2])
		}
		if reasoning {
			leaks = append(leaks, GrillLeak{Kind: "reasoning-marker", Line: i + 1, Excerpt: firstChars(trimmed, 100)})
		}
		if matches(rules, "standalone_signal", trimmed) {
			leaks = append(leaks, GrillLeak{Kind: "pass-claim", Line: i + 1, Excerpt: firstChars(trimmed, 100)})
		}
	}
	return leaks
}

func grillAssertClean(frame string, spec, commands string) error {
	var issues []string
	rules := grillPatterns()
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "frame", B: frame}, rt.Tuple2[string, string]{A: "spec", B: spec}, rt.Tuple2[string, string]{A: "commands", B: commands}} {
		part, text := item.A, item.B
		for _, leak := range grillLeaks(text, rules) {
			issues = append(issues, "  - "+part+" line "+strconv.Itoa(leak.Line)+" ["+leak.Kind+"]: "+jsonx.Encode(leak.Excerpt))
		}
	}
	if !(len(issues) == 0) {
		return DbError{Message: "blind bundle refused: author signals leaked into the bundle (reword the spec or commands, or drop the offending input):\n" + strings.Join(issues, "\n")}
	}
	return nil
}

func grillResolveCommit(h *Host, root string, revision, label string) (string, error) {
	if revision == "" || strings.HasPrefix(revision, "-") {
		return "", DbError{Message: "invalid " + label + " ref " + jsonx.Encode(revision)}
	}
	sha := rt.Trim(rt.Or(boardGit(h, root, []string{"rev-parse", "--verify", "--quiet", revision + "^{commit}"}), ""))
	if sha == "" {
		return "", DbError{Message: "cannot resolve " + label + " ref " + jsonx.Encode(revision) + " to a commit"}
	}
	return sha, nil
}

func grillPatch(h *Host, root string, base, head string) (string, error) {
	cmd := sys.NewCommand("git")
	cmd.Args = []string{"--no-optional-locks", "-c", "core.quotePath=false", "-C", root, "diff", "--no-color", "--no-ext-diff", "--no-textconv", base, head, "--"}
	out, err := f2pCapture(h, cmd)
	if err != nil {
		failure := err.(sys.IoError)
		return "", DbError{Message: "git diff " + base + ".." + head + " failed: " + gateMapError(failure.Kind)}
	}
	if out.Status != sys.ExitCode(0) {
		return "", DbError{Message: "git diff " + base + ".." + head + " failed: " + rt.Trim(rt.Lossy(out.Stderr))}
	}
	diff := rt.Lossy(out.Stdout)
	if rt.Trim(diff) == "" {
		return "", DbError{Message: "blind bundle refused: BASE " + firstChars(base, 12) + " and HEAD " + firstChars(head, 12) + " have an empty diff"}
	}
	return diff, nil
}

func grillCommandList(supplied []string, transcript string) ([]string, error) {
	var commands []string
	for _, batch := range [][]string{slices.Clone(supplied), grillExtractCommands(transcript)} {
		for _, raw := range batch {
			cmd := rt.Trim(raw)
			if !grillPlain(cmd) {
				return nil, DbError{Message: "blind bundle refused: command must be one printable line: " + jsonx.Encode(cmd)}
			}
			if !slices.Contains(commands, cmd) {
				commands = append(commands, cmd)
			}
		}
	}
	if len(commands) == 0 {
		return nil, DbError{Message: "blind bundle refused: no repro/check commands; pass --check-cmd so the verifier can run them cold"}
	}
	return commands, nil
}

func grillCommandFence(commands string) string {
	var fence strings.Builder
	fence.WriteString("```")
	run := 0
	for i := range len(commands) {
		if commands[i] == 96 {
			run++
			if run >= len(fence.String()) {
				fence.WriteString("`")
			}
		} else {
			run = 0
		}
	}
	return fence.String()
}

type GrillBlind struct {
	Mode           string   `json:"mode"`
	BundlePath     string   `json:"bundle_path"`
	Base           string   `json:"base,required"`
	Head           string   `json:"head,required"`
	SpecSha256     string   `json:"spec_sha256,required"`
	DiffSha256     string   `json:"diff_sha256,required"`
	Commands       []string `json:"commands,required"`
	VerifierPrompt string   `json:"verifier_prompt"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *GrillBlind) SetDefaults() {
	v.Mode = "blind"
}

func grillBundleText(info GrillBlind, spec, diff string) (string, error) {
	frame := "# Blind Verification Bundle\n"
	frame += "Input for a verifier or judge. It holds the frozen spec, the diff and the commands to run cold; no author material is included.\n"
	frame += ("- BASE: " + info.Base + "\n- HEAD: " + info.Head + "\n")
	frame += ("- Spec: " + strconv.Itoa(len(spec)) + " bytes, sha256 " + info.SpecSha256 + "\n")
	frame += ("- Diff: " + strconv.Itoa(len(diff)) + " bytes, sha256 " + info.DiffSha256 + "\n")
	frame += "\n## Verifier protocol\n"
	frame += "Run every command below yourself, from the repository root at HEAD, and report the exit code you observe for each. Judge the diff against the spec from your own runs only.\n"
	joined := strings.Join(info.Commands, "\n")
	fence := grillCommandFence(joined)
	if err := grillAssertClean(frame, spec, joined); err != nil {
		return "", err
	}
	bundle := frame
	bundle += ("\n## Frozen spec\n-----BEGIN SPEC bytes=" + strconv.Itoa(len(spec)) + " sha256=" + info.SpecSha256 + "-----\n")
	bundle += spec
	if !strings.HasSuffix(spec, "\n") {
		bundle += "\n"
	}
	bundle += ("-----END SPEC sha256=" + info.SpecSha256 + "-----\n")
	bundle += ("\n## Commands to run cold\n" + fence + "sh\n" + joined + "\n" + fence + "\n")
	bundle += ("\n## Diff BASE..HEAD\n-----BEGIN DIFF bytes=" + strconv.Itoa(len(diff)) + " sha256=" + info.DiffSha256 + "-----\n")
	bundle += diff
	if !strings.HasSuffix(diff, "\n") {
		bundle += "\n"
	}
	bundle += ("-----END DIFF sha256=" + info.DiffSha256 + "-----\n")
	return bundle, nil
}

func grillBlind(h *Host, root string, spec []byte, commands []string, transcript, slug string, base *string, head string) (jsonx.Value, error) {
	safe, err := proofRoot(h, root)
	if err != nil {
		return jsonx.Value{}, err
	}
	if !gapSlug(slug) {
		return jsonx.Value{}, DbError{Message: "invalid slug " + jsonx.Encode(slug) + ": use lowercase kebab-case"}
	}
	if !proofGitRoot(h, safe) {
		return jsonx.Value{}, DbError{Message: "blind bundle needs a git repository: the diff is BASE..HEAD"}
	}
	if base != nil {
		if err := grillValidateBase(*base); err != nil {
			return jsonx.Value{}, err
		}
	}
	if rt.Trim(head) == "" {
		return jsonx.Value{}, DbError{Message: "--head cannot be empty"}
	}
	if strings.HasPrefix(rt.Trim(head), "-") {
		return jsonx.Value{}, DbError{Message: "invalid --head " + jsonx.Encode(head) + ": git ref must not start with '-'"}
	}
	found := base
	if found == nil {
		found = new(quotaMergeBase(h, safe))
	}
	reference := *found
	if reference == "" {
		return jsonx.Value{}, DbError{Message: "blind bundle needs --base <ref>: no merge base could be inferred"}
	}
	from, err := grillResolveCommit(h, safe, reference, "base")
	if err != nil {
		return jsonx.Value{}, err
	}
	to, err := grillResolveCommit(h, safe, head, "head")
	if err != nil {
		return jsonx.Value{}, err
	}
	diff, err := grillPatch(h, safe, from, to)
	if err != nil {
		return jsonx.Value{}, err
	}
	text, err := rt.Text(spec)
	if err != nil {
		return jsonx.Value{}, DbError{Message: "blind bundle refused: the spec is not valid UTF-8 (" + promptUTF8Error(spec) + ")"}
	}
	if rt.Trim(text) == "" {
		return jsonx.Value{}, DbError{Message: "blind bundle refused: the frozen spec is empty"}
	}
	v, err := grillCommandList(commands, transcript)
	if err != nil {
		return jsonx.Value{}, err
	}
	info := GrillBlind{
		Base:       from,
		Head:       to,
		Commands:   v,
		SpecSha256: hex.EncodeToString(rt.SHA256(spec)),
		DiffSha256: hex.EncodeToString(rt.SHA256([]byte(diff))),
		Mode:       "blind",
	}
	bundle, err := grillBundleText(info, text, diff)
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, err := grillScratch(h, safe)
	if err != nil {
		return jsonx.Value{}, err
	}
	dir, err := proofContained(h, nativeJoin(v2, "self-grill/"+slug), safe)
	if err != nil {
		return jsonx.Value{}, err
	}
	path := nativeJoin(dir, "blind-bundle.md")
	if err := proofWrite(h, path, safe, bundle); err != nil {
		return jsonx.Value{}, err
	}
	info.BundlePath = path
	info.VerifierPrompt = "Read ONLY `" + path + "` first. Run every command it lists yourself from the repository root at HEAD " + firstChars(info.Head, 12) + ", and report your own exit code for each. Prove each spec criterion from your own runs and the diff, then try once to break it. Reply `VERDICT: DONE` or `VERDICT: NOT DONE` with the command that shows each criterion."
	v3, err := jsonx.Parse(jsonx.Encode(info))
	if err != nil {
		return jsonx.Value{}, DbError{Message: "failed to serialize blind bundle"}
	}
	return v3, nil
}
