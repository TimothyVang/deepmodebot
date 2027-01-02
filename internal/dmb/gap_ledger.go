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

func gapNormalizeCsv(raw string) []string {
	var seen rt.Set[string]
	var result []string
	for _, token := range rt.Split(raw, ",") {
		word := rt.Trim(token)
		if !(word == "") && seen.Insert(httpCatalogLower(word)) {
			result = append(result, word)
		}
	}
	return result
}

func gapAuditLogPath(path, slug string) string {
	flavor := rt.HostFlavor()
	parent, err := rt.ParentPathIn(flavor, path)
	if err != nil {
		parent = "."
	}
	v, _ := rt.FileNameIn(flavor, path)
	if v == "ledger.json" || !gapSlug(slug) {
		return nativeJoin(parent, "audit.jsonl")
	}
	return nativeJoin(nativeJoin(parent, slug), "audit.jsonl")
}

func gapAppendLine(h *Host, path, line string) error {
	if result := rt.Try(rt.ParentPathIn(rt.HostFlavor(), path)); result.Err == nil {
		if err := h.Fs.MakeDirAll(result.Value); err != nil {
			return err
		}
	}
	fd, err := h.Fs.Open(path, sys.OpenAppend)
	if err != nil {
		return err
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	if err := h.Fs.WriteAll(fd, []byte(line+"\n")); err != nil {
		return err
	}
	return nil
}

// The ledger is committed first. A failed audit append warns without losing
// a successful edit or asking the caller to repeat an insertion.
func gapAppendResearchAudit(h *Host, path string, ledger ResearchLedger, event, id string, detail jsonx.Value) {
	slug := ledger.Slug
	log := gapAuditLogPath(path, slug)
	line := "{\"ts\":" + jsonx.Encode(cqIso(h)) + ",\"slug\":" + jsonx.Encode(slug) + ",\"event\":" + jsonx.Encode(event) + ",\"id\":" + jsonx.Encode(id) + ",\"detail\":" + detail.Encode() + "}"
	if err := gapAppendLine(h, log, line); err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			h.Stdio.Eprintln("dmb-gate gap warning: cannot append audit log " + log + ": " + gateMapError(failure.Kind))
		}
	}
}

func gapResolve(h *Host, path string) (string, error) {
	var v string
	if path == "" {
		v = "."
	} else {
		v = path
	}
	v2, err := realPath(h, v)
	if err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: "cannot resolve " + path + ": " + gateMapError(failure.Kind)}
	}
	return v2, nil
}

func gapValidateSlug(slug string) error {
	if !gapSlug(slug) {
		return UsageError{Message: "invalid kebab-case slug: " + jsonx.Encode(slug)}
	}
	return nil
}

func gapResolveLedgerFile(h *Host, target LedgerTarget) (string, error) {
	dir := ""
	missing := ""
	if !(target.Dir == "") {
		v, err := gapResolve(h, target.Dir)
		if err != nil {
			return "", err
		}
		dir = v
		if fileExists(h, dir) {
			return dir, nil
		}
		missing = "missing ledger.json in " + dir
	} else {
		if target.Slug == "" {
			return "", UsageError{Message: "either --dir <ledger-dir> or --slug <slug> is required"}
		}
		if err := gapValidateSlug(target.Slug); err != nil {
			return "", err
		}
		v, err := gapResolve(h, target.Root)
		if err != nil {
			return "", err
		}
		base := nativeJoin(v, ".scratch/research")
		dir = nativeJoin(base, target.Slug)
		missing = "missing research ledger for slug `" + target.Slug + "` under " + base
	}
	nested := nativeJoin(dir, "ledger.json")
	if fileExists(h, nested) {
		return nested, nil
	}
	if fileExists(h, dir+".json") {
		return dir + ".json", nil
	}
	return "", UsageError{Message: missing}
}

func gapSafeRoot(h *Host, ledger ResearchLedger) (string, error) {
	v, err := gapResolve(h, ledger.Root)
	if err != nil {
		return "", err
	}
	return v, nil
}

