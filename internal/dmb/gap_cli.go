package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const researchHelp string = `Usage: dmb research <subcommand> [options]

Discovery (dmb-net):
  search                Concurrent multi-source search (--query, --preset, --sources, --university, --peer-reviewed, --since, --limit,
                        --auto-route, --no-cache, --cache-ttl, --cache-dir, --no-guard, --api-base)
  sources               Browse the curated source catalog (--query, --domain, --university-only, --live-only, --peer-reviewed-only)
  route                 Map a query to source domains and adapters (--query)
  guard                 Scan fetched text for prompt-injection payloads (--path FILE | --text TEXT, --strict)
  cache-stats           Inspect or maintain the research cache (--cache-dir, --prune, --clear)

Ledger (dmb-gate gap; address a ledger with --dir DIR or --root ROOT --slug SLUG):
  init-research         Create .scratch/research/<slug>/ledger.json + repo gap baseline (--question, --sources, --scope-entities)
  add-question          Add a question-bank entry (--question, --id, --priority high|medium|low, --discovered-by, --force)
  update-question       Update a question (--id, --status pending|in_progress|resolved|failed|discarded, --priority, --error)
  record-claim          Record a receipt-backed claim (--id, --claim, --evidence-tier, --primary-receipt, --disconfirmation-probe,
                        --disconfirmation-result, --caveat, --question-id, --curation, --tags, --counterfactual, --specific-to-source)
  curate-claim          Set curation status/tags (--id, --status raw|curated|discarded, --tags)
  record-contradiction  Record a claim conflict (--claim-a, --claim-b, --summary, --id, --status open|resolved, --resolution, --resolution-question)
  record-gap            Record a SOTA-vs-repo gap row (--id, --capability, --source-ref, --repo-state, --repo-evidence, --priority, --leverage)
  status                Readiness digest: questions, claims, contradictions, gaps, uncovered scope, blockers
  check-citations       Audit a report's [n] citations against canonical receipts (--file, --repair, --strict)
  verify-research       Gate the ledger (--strict, --require-gap-matrix, --min-support, --render [OUT.md])

All subcommands accept --json.`

type GapOptions struct {
	Sub       string
	Args      rt.Map[string, string]
	Flags     rt.Set[string]
	Specific  *bool
	Threshold *float64
	Render    *string
}

func gapValidateOptions(sub string, opts *GapOptions) error {
	v, v2 := opts.Args.Get("--specific-to-source")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		subject := rt.AsciiLower(rt.Trim(result.Value))
		switch subject {
		case "true", "yes", "1":
			opts.Specific = new(true)
		case "false", "no", "0":
			opts.Specific = new(false)
		default:
			return UsageError{Message: "--specific-to-source expects true|false"}
		}
	}
	v3, v4 := opts.Args.Get("--min-support")
	if result2 := rt.TryOK(v3, v4, rt.NotFound{}); result2.Err == nil {
		n, err := rt.ParseFloat(result2.Value)
		if err != nil {
			n = -1.0
		}
		if !(n >= 0.0 && n <= 1.0) {
			return UsageError{Message: "--min-support expects a number in 0..=1"}
		}
		opts.Threshold = new(n)
	}
	if sub == "check-citations" {
		v5, _ := opts.Args.Get("--file")
		if v5 == "" {
			return UsageError{Message: "--file <report.md> is required"}
		}
	}
	return nil
}

