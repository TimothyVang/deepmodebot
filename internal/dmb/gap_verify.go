package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type LedgerAssessment struct {
	Violations    []string
	Warnings      []string
	Supports      rt.Map[string, ClaimSupport]
	ScopeEntities []string
	Uncovered     []string
}

func gapIsResearchLedgerReceipt(h *Host, receipt string, kind, root string) bool {
	if kind != "local-file" {
		return false
	}
	path, _, _ := gapSplitReceiptPathAndSpan(rt.Trim(receipt))
	v, _ := inside(h, nativeJoin(root, path), nativeJoin(root, ".scratch/research"))
	return v
}

func gapSupportFixed(score float64) string {
	scaled := int(math.Round(score * 10000.0))
	tail := strconv.Itoa(10000 + scaled%10000)
	return strconv.Itoa(scaled/10000) + "." + tail[1:len(tail)]
}

func gapSupportResult(c ResearchClaim, support ClaimSupport, window int, strict bool, minimum *float64, result *LedgerAssessment) {
	detail := gapSupportFixed(support.Score) + " (matched " + strconv.Itoa(support.MatchedTerms) + "/" + strconv.Itoa(support.TotalTerms) + " terms) against `" + c.PrimaryReceipt + "`"
	prefixValue := "claim " + c.ID + ":"
	gateable := window >= gapSupportMinWindowChars || support.MatchedTerms == 0
	if support.Score < gapSurvivedSupportFloor {
		if strict && c.DisconfirmationResult == "survived" && gateable {
			result.Violations = append(result.Violations, prefixValue+" survived local claim has lexical support "+detail+" below the "+rt.ShowFloat(gapSurvivedSupportFloor)+" floor; cite the exact span or qualify the claim")
		} else {
			var reason string
			if gateable {
				reason = ""
			} else {
				reason = " (receipt window " + strconv.Itoa(window) + " chars < " + strconv.Itoa(gapSupportMinWindowChars) + "; too short to gate)"
			}
			result.Warnings = append(result.Warnings, prefixValue+" weak lexical support "+detail+reason)
		}
	} else if support.Score < gapMediumSupportFloor {
		result.Warnings = append(result.Warnings, prefixValue+" low-medium lexical support "+detail)
	}
	if minimum != nil && support.Score < *minimum {
		result.Violations = append(result.Violations, prefixValue+" lexical support "+detail+" below --min-support "+rewardMetricText(*minimum))
	}
	result.Supports.Insert(c.ID, support)
}