func gapLoad(h *Host, target LedgerTarget) (string, ResearchLedger, error) {
	path, err := gapResolveLedgerFile(h, target)
	if err != nil {
		return "", ResearchLedger{}, err
	}
	raw, err := h.Fs.ReadText(path)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			return "", ResearchLedger{}, UsageError{Message: "cannot read " + path + ": " + gateMapError(failure.Kind)}
		default:
			return "", ResearchLedger{}, UsageError{Message: "cannot read " + path + ": stream did not contain valid UTF-8"}
		}
	}
	ledger, err := gapDecode(raw)
	if err != nil {
		failure := err.(UsageError)
		return "", ResearchLedger{}, UsageError{Message: "invalid ledger JSON in " + path + ": " + failure.Message}
	}
	root, err := gapSafeRoot(h, ledger)
	if err != nil {
		return "", ResearchLedger{}, err
	}
	v, _ := inside(h, path, root)
	if !v {
		return "", ResearchLedger{}, UsageError{Message: "ledger path " + path + " escapes recorded root " + root}
	}
	return path, ledger, nil
}

func gapWrite(h *Host, path, text string) error {
	if err := h.Fs.WriteAtomic(path, []byte(text)); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	return nil
}

func gapCommit(h *Host, path string, ledger ResearchLedger, event string, id, detail string) error {
	body := gapEncode(ledger)
	var v string
	if strings.HasSuffix(body, "\n") {
		v = body
	} else {
		v = body + "\n"
	}
	if err := gapWrite(h, path, v); err != nil {
		return err
	}
	v2, err := jsonx.Parse(detail)
	if err != nil {
		v2 = jsonx.Value{}
	}
	gapAppendResearchAudit(h, path, ledger, event, id, v2)
	return nil
}

func gapInit(h *Host, root string, slug, question string, sources, scope []string, force bool) (jsonx.Value, error) {
	safe, err := gapResolve(h, root)
	if err != nil {
		return jsonx.Value{}, err
	}
	if !wsIsDir(h, safe) {
		return jsonx.Value{}, UsageError{Message: "root directory does not exist: " + safe}
	}
	if err := gapValidateSlug(slug); err != nil {
		return jsonx.Value{}, err
	}
	q := rt.Trim(question)
	if q == "" {
		return jsonx.Value{}, UsageError{Message: "research question cannot be empty"}
	}
	dir := nativeJoin(safe, ".scratch/research/"+slug)
	v, _ := inside(h, dir, safe)
	if !v {
		return jsonx.Value{}, UsageError{Message: "research dir escapes root: " + dir}
	}
	path := nativeJoin(dir, "ledger.json")
	if !force {
		v2, _ := h.Fs.Exists(path)
		if v2 {
			return jsonx.Value{}, UsageError{Message: "research ledger already exists at " + path + " (pass --force to overwrite)"}
		}
	}
	if err := h.Fs.MakeDirAll(dir); err != nil {
		failure := err.(sys.IoError)
		return jsonx.Value{}, UsageError{Message: gateMapError(failure.Kind)}
	}
	ignore := nativeJoin(safe, ".scratch/.gitignore")
	v3, _ := h.Fs.Exists(ignore)
	if !v3 {
		_ = h.Fs.WriteAtomic(ignore, []byte("*\n"))
	}
	checked, findings := gapScan(h, safe)
	p0, p1, p2 := gapCounts(findings)
	counts := "{\"P0\":" + strconv.Itoa(p0) + ",\"P1\":" + strconv.Itoa(p1) + ",\"P2\":" + strconv.Itoa(p2) + "}"
	top := slices.Clone(findings[0:min(10, len(findings))])
	baseline := "{\"files_checked\":" + strconv.Itoa(checked) + ",\"counts\":" + counts + ",\"top_findings\":" + jsonx.Encode(top) + "}"
	entities := gapNormalizeCsv(strings.Join(scope, ","))
	if len(entities) == 0 {
		entities = gapExtractScopeEntities(q)
	}
	var cleaned []string
	for _, source := range sources {
		if !(rt.Trim(source) == "") {
			cleaned = append(cleaned, rt.Trim(source))
		}
	}
	v5 := rt.Split(cqIso(h), "T")[0]
	v6 := gapHasCodeFiles(h, safe)
	v4, err := jsonx.Parse(baseline)
	if err != nil {
		v4 = jsonx.Value{}
	}
	ledger := ResearchLedger{
		SchemaVersion:   2,
		Slug:            slug,
		Root:            safe,
		Question:        q,
		AsOf:            v5,
		Sources:         cleaned,
		HasCodeFiles:    v6,
		RepoGapBaseline: v4,
		ScopeEntities:   slices.Clone(entities),
	}
	scopeJSON := jsonx.Encode(entities)
	if err := gapCommit(h, path, ledger, "init-research", slug, "{\"question\":"+jsonx.Encode(q)+",\"scope_entities\":"+scopeJSON+"}"); err != nil {
		return jsonx.Value{}, err
	}
	v7, err := jsonx.Parse(`{"ok":true,"slug":` + jsonx.Encode(slug) + ",\"dir\":" + jsonx.Encode(dir) + ",\"ledger_path\":" + jsonx.Encode(path) + ",\"repo_gap_counts\":" + counts + ",\"scope_entities\":" + scopeJSON + "}")
	if err != nil {
		v7 = jsonx.Value{}
	}
	return v7, nil
}