func gapOptions(sub string, args []string) (GapOptions, error) {
	opts := GapOptions{Sub: sub}
	var values []string
	switch sub {
	case "init-research":
		values = []string{"--question", "--scope-entities", "--sources"}
	case "add-question":
		values = []string{"--id", "--question", "--priority", "--discovered-by"}
	case "update-question":
		values = []string{"--id", "--status", "--priority", "--error"}
	case "record-claim":
		values = []string{"--id", "--claim", "--evidence-tier", "--primary-receipt", "--disconfirmation-probe", "--disconfirmation-result", "--caveat", "--question-id", "--curation", "--tags", "--counterfactual", "--specific-to-source"}
	case "curate-claim":
		values = []string{"--id", "--status", "--tags"}
	case "record-contradiction":
		values = []string{"--id", "--claim-a", "--claim-b", "--summary", "--status", "--resolution", "--resolution-question"}
	case "record-gap":
		values = []string{"--id", "--capability", "--source-ref", "--repo-state", "--repo-evidence", "--priority", "--leverage"}
	case "check-citations":
		values = []string{"--file"}
	case "verify-research":
		values = []string{"--min-support"}
	default:
		values = []string{}
	}
	values = append(values, "--root")
	values = append(values, "--slug")
	if sub != "init-research" {
		values = append(values, "--dir")
	}
	switches := []string{"--json"}
	if sub == "add-question" || sub == "init-research" {
		switches = append(switches, "--force")
	}
	if sub == "verify-research" || sub == "check-citations" {
		switches = append(switches, "--strict")
	}
	if sub == "verify-research" {
		switches = append(switches, "--require-gap-matrix")
	}
	if sub == "check-citations" {
		switches = append(switches, "--repair")
	}
	i := 0
	for i < len(args) {
		key := args[i]
		i++
		if slices.Contains(values, key) && i < len(args) {
			opts.Args.Insert(key, args[i])
			i++
		} else if slices.Contains(switches, key) {
			opts.Flags.Insert(key)
		} else if sub == "verify-research" && key == "--render" {
			opts.Render = new("")
			if i < len(args) && !strings.HasPrefix(args[i], "-") {
				opts.Render = new(args[i])
				i++
			}
		} else {
			return GapOptions{}, UsageError{Message: "unknown argument `" + key + "`"}
		}
	}
	if err := gapValidateOptions(sub, &opts); err != nil {
		return GapOptions{}, err
	}
	return opts, nil
}

func gapAction(h *Host, opts GapOptions) (jsonx.Value, error) {
	a := opts.Args
	v, _ := a.Get("--dir")
	v2, _ := a.Get("--root")
	v3, _ := a.Get("--slug")
	target := LedgerTarget{Dir: v, Root: v2, Slug: v3}
	id, _ := a.Get("--id")
	status, _ := a.Get("--status")
	priority, _ := a.Get("--priority")
	question, _ := a.Get("--question")
	force := opts.Flags.Has("--force")
	switch opts.Sub {
	case "init-research":
		var sources []string
		v4, _ := a.Get("--sources")
		for _, part := range rt.Split(v4, ",") {
			if !(rt.Trim(part) == "") {
				sources = append(sources, rt.Trim(part))
			}
		}
		v5, ok8 := a.Get("--root")
		if !ok8 {
			v5 = "."
		}
		v6, _ := a.Get("--scope-entities")
		v7, err := gapInit(h, v5, target.Slug, question, sources, gapNormalizeCsv(v6), force)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v7, nil
	case "add-question":
		v4, _ := a.Get("--discovered-by")
		v5, err := gapAddQuestion(h, target, ResearchQuestion{ID: id, Question: question, Priority: priority, DiscoveredBy: v4}, force)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v5, nil
	case "update-question":
		v6, v7 := a.Get("--error")
		v8, err := gapUpdateQuestion(h, target, id, status, priority, rt.TryOK(v6, v7, rt.NotFound{}).Option())
		if err != nil {
			return jsonx.Value{}, err
		}
		return v8, nil
	case "record-claim":
		v9, _ := a.Get("--claim")
		v10, _ := a.Get("--evidence-tier")
		v11, _ := a.Get("--primary-receipt")
		v12, _ := a.Get("--disconfirmation-probe")
		v13, _ := a.Get("--disconfirmation-result")
		v14, _ := a.Get("--caveat")
		input := ClaimInput{
			ID:                    id,
			Claim:                 v9,
			EvidenceTier:          v10,
			PrimaryReceipt:        v11,
			DisconfirmationProbe:  v12,
			DisconfirmationResult: v13,
			Caveat:                v14,
		}
		v15, _ := a.Get("--question-id")
		v16, _ := a.Get("--curation")
		v17, _ := a.Get("--tags")
		v19 := gapNormalizeCsv(v17)
		v18, _ := a.Get("--counterfactual")
		annotations := ClaimAnnotations{QuestionID: v15, CurationStatus: v16, Tags: v19, CounterfactualCheck: v18, SpecificToReference: opts.Specific}
		v20, err := gapRecordClaim(h, target, input, annotations)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v20, nil
	case "curate-claim":
		var tags *[]string
		v21, v22 := a.Get("--tags")
		if result := rt.TryOK(v21, v22, rt.NotFound{}); result.Err == nil {
			tags = new(gapNormalizeCsv(result.Value))
		} else {
			tags = nil
		}
		v23, err := gapCurateClaim(h, target, id, status, tags)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v23, nil
	case "record-contradiction":
		v24, _ := a.Get("--claim-a")
		v25, _ := a.Get("--claim-b")
		v26, _ := a.Get("--summary")
		v27, _ := a.Get("--resolution")
		v28, _ := a.Get("--resolution-question")
		v29, err := gapRecordContradiction(h, target, ResearchContradiction{ID: id, Status: status, ClaimA: v24, ClaimB: v25, Summary: v26, Resolution: v27, ResolutionQuestion: v28})
		if err != nil {
			return jsonx.Value{}, err
		}
		return v29, nil
	case "record-gap":
		v30, _ := a.Get("--capability")
		v31, _ := a.Get("--source-ref")
		v32, _ := a.Get("--repo-state")
		v33, _ := a.Get("--repo-evidence")
		v34, _ := a.Get("--leverage")
		v35, err := gapRecordGap(h, target, ResearchGap{ID: id, Priority: priority, Capability: v30, SourceRef: v31, RepoState: v32, RepoEvidence: v33, Leverage: v34})
		if err != nil {
			return jsonx.Value{}, err
		}
		return v35, nil
	case "check-citations":
		v36, _ := a.Get("--file")
		v37, err := gapCheckCitations(h, target, v36, opts.Flags.Has("--repair"))
		if err != nil {
			return jsonx.Value{}, err
		}
		return v37, nil
	case "verify-research":
		v38, err := gapVerify(h, target, opts.Flags.Has("--strict"), opts.Flags.Has("--require-gap-matrix"), opts.Render, opts.Threshold)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v38, nil
	default:
		v39, err := gapResearchStatus(h, target)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v39, nil
	}
}