func gapClaimChecks(h *Host, c ResearchClaim, questions rt.Set[string], root string, strict bool, minimum *float64, result *LedgerAssessment) (bool, bool) {
	prefixValue := "claim " + c.ID + ":"
	tier := c.EvidenceTier
	if !slices.Contains(gapEvidenceTiers(), tier) {
		result.Violations = append(result.Violations, prefixValue+" invalid evidence_tier "+simDebug(tier))
	}
	kind, err := gapVerifyLocalOrExternalReceipt(h, c.PrimaryReceipt, root)
	if err != nil {
		switch failure := err.(type) {
		case UsageError:
			result.Violations = append(result.Violations, prefixValue+" "+failure.Message)
			kind = ""
		}
	}
	probe := rt.Trim(c.DisconfirmationProbe)
	if len(probe) < 15 || gapTrivialProbe(probe) {
		result.Violations = append(result.Violations, prefixValue+" missing substantive disconfirmation_probe")
	}
	gapCheckDisconfirmation(c, result, prefixValue, tier)
	if !slices.Contains(gapCurationStates(), c.CurationStatus) {
		result.Violations = append(result.Violations, prefixValue+" invalid curation_status "+simDebug(c.CurationStatus))
	}
	if !gapActive(c) {
		return false, false
	}
	if !(kind == "") {
		if gapIsResearchLedgerReceipt(h, c.PrimaryReceipt, kind, root) {
			part, _, _ := gapSplitReceiptPathAndSpan(rt.Trim(c.PrimaryReceipt))
			result.Violations = append(result.Violations, prefixValue+" receipt cannot self-cite inside .scratch/research ("+part+")")
		}
		if found := gapLocalClaimSupport(h, c, kind, root); found != nil {
			support, window := (*found).A, (*found).B
			gapSupportResult(c, support, window, strict, minimum, result)
		}
	}
	if strict && c.DisconfirmationResult == "survived" && rt.Equal(c.SpecificToReference, new(false)) {
		result.Violations = append(result.Violations, prefixValue+" counterfactual check marks this survived claim as not specific to its reference; qualify it or cite a source-specific receipt")
	}
	lower := rt.AsciiLower(c.Claim + " " + c.Caveat)
	for _, phrase := range gapMetaFillerPhrases() {
		if !strings.Contains(lower, phrase) {
			continue
		}
		result.Warnings = append(result.Warnings, prefixValue+" meta-filler phrase "+simDebug(phrase)+"; state the finding about the source itself")
		break

	}
	if !(c.QuestionID == "") && !questions.Has(c.QuestionID) {
		result.Warnings = append(result.Warnings, prefixValue+" question_id "+simDebug(c.QuestionID)+" is not in the question bank")
	}
	adversarial := gapAdversarialSignal(probe) || c.DisconfirmationResult == "qualified" || c.DisconfirmationResult == "refuted"
	corroborated := tier == "code-verified" || tier == "peer-reviewed" || tier == "spec-rfc" || tier == "measured"
	return adversarial, corroborated
}

func gapCheckDisconfirmation(c ResearchClaim, result *LedgerAssessment, prefixValue, tier string) {
	if !slices.Contains(gapDisconfirmResults(), c.DisconfirmationResult) {
		result.Violations = append(result.Violations, prefixValue+" invalid disconfirmation_result "+simDebug(c.DisconfirmationResult))
	}
	if c.DisconfirmationResult == "qualified" && rt.Trim(c.Caveat) == "" {
		result.Violations = append(result.Violations, prefixValue+" qualified claim requires a non-empty caveat")
	}
	if (tier == "preprint" || tier == "docs-only" || tier == "unverified") && gapUniversalClaim(c.Claim) {
		result.Violations = append(result.Violations, prefixValue+" universal guarantee language is forbidden on `"+tier+"` evidence")
	}
}

func gapClaimsCheck(h *Host, ledger ResearchLedger, root string, strict bool, minimum *float64, result *LedgerAssessment) {
	if len(ledger.Claims) == 0 {
		result.Violations = append(result.Violations, "zero claims recorded; record at least one primary-sourced claim")
		return
	}
	var questions rt.Set[string]
	for _, q := range ledger.Questions {
		questions.Insert(q.ID)
	}
	active := false
	adversarial := false
	corroborated := false
	for _, c := range ledger.Claims {
		if gapActive(c) {
			active = true
		}
		adv, strong := gapClaimChecks(h, c, questions, root, strict, minimum, result)
		adversarial = adversarial || adv
		corroborated = corroborated || strong
	}
	if strict && !active {
		result.Violations = append(result.Violations, "zero active claims recorded; at least one non-discarded, non-refuted claim is required")
	}
	if !adversarial {
		result.Violations = append(result.Violations, "no adversarial disconfirmation signal found across probes (check issues, source code, changelogs, CVEs, retractions, replication, or runtime repro)")
	}
	if strict && !corroborated {
		result.Violations = append(result.Violations, "strict mode requires at least one claim corroborated at `code-verified`, `peer-reviewed`, `spec-rfc`, or `measured` tier (never 100% docs-only/preprint)")
	}
}