func gapRequireChoice(key, value string, choices []string) error {
	if !slices.Contains(choices, value) {
		var allowed []string
		for _, name := range choices {
			allowed = append(allowed, jsonx.Encode(name))
		}
		return UsageError{Message: "invalid --" + key + " " + jsonx.Encode(value) + " (expected one of [" + strings.Join(allowed, ", ") + "])"}
	}
	return nil
}

func gapValidateClaimInputs(input ClaimInput, curation string) (string, error) {
	if err := gapRequireChoice("evidence-tier", input.EvidenceTier, gapEvidenceTiers()); err != nil {
		return "", err
	}
	if err := gapRequireChoice("disconfirmation-result", input.DisconfirmationResult, gapDisconfirmResults()); err != nil {
		return "", err
	}
	if !(curation == "") {
		if err := gapRequireChoice("curation", curation, gapCurationStates()); err != nil {
			return "", err
		}
	}
	id := rt.Trim(input.ID)
	if id == "" || rt.Trim(input.Claim) == "" {
		return "", UsageError{Message: "record-claim requires non-empty --id and --claim"}
	}
	probe := rt.Trim(input.DisconfirmationProbe)
	if len(probe) < 15 || gapTrivialProbe(probe) {
		return "", UsageError{Message: "disconfirmation_probe for " + id + " is too shallow; record the exact issue/code/repro/limit probe run"}
	}
	if !(rt.Trim(input.Caveat) == "") {
		return rt.Trim(input.Caveat), nil
	}
	switch input.EvidenceTier {
	case "docs-only":
		return "docs-claimed only; not yet corroborated against source code or runtime probe", nil
	case "preprint":
		return "preprint only; not yet peer-reviewed or independently replicated", nil
	default:
		return "", nil
	}
}

func gapMergePrevious(entry *ResearchClaim, prev ResearchClaim) {
	if entry.QuestionID == "" {
		entry.QuestionID = prev.QuestionID
	}
	if entry.CurationStatus == "" {
		entry.CurationStatus = prev.CurationStatus
	}
	if len(entry.Tags) == 0 {
		entry.Tags = slices.Clone(prev.Tags)
	}
	if entry.CounterfactualCheck == "" {
		entry.CounterfactualCheck = prev.CounterfactualCheck
	}
	if entry.SpecificToReference == nil {
		entry.SpecificToReference = prev.SpecificToReference
	}
}

func gapSimilarity(score float64) string {
	scaled := int(math.Round(gapRound4(score) * 100.0))
	return strconv.Itoa(scaled/100) + "." + strconv.Itoa(scaled/10%10) + strconv.Itoa(scaled%10)
}

func gapDuplicateClaimWarning(ledger ResearchLedger, entry ResearchClaim) *string {
	words := gapWordSet(entry.Claim)
	best := gapClaimDupJaccard
	var warning *string
	for _, other := range ledger.Claims {
		if other.ID == entry.ID {
			continue
		}
		score := gapJaccard(words, gapWordSet(other.Claim))
		if score >= best {
			best = score
			warning = new("claim " + entry.ID + " near-duplicates " + other.ID + " (jaccard " + gapSimilarity(score) + ")")
		}
	}
	return warning
}

