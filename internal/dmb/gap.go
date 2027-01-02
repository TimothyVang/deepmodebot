package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

const gapUsage string = `usage: dmb-gate gap <subcommand> [options]
  scan                 [--root DIR] [--advisory] [--json]
  init-research        --root DIR --slug SLUG --question Q [--sources a,b] [--scope-entities a,b] [--force] [--json]
  add-question         (--dir D | --root R --slug S) --question Q [--id QN] [--priority high|medium|low] [--discovered-by WHO] [--force] [--json]
  update-question      (--dir D | --root R --slug S) --id QN [--status pending|in_progress|resolved|failed|discarded] [--priority P] [--error TEXT] [--json]
  record-claim         (--dir D | --root R --slug S) --id C --claim TEXT --evidence-tier T --primary-receipt R --disconfirmation-probe P --disconfirmation-result survived|qualified|refuted [--caveat B] [--question-id QN] [--curation raw|curated|discarded] [--tags a,b] [--counterfactual TEXT] [--specific-to-source true|false] [--json]
  curate-claim         (--dir D | --root R --slug S) --id C [--status raw|curated|discarded] [--tags a,b] [--json]
  record-contradiction (--dir D | --root R --slug S) --claim-a C --claim-b C --summary TEXT [--id XN] [--status open|resolved] [--resolution TEXT] [--resolution-question QN] [--json]
  record-gap           (--dir D | --root R --slug S) --id G --capability TEXT --source-ref R --repo-state S --repo-evidence R --priority P0|P1|P2 --leverage TEXT [--json]
  status               (--dir D | --root R --slug S) [--json]
  check-citations      (--dir D | --root R --slug S) --file REPORT.md [--repair] [--strict] [--json]
  verify-research      (--dir D | --root R --slug S) [--strict] [--require-gap-matrix] [--min-support 0..1] [--render [OUT.md]] [--json]`

func gapEvidenceTiers() []string {
	return []string{"code-verified", "peer-reviewed", "spec-rfc", "measured", "preprint", "docs-only", "unverified"}
}

func gapDisconfirmResults() []string {
	return []string{"survived", "qualified", "refuted"}
}

func gapRepoStates() []string {
	return []string{"missing", "partial", "stubbed", "divergent", "parity"}
}

func gapPriorities() []string {
	return []string{"P0", "P1", "P2"}
}

func gapCodeExts() []string {
	return []string{"py", "mjs", "cjs", "js", "ts", "tsx", "jsx", "rs", "go", "sh", "blood"}
}

func gapCurationStates() []string {
	return []string{"raw", "curated", "discarded"}
}

func gapQuestionStates() []string {
	return []string{"pending", "in_progress", "resolved", "failed", "discarded"}
}

func gapQuestionPriorities() []string {
	return []string{"high", "medium", "low"}
}

func gapContradictionStates() []string {
	return []string{"open", "resolved"}
}

const gapSurvivedSupportFloor float64 = 0.12

const gapMediumSupportFloor float64 = 0.25

const gapHighSupportFloor float64 = 0.50

const gapQuestionDupJaccard float64 = 0.55

const gapClaimDupJaccard float64 = 0.85

const gapSupportContextLines int = 5

const gapSupportHeadLines int = 120

const gapSupportMinWindowChars int = 150

func gapStopwords() []string {
	return []string{"a", "about", "above", "across", "after", "again", "against", "all", "also", "am", "among", "an", "and", "any", "are", "as", "at", "be", "been", "before", "being", "below", "between", "both", "but", "by", "can", "could", "did", "do", "does", "doing", "done", "down", "during", "each", "else", "few", "for", "from", "further", "had", "has", "have", "having", "he", "her", "here", "his", "how", "i", "if", "in", "into", "is", "it", "its", "just", "may", "me", "might", "more", "most", "must", "my", "no", "nor", "not", "of", "off", "on", "only", "onto", "or", "other", "our", "out", "over", "own", "per", "same", "shall", "she", "should", "so", "some", "such", "than", "that", "the", "their", "them", "then", "there", "these", "they", "this", "those", "through", "to", "too", "under", "up", "very", "via", "vs", "was", "we", "were", "what", "when", "where", "whether", "which", "while", "who", "whom", "whose", "why", "will", "with", "within", "without", "would", "yes", "you", "your"}
}

func gapScopeLeadWords() []string {
	return []string{"analyse", "analysis", "analyze", "assess", "audit", "best", "build", "check", "compare", "comparison", "current", "deep", "describe", "design", "determine", "discuss", "evaluate", "evaluation", "examine", "explain", "find", "future", "give", "guide", "identify", "implement", "improve", "introduction", "investigate", "latest", "list", "map", "modern", "new", "outline", "overview", "propose", "provide", "recommend", "research", "review", "show", "state", "study", "summarise", "summarize", "survey", "tell", "top", "use", "using", "verify", "versus"}
}