func gapMatrixCheck(h *Host, ledger ResearchLedger, root string, required bool, problems *[]string) {
	if (required || ledger.HasCodeFiles) && len(ledger.Gaps) == 0 {
		*problems = append(*problems, "missing Differential Gap Matrix entries (`record-gap`); map external SOTA/spec against target repo state")
	}
	for _, g := range ledger.Gaps {
		if !slices.Contains(gapRepoStates(), g.RepoState) {
			*problems = append(*problems, "gap "+g.ID+": invalid repo_state "+simDebug(g.RepoState))
		}
		if !slices.Contains(gapPriorities(), g.Priority) {
			*problems = append(*problems, "gap "+g.ID+": invalid priority "+simDebug(g.Priority))
		}
		for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "source_ref", B: g.SourceRef}, rt.Tuple2[string, string]{A: "repo_evidence", B: g.RepoEvidence}} {
			if _, err := gapVerifyLocalOrExternalReceipt(h, item.B, root); err != nil {
				switch failure := err.(type) {
				case UsageError:
					*problems = append(*problems, "gap "+g.ID+": "+item.A+" "+failure.Message)
				}
			}
		}
		if rt.Trim(g.Leverage) == "" {
			*problems = append(*problems, "gap "+g.ID+": missing actionable leverage description")
		}
	}
}

func gapQuestionCheck(ledger ResearchLedger, strict bool, problems *[]string) {
	var high []string
	resolved := false
	for _, q := range ledger.Questions {
		if !slices.Contains(gapQuestionStates(), q.Status) {
			*problems = append(*problems, "question "+q.ID+": invalid status "+simDebug(q.Status))
		}
		if !slices.Contains(gapQuestionPriorities(), q.Priority) {
			*problems = append(*problems, "question "+q.ID+": invalid priority "+simDebug(q.Priority))
		}
		if q.Priority == "high" && gapOpen(q) {
			high = append(high, q.ID)
		}
		if q.Status == "resolved" {
			resolved = true
		}
	}
	if !strict || len(ledger.Questions) == 0 {
		return
	}
	if !(len(high) == 0) {
		*problems = append(*problems, "question coverage floor: high-priority question(s) still open: "+strings.Join(high, ", "))
	}
	if !resolved {
		*problems = append(*problems, "question coverage floor: zero resolved questions in the question bank")
	}
}

func gapContradictionCheck(ledger ResearchLedger, strict bool, problems *[]string) {
	var known rt.Set[string]
	for _, c := range ledger.Claims {
		known.Insert(c.ID)
	}
	for _, x := range ledger.Contradictions {
		if !slices.Contains(gapContradictionStates(), x.Status) {
			*problems = append(*problems, "contradiction "+x.ID+": invalid status "+simDebug(x.Status))
		}
		for _, id := range []string{x.ClaimA, x.ClaimB} {
			if !known.Has(id) {
				*problems = append(*problems, "contradiction "+x.ID+": references unknown claim "+simDebug(id))
			}
		}
		if x.Status == "resolved" && rt.Trim(x.Resolution) == "" {
			*problems = append(*problems, "contradiction "+x.ID+": resolved without a resolution")
		}
		if strict && x.Status == "open" {
			*problems = append(*problems, "contradiction "+x.ID+" between "+x.ClaimA+" and "+x.ClaimB+" is still open: "+x.Summary)
		}
	}
}

func gapAssess(h *Host, ledger ResearchLedger, root string, strict, required bool, minimum *float64) LedgerAssessment {
	result := LedgerAssessment{Supports: rt.Map[string, ClaimSupport]{}}
	gapClaimsCheck(h, ledger, root, strict, minimum, &result)
	gapMatrixCheck(h, ledger, root, required, &result.Violations)
	gapQuestionCheck(ledger, strict, &result.Violations)
	gapContradictionCheck(ledger, strict, &result.Violations)
	result.ScopeEntities = gapLedgerScopeEntities(ledger)
	result.Uncovered = gapUncoveredScopeEntities(ledger, result.ScopeEntities)
	if !(len(result.Uncovered) == 0) {
		result.Warnings = append(result.Warnings, "uncovered scope entities (no active claim or gap mentions them): "+strings.Join(result.Uncovered, ", "))
	}
	return result
}