func gapHasQuestion(ledger ResearchLedger, id string) bool {
	for _, q := range ledger.Questions {
		if q.ID == id {
			return true
		}
	}
	return false
}

func gapCheckedReceipt(h *Host, raw string, root, context string) (string, error) {
	v, err := gapVerifyLocalOrExternalReceipt(h, raw, root)
	if err != nil {
		failure := err.(UsageError)
		return "", UsageError{Message: "invalid " + context + ": " + failure.Message}
	}
	return v, nil
}

func gapRecordClaim(h *Host, target LedgerTarget, input ClaimInput, annotations ClaimAnnotations) (jsonx.Value, error) {
	curation := rt.Trim(annotations.CurationStatus)
	caveat, err := gapValidateClaimInputs(input, curation)
	if err != nil {
		return jsonx.Value{}, err
	}
	id := rt.Trim(input.ID)
	path, ledger, err := gapLoad(h, target)
	if err != nil {
		return jsonx.Value{}, err
	}
	root, err := gapSafeRoot(h, ledger)
	if err != nil {
		return jsonx.Value{}, err
	}
	qid := rt.Trim(annotations.QuestionID)
	if !(qid == "") && !gapHasQuestion(ledger, qid) {
		return jsonx.Value{}, UsageError{Message: "--question-id " + jsonx.Encode(qid) + " does not exist in the question bank"}
	}
	kind, err := gapCheckedReceipt(h, input.PrimaryReceipt, root, "primary receipt for "+id)
	if err != nil {
		return jsonx.Value{}, err
	}
	if gapIsResearchLedgerReceipt(h, input.PrimaryReceipt, kind, root) {
		source, _, _ := gapSplitReceiptPathAndSpan(rt.Trim(input.PrimaryReceipt))
		return jsonx.Value{}, UsageError{Message: "claim " + id + ": receipt cannot point inside .scratch/research (" + source + ")"}
	}
	entry := ResearchClaim{
		ID:                    id,
		Claim:                 rt.Trim(input.Claim),
		EvidenceTier:          input.EvidenceTier,
		PrimaryReceipt:        rt.Trim(input.PrimaryReceipt),
		ReceiptKind:           kind,
		DisconfirmationProbe:  rt.Trim(input.DisconfirmationProbe),
		DisconfirmationResult: input.DisconfirmationResult,
		Caveat:                caveat,
		QuestionID:            qid,
		CurationStatus:        curation,
		Tags:                  gapNormalizeCsv(strings.Join(annotations.Tags, ",")),
		CounterfactualCheck:   rt.Trim(annotations.CounterfactualCheck),
		SpecificToReference:   annotations.SpecificToReference,
	}
	var kept []ResearchClaim
	merged := false
	for _, claim := range ledger.Claims {
		if claim.ID != id {
			kept = append(kept, rt.Clone(claim))
		} else if !merged {
			gapMergePrevious(&entry, claim)
			merged = true
		}
	}
	if entry.CurationStatus == "" {
		entry.CurationStatus = "raw"
	}
	score := "null"
	if found := gapLocalClaimSupport(h, entry, kind, root); found != nil {
		support, _ := (*found).A, (*found).B
		score = jsonx.Encode(support.Score)
		entry.Support = new(support)
	}
	warning := gapDuplicateClaimWarning(ledger, entry)
	kept = append(kept, rt.Clone(entry))
	ledger.Claims = kept
	detail := "{\"tier\":" + jsonx.Encode(entry.EvidenceTier) + ",\"result\":" + jsonx.Encode(entry.DisconfirmationResult) + ",\"support\":" + score + "}"
	if err := gapCommit(h, path, ledger, "record-claim", id, detail); err != nil {
		return jsonx.Value{}, err
	}
	record := gapClaimJSON(entry).Encode()
	v, err := jsonx.Parse(`{"ok":true,"recorded_claim":` + record + ",\"support\":" + jsonx.Encode(entry.Support) + ",\"duplicate_warning\":" + jsonx.Encode(warning) + ",\"total_claims\":" + strconv.Itoa(len(ledger.Claims)) + "}")
	if err != nil {
		v = jsonx.Value{}
	}
	return v, nil
}