func gapGenericAcronyms() []string {
	return []string{"ai", "api", "cpu", "gpu", "http", "https", "json", "llm", "ml", "nlp", "sdk", "sql", "url", "xml"}
}

func gapHyphenPrefixWords() []string {
	return []string{"anti", "built", "co", "cross", "double", "end", "first", "full", "half", "high", "large", "long", "low", "multi", "next", "non", "open", "post", "pre", "re", "real", "self", "semi", "short", "single", "small", "state", "sub", "top", "well", "wide", "zero"}
}

func gapShortTechTokens() []string {
	return []string{"db", "io", "ip", "os", "fs", "ui", "go", "ts", "js", "py", "rs", "ci", "pr", "kv", "s3", "ml", "ai", "rl", "v1", "v2", "v3"}
}

func gapMetaFillerPhrases() []string {
	return []string{"the provided text", "the provided context", "the given text", "the provided document", "based on the information provided", "according to the text", "as an ai", "this passage"}
}

type ClaimSupport struct {
	Score        float64  `json:"score"`
	Band         string   `json:"band"`
	PhraseScore  float64  `json:"phrase_score"`
	TermScore    float64  `json:"term_score"`
	NumericScore *float64 `json:"numeric_score"`
	MatchedTerms int      `json:"matched_terms"`
	TotalTerms   int      `json:"total_terms"`
}