func gapAssessmentValue(raw string) (jsonx.Value, error) {
	v, err := jsonx.Parse(raw)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "invalid research assessment JSON"}
	}
	return v, nil
}

func gapReportPath(h *Host, root string, ledgerPathValue, out string) (string, error) {
	var requested string
	if out == "" {
		v, err := rt.ParentPathIn(rt.HostFlavor(), ledgerPathValue)
		if err != nil {
			v = root
		}
		requested = nativeJoin(v, "report.md")
	} else if rt.IsAbsolute(out) {
		requested = out
	} else {
		requested = nativeJoin(root, out)
	}
	path, err := realPath(h, requested)
	if err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: gateMapError(failure.Kind)}
	}
	v, _ := inside(h, path, root)
	if !v {
		return "", UsageError{Message: "render output path " + path + " escapes root " + root}
	}
	return path, nil
}

type GapVerification struct {
	OK                     bool        `json:"ok,required"`
	Status                 string      `json:"status,required"`
	ClaimsCount            int         `json:"claims_count,required"`
	GapsCount              int         `json:"gaps_count,required"`
	Violations             []string    `json:"violations,required"`
	Warnings               []string    `json:"warnings,required"`
	ClaimSupport           jsonx.Value `json:"claim_support,required"`
	ScopeEntities          []string    `json:"scope_entities,required"`
	UncoveredScopeEntities []string    `json:"uncovered_scope_entities,required"`
	RenderedPath           *string     `json:"rendered_path"`
	Markdown               *string     `json:"markdown"`
}

func gapVerify(h *Host, target LedgerTarget, strict, requireGapMatrix bool, renderOut *string, minSupport *float64) (jsonx.Value, error) {
	path, ledger, err := gapLoad(h, target)
	if err != nil {
		return jsonx.Value{}, err
	}
	root, err := gapSafeRoot(h, ledger)
	if err != nil {
		return jsonx.Value{}, err
	}
	assessment := gapAssess(h, ledger, root, strict, requireGapMatrix, minSupport)
	ok := len(assessment.Violations) == 0
	var status string
	if ok {
		status = "PASS"
	} else {
		status = "NEEDS_WORK"
	}
	var renderedPath *string
	var markdown *string
	if ok && renderOut != nil {
		resolved, err := gapReportPath(h, root, path, rt.Or(renderOut, ""))
		if err != nil {
			return jsonx.Value{}, err
		}
		dir, err := rt.ParentPathIn(rt.HostFlavor(), resolved)
		if err != nil {
			dir = root
		}
		if err := h.Fs.MakeDirAll(dir); err != nil {
			failure := err.(sys.IoError)
			return jsonx.Value{}, UsageError{Message: gateMapError(failure.Kind)}
		}
		for i := range len(ledger.Claims) {
			support, ok2 := assessment.Supports.Get(ledger.Claims[i].ID)
			if !ok2 {
				continue
			}
			ledger.Claims[i].Support = new(support)
		}
		md := gapRenderResearchMarkdown(ledger)
		if err := gapWrite(h, resolved, md); err != nil {
			return jsonx.Value{}, err
		}
		renderedPath = new(resolved)
		markdown = new(md)
	}
	keys := slices.Clone(assessment.Supports.Keys())
	rt.Sort(keys)
	var values []string
	for _, key := range keys {
		support, ok2 := assessment.Supports.Get(key)
		if !ok2 {
			return jsonx.Value{}, UsageError{Message: "missing claim support for " + key}
		}
		values = append(values, jsonx.Encode(key)+":"+jsonx.Encode(support))
	}
	detail, err := gapAssessmentValue(`{"status":"` + status + `","strict":` + strconv.FormatBool(strict) + ",\"violations\":" + strconv.Itoa(len(assessment.Violations)) + ",\"warnings\":" + strconv.Itoa(len(assessment.Warnings)) + "}")
	if err != nil {
		return jsonx.Value{}, err
	}
	gapAppendResearchAudit(h, path, ledger, "verify-research", ledger.Slug, detail)
	v2 := len(ledger.Claims)
	v3 := len(ledger.Gaps)
	v, err := gapAssessmentValue("{" + strings.Join(values, ",") + "}")
	if err != nil {
		return jsonx.Value{}, err
	}
	v4, err := gapAssessmentValue(jsonx.Encode(GapVerification{
		OK:                     ok,
		Status:                 status,
		ClaimsCount:            v2,
		GapsCount:              v3,
		Violations:             assessment.Violations,
		Warnings:               assessment.Warnings,
		ClaimSupport:           v,
		ScopeEntities:          assessment.ScopeEntities,
		UncoveredScopeEntities: assessment.Uncovered,
		RenderedPath:           renderedPath,
		Markdown:               markdown,
	}))
	if err != nil {
		return jsonx.Value{}, err
	}
	return v4, nil
}