func gapRecordGap(h *Host, target LedgerTarget, input ResearchGap) (jsonx.Value, error) {
	if err := gapRequireChoice("repo-state", input.RepoState, gapRepoStates()); err != nil {
		return jsonx.Value{}, err
	}
	if err := gapRequireChoice("priority", input.Priority, gapPriorities()); err != nil {
		return jsonx.Value{}, err
	}
	id := rt.Trim(input.ID)
	if id == "" || rt.Trim(input.Capability) == "" {
		return jsonx.Value{}, UsageError{Message: "record-gap requires non-empty --id and --capability"}
	}
	path, ledger, err := gapLoad(h, target)
	if err != nil {
		return jsonx.Value{}, err
	}
	root, err := gapSafeRoot(h, ledger)
	if err != nil {
		return jsonx.Value{}, err
	}
	if _, err := gapCheckedReceipt(h, input.SourceRef, root, "source_ref for "+id); err != nil {
		return jsonx.Value{}, err
	}
	if _, err := gapCheckedReceipt(h, input.RepoEvidence, root, "repo_evidence for "+id); err != nil {
		return jsonx.Value{}, err
	}
	entry := ResearchGap{
		ID:           id,
		Capability:   rt.Trim(input.Capability),
		SourceRef:    rt.Trim(input.SourceRef),
		RepoState:    input.RepoState,
		RepoEvidence: rt.Trim(input.RepoEvidence),
		Priority:     input.Priority,
		Leverage:     rt.Trim(input.Leverage),
	}
	var kept []ResearchGap
	for _, item := range ledger.Gaps {
		if item.ID != id {
			kept = append(kept, item)
		}
	}
	kept = append(kept, entry)
	ledger.Gaps = kept
	if err := gapCommit(h, path, ledger, "record-gap", id, "{\"priority\":"+jsonx.Encode(entry.Priority)+",\"repo_state\":"+jsonx.Encode(entry.RepoState)+"}"); err != nil {
		return jsonx.Value{}, err
	}
	v, err := jsonx.Parse(`{"ok":true,"recorded_gap":` + jsonx.Encode(entry) + ",\"total_gaps\":" + strconv.Itoa(len(ledger.Gaps)) + "}")
	if err != nil {
		v = jsonx.Value{}
	}
	return v, nil
}

func gapNextID(prefixValue string, ids []string) string {
	maxID := 0
	for _, id := range ids {
		if !strings.HasPrefix(id, prefixValue) {
			continue
		}
		number, err := rt.ParseCount(id[len(prefixValue):len(id)])
		if err != nil {
			continue
		}
		if number > maxID {
			maxID = number
		}
	}
	if maxID == math.MaxInt {
		return prefixValue + "0"
	}
	return prefixValue + strconv.Itoa(maxID+1)
}

func gapNearQuestion(ledger ResearchLedger, text string) *string {
	words := gapWordSet(text)
	best := gapQuestionDupJaccard
	var warning *string
	for _, other := range ledger.Questions {
		if other.Status == "discarded" {
			continue
		}
		score := gapJaccard(words, gapWordSet(other.Question))
		if score >= best {
			best = score
			warning = new("question near-duplicates " + other.ID + " (jaccard " + gapSimilarity(score) + " >= " + rt.ShowFloat(gapQuestionDupJaccard) + "): " + jsonx.Encode(other.Question))
		}
	}
	return warning
}