func gapSummaryLines(v jsonx.Value, key, label string) string {
	var lines strings.Builder
	v2, _ := v.Get(key)
	if v2.IsList() {
		items := v2.Items()
		for i := range len(items) {
			var item jsonx.Value = items[i]
			found := item.AsString()
			if found == nil {
				continue
			}
			line := *found
			lines.WriteString("\n  " + label + ": " + line)
		}
	}
	return lines.String()
}

func gapSummary(h *Host, opts GapOptions, v jsonx.Value) string {
	id, _ := opts.Args.Get("--id")
	switch opts.Sub {
	case "init-research":
		return "initialized: " + boardDisplay(v, "ledger_path", "")
	case "add-question":
		v2, _ := v.Get("recorded_question")
		return "recorded question " + boardDisplay(v2, "id", "") + " (" + strconv.FormatInt(boardRenderScore(v, "total_questions"), 10) + " total)"
	case "update-question":
		q, _ := v.Get("updated_question")
		return "updated question " + boardDisplay(q, "id", "") + " -> " + boardDisplay(q, "status", "") + " (" + boardDisplay(q, "priority", "") + ")"
	case "record-claim":
		out := "recorded claim " + id + " (" + strconv.FormatInt(boardRenderScore(v, "total_claims"), 10) + " total)"
		data, _ := v.Get("support")
		v3, _ := data.Get("score")
		if found := v3.AsFloat(); found != nil {
			out += ("\n  local lexical support: " + gapSupportFixed(*found))
		}
		v4, _ := v.Get("duplicate_warning")
		if found2 := v4.AsString(); found2 != nil {
			h.Stdio.Eprintln("  warning: " + *found2)
		}
		return out
	case "curate-claim":
		c, _ := v.Get("curated_claim")
		return "curated claim " + boardDisplay(c, "id", "") + " -> " + boardDisplay(c, "curation_status", "")
	case "record-contradiction":
		x, _ := v.Get("recorded_contradiction")
		return "recorded contradiction " + boardDisplay(x, "id", "") + " [" + boardDisplay(x, "status", "") + "] (" + strconv.FormatInt(boardRenderScore(v, "total_contradictions"), 10) + " total)"
	case "record-gap":
		return "recorded gap " + id + " (" + strconv.FormatInt(boardRenderScore(v, "total_gaps"), 10) + " total)"
	case "check-citations":
		var state string
		v5, _ := v.Get("ok")
		if rt.Or(v5.AsBool(), false) {
			state = "OK"
		} else {
			state = "CITATION_DRIFT"
		}
		v6, _ := v.Get("inline_refs")
		count := v6.Len()
		v7, _ := v.Get("uncited_canonical")
		uncited := v7.Len()
		v9 := strconv.FormatInt(boardRenderScore(v, "canonical_count"), 10)
		v10 := strconv.Itoa(count)
		v8, _ := v.Get("invalid_inline")
		v12 := v8.Encode()
		v11, _ := v.Get("unmatched_refs")
		return "check-citations [" + state + "]: canonical=" + v9 + ", inline=" + v10 + ", invalid_inline=" + v12 + ", unmatched_refs=" + v11.Encode() + ", uncited=" + strconv.Itoa(uncited)
	case "verify-research":
		out2 := "research-verify [" + boardDisplay(v, "status", "NEEDS_WORK") + "]: claims=" + strconv.FormatInt(boardRenderScore(v, "claims_count"), 10) + ", gaps=" + strconv.FormatInt(boardRenderScore(v, "gaps_count"), 10)
		out2 += gapSummaryLines(v, "violations", "VIOLATION")
		out2 += gapSummaryLines(v, "warnings", "WARNING")
		v13, _ := v.Get("rendered_path")
		if found := v13.AsString(); found != nil {
			out2 += ("\n  rendered: " + *found)
		}
		return out2
	default:
		var state2 string
		v14, _ := v.Get("ready")
		if rt.Or(v14.AsBool(), false) {
			state2 = "READY"
		} else {
			state2 = "NOT_READY"
		}
		q2, _ := v.Get("questions")
		c2, _ := v.Get("claims")
		x2, _ := v.Get("contradictions")
		return "research-status [" + state2 + "]: questions " + strconv.FormatInt(boardRenderScore(q2, "resolved"), 10) + "/" + strconv.FormatInt(boardRenderScore(q2, "total"), 10) + " resolved, claims=" + strconv.FormatInt(boardRenderScore(c2, "total"), 10) + ", open contradictions=" + strconv.FormatInt(boardRenderScore(x2, "open"), 10) + gapSummaryLines(v, "blockers", "BLOCKER")
	}
}