type GapNextQuestion struct {
	ID       string `json:"id,required"`
	Question string `json:"question,required"`
	Priority string `json:"priority,required"`
	Status   string `json:"status,required"`
}

type GapQuestionStatus struct {
	Total           int              `json:"total,required"`
	Resolved        int              `json:"resolved"`
	Pending         int              `json:"pending"`
	InProgress      int              `json:"in_progress"`
	Failed          int              `json:"failed"`
	Discarded       int              `json:"discarded"`
	HighOpen        int              `json:"high_open"`
	ClosedRatio     float64          `json:"closed_ratio"`
	CoverageFloorOK bool             `json:"coverage_floor_ok"`
	NextQuestion    *GapNextQuestion `json:"next_question"`
}

func gapQuestionStatus(questions []ResearchQuestion) GapQuestionStatus {
	result := GapQuestionStatus{Total: len(questions)}
	best := math.MaxInt
	priorities := gapQuestionPriorities()
	for _, q := range questions {
		switch q.Status {
		case "resolved":
			result.Resolved++
		case "pending":
			result.Pending++
		case "in_progress":
			result.InProgress++
		case "failed":
			result.Failed++
		case "discarded":
			result.Discarded++
		default:
		}
		if !gapOpen(q) {
			continue
		}
		if q.Priority == "high" {
			result.HighOpen++
		}
		rank := len(priorities)
		for i := range len(priorities) {
			if priorities[i] == q.Priority {
				rank = i
				break
			}
		}
		if rank < best {
			best = rank
			result.NextQuestion = new(GapNextQuestion{ID: q.ID, Question: q.Question, Priority: q.Priority, Status: q.Status})
		}
	}
	if result.Total > 0 {
		result.ClosedRatio = gapRound4(float64(result.Resolved+result.Discarded) / float64(result.Total))
	}
	result.CoverageFloorOK = result.Total == 0 || result.HighOpen == 0 && result.Resolved > 0
	return result
}