func gapAddQuestion(h *Host, target LedgerTarget, input ResearchQuestion, force bool) (jsonx.Value, error) {
	id := input.ID
	priority := input.Priority
	discoveredBy := input.DiscoveredBy
	text := rt.Trim(input.Question)
	if text == "" {
		return jsonx.Value{}, UsageError{Message: "add-question requires a non-empty --question"}
	}
	var rank string
	if rt.Trim(priority) == "" {
		rank = "medium"
	} else {
		rank = rt.Trim(priority)
	}
	if err := gapRequireChoice("priority", rank, gapQuestionPriorities()); err != nil {
		return jsonx.Value{}, err
	}
	path, ledger, err := gapLoad(h, target)
	if err != nil {
		return jsonx.Value{}, err
	}
	qid := rt.Trim(id)
	if qid == "" {
		var ids []string
		for _, q := range ledger.Questions {
			ids = append(ids, q.ID)
		}
		qid = gapNextID("Q", ids)
	}
	if gapHasQuestion(ledger, qid) {
		return jsonx.Value{}, UsageError{Message: "question " + qid + " already exists; use update-question"}
	}
	near := gapNearQuestion(ledger, text)
	if !force && near != nil {
		return jsonx.Value{}, UsageError{Message: *near + "; pass --force to add anyway"}
	}
	now := cqIso(h)
	var v string
	if rt.Trim(discoveredBy) == "" {
		v = "manual"
	} else {
		v = rt.Trim(discoveredBy)
	}
	entry := ResearchQuestion{ID: qid, Question: text, Status: "pending", Priority: rank, DiscoveredBy: v, CreatedAt: now, UpdatedAt: now}
	ledger.Questions = append(ledger.Questions, entry)
	forced := force && near != nil
	if err := gapCommit(h, path, ledger, "add-question", qid, "{\"priority\":"+jsonx.Encode(rank)+",\"forced\":"+strconv.FormatBool(forced)+"}"); err != nil {
		return jsonx.Value{}, err
	}
	v2, err := jsonx.Parse(`{"ok":true,"recorded_question":` + jsonx.Encode(entry) + ",\"total_questions\":" + strconv.Itoa(len(ledger.Questions)) + "}")
	if err != nil {
		v2 = jsonx.Value{}
	}
	return v2, nil
}

func gapUpdateQuestion(h *Host, target LedgerTarget, id string, status, priority string, errorValue *string) (jsonx.Value, error) {
	state := rt.Trim(status)
	rank := rt.Trim(priority)
	if !(state == "") {
		if err := gapRequireChoice("status", state, gapQuestionStates()); err != nil {
			return jsonx.Value{}, err
		}
	}
	if !(rank == "") {
		if err := gapRequireChoice("priority", rank, gapQuestionPriorities()); err != nil {
			return jsonx.Value{}, err
		}
	}
	if state == "" && rank == "" && errorValue == nil {
		return jsonx.Value{}, UsageError{Message: "update-question requires --status, --priority, or --error"}
	}
	qid := rt.Trim(id)
	path, ledger, err := gapLoad(h, target)
	if err != nil {
		return jsonx.Value{}, err
	}
	for i := range len(ledger.Questions) {
		if ledger.Questions[i].ID != qid {
			continue
		}
		if !(state == "") {
			ledger.Questions[i].Status = state
		}
		if !(rank == "") {
			ledger.Questions[i].Priority = rank
		}
		if errorValue != nil {
			ledger.Questions[i].LastError = rt.Trim(*errorValue)
		}
		ledger.Questions[i].UpdatedAt = cqIso(h)
		entry := ledger.Questions[i]
		detail := "{\"status\":" + jsonx.Encode(entry.Status) + ",\"priority\":" + jsonx.Encode(entry.Priority) + ",\"error\":" + jsonx.Encode(entry.LastError) + "}"
		if err := gapCommit(h, path, ledger, "update-question", qid, detail); err != nil {
			return jsonx.Value{}, err
		}
		v, err := jsonx.Parse(`{"ok":true,"updated_question":` + jsonx.Encode(entry) + "}")
		if err != nil {
			v = jsonx.Value{}
		}
		return v, nil
	}
	return jsonx.Value{}, UsageError{Message: "unknown question id " + jsonx.Encode(qid)}
}

func gapCurateClaim(h *Host, target LedgerTarget, id, status string, tags *[]string) (jsonx.Value, error) {
	state := rt.Trim(status)
	if !(state == "") {
		if err := gapRequireChoice("status", state, gapCurationStates()); err != nil {
			return jsonx.Value{}, err
		}
	}
	if state == "" && tags == nil {
		return jsonx.Value{}, UsageError{Message: "curate-claim requires --status or --tags"}
	}
	cid := rt.Trim(id)
	path, ledger, err := gapLoad(h, target)
	if err != nil {
		return jsonx.Value{}, err
	}
	for i := range len(ledger.Claims) {
		if ledger.Claims[i].ID != cid {
			continue
		}
		if !(state == "") {
			ledger.Claims[i].CurationStatus = state
		}
		if tags != nil {
			ledger.Claims[i].Tags = gapNormalizeCsv(strings.Join(*tags, ","))
		}
		entry := ledger.Claims[i]
		detail := "{\"curation_status\":" + jsonx.Encode(entry.CurationStatus) + ",\"tags\":" + jsonx.Encode(entry.Tags) + "}"
		if err := gapCommit(h, path, ledger, "curate-claim", cid, detail); err != nil {
			return jsonx.Value{}, err
		}
		v, err := jsonx.Parse(`{"ok":true,"curated_claim":` + gapClaimJSON(entry).Encode() + "}")
		if err != nil {
			v = jsonx.Value{}
		}
		return v, nil
	}
	return jsonx.Value{}, UsageError{Message: "unknown claim id " + jsonx.Encode(cid)}
}