func gapCLI(h *Host, argv []string, research bool) (byte, error) {
	sub, _ := rt.At(argv, 0)
	if ciIn([]string{"help", "--help", "-h"}, sub) || research && len(argv) == 0 {
		var v string
		if research {
			v = researchHelp
		} else {
			v = gapUsage
		}
		rulesPrint(h, v)
		return 0, nil
	}
	if len(argv) == 0 || strings.HasPrefix(sub, "-") {
		v, err := gapScanCLI(h, argv)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	args := slices.Clone(argv[1:len(argv)])
	if sub == "scan" {
		v2, err := gapScanCLI(h, args)
		if err != nil {
			return 0, err
		}
		return v2, nil
	}
	if !ciIn([]string{"init-research", "add-question", "update-question", "record-claim", "curate-claim", "record-contradiction", "record-gap", "verify-research", "check-citations", "status"}, sub) {
		h.Stdio.Eprintln("dmb-gate gap error: unknown subcommand `" + sub + "`\n" + gapUsage)
		return 2, nil
	}
	if slices.Contains(args, "--help") || slices.Contains(args, "-h") {
		rulesPrint(h, "Usage: dmb research "+sub+" [options]\n\n"+gapUsage)
		return 0, nil
	}
	opts, err := gapOptions(sub, args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("dmb-gate gap " + sub + " error: " + failure.Message)
		return 2, nil
	}
	v3, err := gapAction(h, opts)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("dmb-gate gap " + sub + " error: " + failure.Message)
		return 1, nil
	}
	if opts.Flags.Has("--json") {
		rulesPrint(h, prettyJSON(orderedJSON(v3)))
	} else {
		rulesPrint(h, gapSummary(h, opts, v3))
	}
	enforce := sub == "verify-research" || sub == "check-citations" && opts.Flags.Has("--strict")
	if enforce {
		v4, _ := v3.Get("ok")
		if !rt.Equal(v4.AsBool(), new(true)) {
			return 1, nil
		}
	}
	return 0, nil
}