func gapClaimCounts(claims []ResearchClaim, field string) jsonx.Value {
	var counts rt.Map[string, int]
	for _, c := range claims {
		var name string
		switch field {
		case "tier":
			name = c.EvidenceTier
		case "disconfirmation":
			name = c.DisconfirmationResult
		default:
			name = c.CurationStatus
		}
		n, _ := counts.Get(name)
		counts.Insert(name, n+1)
	}
	keys := slices.Clone(counts.Keys())
	rt.Sort(keys)
	var values []string
	for _, key := range keys {
		count, _ := counts.Get(key)
		values = append(values, jsonx.Encode(key)+":"+strconv.Itoa(count))
	}
	v, err := jsonx.Parse("{" + strings.Join(values, ",") + "}")
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

type GapClaimStatus struct {
	Total             int         `json:"total,required"`
	ByTier            jsonx.Value `json:"by_tier,required"`
	ByDisconfirmation jsonx.Value `json:"by_disconfirmation,required"`
	ByCuration        jsonx.Value `json:"by_curation,required"`
	LocalSupportAvg   *float64    `json:"local_support_avg"`
}

type GapContradictionStatus struct {
	Open     int `json:"open"`
	Resolved int `json:"resolved"`
}

type GapPriorityCounts struct {
	P0 int `json:"P0"`
	P1 int `json:"P1"`
	P2 int `json:"P2"`
}

type GapResearchStatus struct {
	OK                     bool                   `json:"ok"`
	Slug                   string                 `json:"slug,required"`
	Question               string                 `json:"question,required"`
	Questions              GapQuestionStatus      `json:"questions,required"`
	Claims                 GapClaimStatus         `json:"claims,required"`
	Contradictions         GapContradictionStatus `json:"contradictions,required"`
	Gaps                   GapPriorityCounts      `json:"gaps,required"`
	ScopeEntities          []string               `json:"scope_entities,required"`
	UncoveredScopeEntities []string               `json:"uncovered_scope_entities,required"`
	Warnings               []string               `json:"warnings,required"`
	Ready                  bool                   `json:"ready,required"`
	Blockers               []string               `json:"blockers,required"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *GapResearchStatus) SetDefaults() {
	v.OK = true
}

func gapStatusSummary(ledger ResearchLedger, assessment LedgerAssessment) GapResearchStatus {
	claims := GapClaimStatus{
		Total:             len(ledger.Claims),
		ByTier:            gapClaimCounts(ledger.Claims, "tier"),
		ByDisconfirmation: gapClaimCounts(ledger.Claims, "disconfirmation"),
		ByCuration:        gapClaimCounts(ledger.Claims, "curation"),
	}
	keys := slices.Clone(assessment.Supports.Keys())
	if !(len(keys) == 0) {
		rt.Sort(keys)
		var total float64
		for _, key := range keys {
			found := assessment.Supports.Lookup(key)
			if found == nil {
				continue
			}
			support := *found
			total += support.Score
		}
		claims.LocalSupportAvg = new(gapRound4(total / float64(len(keys))))
	}
	contradictions := GapContradictionStatus{}
	for _, x := range ledger.Contradictions {
		if x.Status == "open" {
			contradictions.Open++
		} else {
			contradictions.Resolved++
		}
	}
	gaps := GapPriorityCounts{}
	for _, g := range ledger.Gaps {
		switch g.Priority {
		case "P0":
			gaps.P0++
		case "P1":
			gaps.P1++
		case "P2":
			gaps.P2++
		default:
		}
	}
	blockers := slices.Clone(assessment.Violations)
	if !(len(assessment.Uncovered) == 0) {
		blockers = append(blockers, "uncovered scope entities: "+strings.Join(assessment.Uncovered, ", "))
	}
	return GapResearchStatus{
		Slug:                   ledger.Slug,
		Question:               ledger.Question,
		Questions:              gapQuestionStatus(ledger.Questions),
		Claims:                 claims,
		Contradictions:         contradictions,
		Gaps:                   gaps,
		ScopeEntities:          slices.Clone(assessment.ScopeEntities),
		UncoveredScopeEntities: slices.Clone(assessment.Uncovered),
		Warnings:               slices.Clone(assessment.Warnings),
		Ready:                  len(blockers) == 0,
		Blockers:               blockers,
		OK:                     true,
	}
}

func gapResearchStatus(h *Host, target LedgerTarget) (jsonx.Value, error) {
	_, ledger, err := gapLoad(h, target)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := gapSafeRoot(h, ledger)
	if err != nil {
		return jsonx.Value{}, err
	}
	assessment := gapAssess(h, ledger, v, true, false, nil)
	v2, err := gapAssessmentValue(jsonx.Encode(gapStatusSummary(ledger, assessment)))
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}