func gapRequireClaims(ledger ResearchLedger, a, b string) error {
	for _, id := range []string{a, b} {
		var known bool
		found := false
		for _, claim := range ledger.Claims {
			if claim.ID == id {
				known = true
				found = true
				break
			}
		}
		if !found {
			known = false
		}
		if !known {
			return UsageError{Message: "unknown claim id " + jsonx.Encode(id) + " in contradiction"}
		}
	}
	return nil
}

func gapRecordContradiction(h *Host, target LedgerTarget, input ResearchContradiction) (jsonx.Value, error) {
	var status string
	if rt.Trim(input.Status) == "" {
		status = "open"
	} else {
		status = rt.Trim(input.Status)
	}
	if err := gapRequireChoice("status", status, gapContradictionStates()); err != nil {
		return jsonx.Value{}, err
	}
	a := rt.Trim(input.ClaimA)
	b := rt.Trim(input.ClaimB)
	summary := rt.Trim(input.Summary)
	if a == "" || b == "" || summary == "" {
		return jsonx.Value{}, UsageError{Message: "record-contradiction requires non-empty --claim-a, --claim-b, and --summary"}
	}
	if a == b {
		return jsonx.Value{}, UsageError{Message: "--claim-a and --claim-b must differ (both " + jsonx.Encode(a) + ")"}
	}
	resolution := rt.Trim(input.Resolution)
	if status == "resolved" && resolution == "" {
		return jsonx.Value{}, UsageError{Message: "resolved contradiction requires a non-empty --resolution"}
	}
	path, ledger, err := gapLoad(h, target)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := gapRequireClaims(ledger, a, b); err != nil {
		return jsonx.Value{}, err
	}
	rq := rt.Trim(input.ResolutionQuestion)
	if !(rq == "") && !gapHasQuestion(ledger, rq) {
		return jsonx.Value{}, UsageError{Message: "--resolution-question " + jsonx.Encode(rq) + " does not exist in the question bank"}
	}
	xid := rt.Trim(input.ID)
	if xid == "" {
		var ids []string
		for _, x := range ledger.Contradictions {
			ids = append(ids, x.ID)
		}
		xid = gapNextID("X", ids)
	}
	now := cqIso(h)
	var created string
	found := false
	for _, x := range ledger.Contradictions {
		if x.ID == xid {
			created = x.CreatedAt
			found = true
			break
		}
	}
	if !found {
		created = now
	}
	entry := ResearchContradiction{
		ID:                 xid,
		ClaimA:             a,
		ClaimB:             b,
		Summary:            summary,
		Status:             status,
		Resolution:         resolution,
		ResolutionQuestion: rq,
		CreatedAt:          created,
		UpdatedAt:          now,
	}
	var kept []ResearchContradiction
	for _, x2 := range ledger.Contradictions {
		if x2.ID != xid {
			kept = append(kept, x2)
		}
	}
	kept = append(kept, entry)
	ledger.Contradictions = kept
	detail := "{\"claim_a\":" + jsonx.Encode(a) + ",\"claim_b\":" + jsonx.Encode(b) + ",\"status\":" + jsonx.Encode(status) + "}"
	if err := gapCommit(h, path, ledger, "record-contradiction", xid, detail); err != nil {
		return jsonx.Value{}, err
	}
	v, err := jsonx.Parse(`{"ok":true,"recorded_contradiction":` + jsonx.Encode(entry) + ",\"total_contradictions\":" + strconv.Itoa(len(ledger.Contradictions)) + "}")
	if err != nil {
		v = jsonx.Value{}
	}
	return v, nil
}
