package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_GapCitations_GapCitationAuditSkipsFencedAndInlineCodeAndPreservesUnrelatedHeadings(t *testing.T) {
	refs := []string{"src/file.rs:1-5", "rfc:8032", "src/file.rs:2"}
	text := "# Brief\n\nClaims [1] and [2].\n\n```rust\nlet x = arr[99];\n```\n\nInline `v[42]`.\n\n~~~\n[77]\n~~~\n\nBogus [99].\n\n## Sources and Methods\n\nNotes.\n\n## Sources\n\n1. https://example.com/fake\n2. `rfc:8032`\n"
	scan := gapScanReport(text)
	audit := gapCitationAudit(scan, refs)
	expected := []int{1, 2, 99}
	if !(rt.Equal(audit.InlineRefs, expected) && len(audit.InvalidInline) == 1 && !audit.OK) {
		t.Fatal("assert failed: !(rt.Equal(audit.InlineRefs, expected) && len(audit.InvalidInline) == 1 && !audit.OK)")
	}
	if !(audit.HasReferencesSection && audit.LlmRefEntries == 2 && audit.UnmatchedRefs == 1) {
		t.Fatal("assert failed: !(audit.HasReferencesSection && audit.LlmRefEntries == 2 && audit.UnmatchedRefs == 1)")
	}
	if audit.HallucinatedRefs[0].Target != "https://example.com/fake" {
		t.Fatal("assert failed: audit.HallucinatedRefs[0].Target != \"https://example.com/fake\"")
	}
	if len(audit.UncitedCanonical) != 1 {
		t.Fatal("assert failed: len(audit.UncitedCanonical) != 1")
	}
	fixed := gapRepairedReport(text, scan, refs)
	if !(strings.Contains(fixed, "## Sources and Methods\n\nNotes.") && !strings.Contains(fixed, "example.com")) {
		t.Fatal("assert failed: !(strings.Contains(fixed, \"## Sources and Methods\\n\\nNotes.\") && !strings.Contains(fixed, \"example.com\"))")
	}
	if !strings.Contains(fixed, "## References\n\n- [1] `src/file.rs:1-5`\n- [2] `rfc:8032`\n- [3] `src/file.rs:2`\n") {
		t.Fatal("assert failed: !strings.Contains(fixed, \"## References\\n\\n- [1] `src/file.rs:1-5`\\n- [2] `rfc:8032`\\n- [3] `src/file.rs:2`\\n\")")
	}
	if gapRepairedReport(fixed, gapScanReport(fixed), refs) != fixed {
		t.Fatal("assert failed: gapRepairedReport(fixed, gapScanReport(fixed), refs) != fixed")
	}
}

func Test_GapCitations_GapRepairsReorderedReferencesOutsideCodeAndKeepsFollowingSections(t *testing.T) {
	refs := []string{"doi:10.1/a", "arxiv:123"}
	text := "Cites [1,2] and `` a`[1] ``.\n## Works Cited\n[1]: <https://arxiv.org/abs/123>\n2) https://doi.org/10.1/A.\n## After\n[2]\n"
	fixed := gapRepairedReport(text, gapScanReport(text), refs)
	if !strings.HasPrefix(fixed, "Cites [2, 1] and `` a`[1] ``.\n") {
		t.Fatal("assert failed: !strings.HasPrefix(fixed, \"Cites [2, 1] and `` a`[1] ``.\\n\")")
	}
	if !strings.HasSuffix(fixed, `

## After
[1]
`) {
		t.Fatal("assert failed: !strings.HasSuffix(fixed, `\n\n## After\n[1]\n`)")
	}
	if !gapCitationAudit(gapScanReport(fixed), refs).OK {
		t.Fatal("assert failed: !gapCitationAudit(gapScanReport(fixed), refs).OK")
	}
	bare := "Claim [1].\n\n\n"
	if !strings.HasPrefix(gapRepairedReport(bare, gapScanReport(bare), refs), `Claim [1].

## References

- [1]`) {
		t.Fatal("assert failed: !strings.HasPrefix(gapRepairedReport(bare, gapScanReport(bare), refs), `Claim [1].\n\n## References\n\n- [1]`)")
	}
}

func Test_GapCitations_GapBriefDeduplicatesSourcesAndAuditsItsOwnRenderedCitations(t *testing.T) {
	ledger := ResearchLedger{
		Claims:          []ResearchClaim{ResearchClaim{ID: "C1", Claim: "Observed", PrimaryReceipt: "doi:10.1/a", CurationStatus: "raw"}, ResearchClaim{ID: "C2", Claim: "Discarded", PrimaryReceipt: "inactive", CurationStatus: "discarded"}},
		Gaps:            []ResearchGap{ResearchGap{ID: "G1", SourceRef: "https://doi.org/10.1/A", RepoEvidence: "src/example:1", Capability: "a|b"}},
		RepoGapBaseline: jsonx.Value{},
	}
	refs := gapCanonicalReferences(ledger)
	if !(len(refs) == 2 && refs[1] == "src/example:1") {
		t.Fatal("assert failed: !(len(refs) == 2 && refs[1] == \"src/example:1\")")
	}
	text := gapRenderResearchMarkdown(ledger)
	if !(strings.Contains(text, "## Refuted / Discarded Evidence") && strings.Contains(text, "a\\|b")) {
		t.Fatal("assert failed: !(strings.Contains(text, \"## Refuted / Discarded Evidence\") && strings.Contains(text, \"a\\\\|b\"))")
	}
	audit := gapCitationAudit(gapScanReport(text), refs)
	if !(audit.OK && len(audit.UncitedCanonical) == 0 && audit.LlmRefEntries == 2) {
		t.Fatal("assert failed: !(audit.OK && len(audit.UncitedCanonical) == 0 && audit.LlmRefEntries == 2)")
	}
	if !(gapSupportScore(0.9) == "0.90" && gapSupportScore(0.125) == "0.12") {
		t.Fatal("assert failed: !(gapSupportScore(0.9) == \"0.90\" && gapSupportScore(0.125) == \"0.12\")")
	}
}