type ResearchClaim struct {
	ID                    string        `json:"id"`
	Claim                 string        `json:"claim"`
	EvidenceTier          string        `json:"evidence_tier"`
	PrimaryReceipt        string        `json:"primary_receipt"`
	ReceiptKind           string        `json:"receipt_kind"`
	DisconfirmationProbe  string        `json:"disconfirmation_probe"`
	DisconfirmationResult string        `json:"disconfirmation_result"`
	Caveat                string        `json:"caveat"`
	QuestionID            string        `json:"question_id"`
	CurationStatus        string        `json:"curation_status"`
	Tags                  []string      `json:"tags"`
	CounterfactualCheck   string        `json:"counterfactual_check"`
	SpecificToReference   *bool         `json:"specific_to_reference"`
	Support               *ClaimSupport `json:"support"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *ResearchClaim) SetDefaults() {
	v.CurationStatus = "raw"
}

type ClaimAnnotations struct {
	QuestionID          string   `json:"question_id"`
	CurationStatus      string   `json:"curation_status"`
	Tags                []string `json:"tags"`
	CounterfactualCheck string   `json:"counterfactual_check"`
	SpecificToReference *bool    `json:"specific_to_reference"`
}

type ResearchQuestion struct {
	ID           string `json:"id"`
	Question     string `json:"question"`
	Status       string `json:"status"`
	Priority     string `json:"priority"`
	DiscoveredBy string `json:"discovered_by"`
	LastError    string `json:"last_error"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

type ResearchContradiction struct {
	ID                 string `json:"id"`
	ClaimA             string `json:"claim_a"`
	ClaimB             string `json:"claim_b"`
	Summary            string `json:"summary"`
	Status             string `json:"status"`
	Resolution         string `json:"resolution"`
	ResolutionQuestion string `json:"resolution_question"`
	CreatedAt          string `json:"created_at"`
	UpdatedAt          string `json:"updated_at"`
}

type ResearchGap struct {
	ID           string `json:"id"`
	Capability   string `json:"capability"`
	SourceRef    string `json:"source_ref"`
	RepoState    string `json:"repo_state"`
	RepoEvidence string `json:"repo_evidence"`
	Priority     string `json:"priority"`
	Leverage     string `json:"leverage"`
}

type ResearchLedger struct {
	SchemaVersion   uint32                  `json:"schema_version"`
	Slug            string                  `json:"slug"`
	Root            string                  `json:"root"`
	Question        string                  `json:"question"`
	AsOf            string                  `json:"as_of"`
	Sources         []string                `json:"sources"`
	HasCodeFiles    bool                    `json:"has_code_files"`
	RepoGapBaseline jsonx.Value             `json:"repo_gap_baseline"`
	Claims          []ResearchClaim         `json:"claims"`
	Gaps            []ResearchGap           `json:"gaps"`
	ScopeEntities   []string                `json:"scope_entities"`
	Questions       []ResearchQuestion      `json:"questions"`
	Contradictions  []ResearchContradiction `json:"contradictions"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *ResearchLedger) SetDefaults() {
	v.RepoGapBaseline = jsonx.Value{}
}

type LedgerTarget struct {
	Dir  string `json:"dir"`
	Root string `json:"root"`
	Slug string `json:"slug"`
}

type ClaimInput struct {
	ID                    string `json:"id"`
	Claim                 string `json:"claim"`
	EvidenceTier          string `json:"evidence_tier"`
	PrimaryReceipt        string `json:"primary_receipt"`
	DisconfirmationProbe  string `json:"disconfirmation_probe"`
	DisconfirmationResult string `json:"disconfirmation_result"`
	Caveat                string `json:"caveat"`
}

func gapActive(claim ResearchClaim) bool {
	return claim.CurationStatus != "discarded" && claim.DisconfirmationResult != "refuted"
}

func gapOpen(q ResearchQuestion) bool {
	return ciIn([]string{"pending", "in_progress", "failed"}, q.Status)
}

func gapClaimJSON(claim ResearchClaim) jsonx.Value {
	value, err := jsonx.Parse(jsonx.Encode(claim))
	if err != nil {
		value = jsonx.Value{}
	}
	if !value.IsObject() {
		return jsonx.Value{}
	}
	keys := value.Keys()
	values := value.Items()
	var fields []string
	for i := range len(keys) {
		var skip bool
		subject := keys[i]
		switch subject {
		case "question_id":
			skip = claim.QuestionID == ""
		case "tags":
			skip = len(claim.Tags) == 0
		case "counterfactual_check":
			skip = claim.CounterfactualCheck == ""
		case "specific_to_reference":
			skip = claim.SpecificToReference == nil
		case "support":
			skip = claim.Support == nil
		default:
			skip = false
		}
		if !skip {
			fields = append(fields, jsonx.Encode(keys[i])+":"+values[i].Encode())
		}
	}
	v, err := jsonx.Parse("{" + strings.Join(fields, ",") + "}")
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func gapEncode(ledger ResearchLedger) string {
	var claims []jsonx.Value
	for _, claim := range ledger.Claims {
		claims = append(claims, gapClaimJSON(claim))
	}
	value, err := jsonx.Parse(jsonx.Encode(ledger))
	if err != nil {
		value = jsonx.Value{}
	}
	if !value.IsObject() {
		return prettyJSON(jsonx.Encode(ledger))
	}
	keys := value.Keys()
	values := value.Items()
	for i := range len(keys) {
		if keys[i] == "claims" {
			v, err := jsonx.Parse(jsonx.Encode(claims))
			if err != nil {
				return prettyJSON(jsonx.Encode(ledger))
			}
			values[i] = v
			break
		}
	}
	return prettyJSON(jsonx.Object(keys, values).Encode())
}

func gapRequired(row jsonx.Value, names []string) error {
	for _, key := range names {
		if row.Lookup(key) == nil {
			return UsageError{Message: "missing field `" + key + "`"}
		}
	}
	return nil
}

func gapDecode(text string) (ResearchLedger, error) {
	raw, err := jsonx.Parse(text)
	if err != nil {
		return ResearchLedger{}, UsageError{Message: "malformed JSON"}
	}
	if err := gapRequired(raw, []string{"schema_version", "slug", "root", "question", "as_of"}); err != nil {
		return ResearchLedger{}, err
	}
	for _, key := range []string{"claims", "gaps", "questions", "contradictions"} {
		v, _ := raw.Get(key)
		if !v.IsList() {
			continue
		}
		items := v.Items()
		for i := range len(items) {
			var item jsonx.Value = items[i]
			switch key {
			case "claims":
				if err := gapRequired(item, []string{"id", "claim", "evidence_tier", "primary_receipt", "receipt_kind", "disconfirmation_probe", "disconfirmation_result"}); err != nil {
					return ResearchLedger{}, err
				}
				support, _ := item.Get("support")
				if !support.IsNull() {
					if err := gapRequired(support, []string{"score", "band", "phrase_score", "term_score", "matched_terms", "total_terms"}); err != nil {
						return ResearchLedger{}, err
					}
				}
			case "gaps":
				if err := gapRequired(item, []string{"id", "capability", "source_ref", "repo_state", "repo_evidence", "priority", "leverage"}); err != nil {
					return ResearchLedger{}, err
				}
			case "questions":
				if err := gapRequired(item, []string{"id", "question", "status", "priority"}); err != nil {
					return ResearchLedger{}, err
				}
			default:
				if err := gapRequired(item, []string{"id", "claim_a", "claim_b", "summary", "status"}); err != nil {
					return ResearchLedger{}, err
				}
			}
		}
	}
	v, err := jsonx.Decode[ResearchLedger](text)
	if err != nil {
		return ResearchLedger{}, UsageError{Message: "invalid ledger fields"}
	}
	return v, nil
}
