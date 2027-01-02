package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ProofAudit_ProofAuditRetainsLineNumbersAcrossNestedCommentsAndReportsEachRuleOncePerLine(t *testing.T) {
	rules := proofRules()
	text := `-- sorry
/- axiom α /- sorry -/
 admit -/
axiom ax : False
sorry admit sorry
@[extern] unsafe def t := native_decide`
	found := proofScan("sample.Lean", text, rules)
	if len(found) != 5 {
		t.Fatal("assert failed: len(found) != 5")
	}
	if !(found[0].Line == 4 && found[0].RuleID == "PROOF-LEAN-AXIOM") {
		t.Fatal("assert failed: !(found[0].Line == 4 && found[0].RuleID == \"PROOF-LEAN-AXIOM\")")
	}
	if !(found[1].Line == 5 && found[1].RuleID == "PROOF-LEAN-SORRY") {
		t.Fatal("assert failed: !(found[1].Line == 5 && found[1].RuleID == \"PROOF-LEAN-SORRY\")")
	}
	if !(found[2].Line == 5 && found[2].RuleID == "PROOF-LEAN-ADMIT") {
		t.Fatal("assert failed: !(found[2].Line == 5 && found[2].RuleID == \"PROOF-LEAN-ADMIT\")")
	}
	if !(found[3].Line == 6 && found[3].RuleID == "PROOF-LEAN-NATIVE") {
		t.Fatal("assert failed: !(found[3].Line == 6 && found[3].RuleID == \"PROOF-LEAN-NATIVE\")")
	}
	if !(found[4].RuleID == "PROOF-LEAN-EXTERN" && found[4].Severity == "high") {
		t.Fatal("assert failed: !(found[4].RuleID == \"PROOF-LEAN-EXTERN\" && found[4].Severity == \"high\")")
	}
	if rt.Trim(proofStrip("\"-- proof\" -- x", ".LEAN")) != "\"-- proof\"" {
		t.Fatal("assert failed: rt.Trim(proofStrip(\"\\\"-- proof\\\" -- x\", \".LEAN\")) != \"\\\"-- proof\\\"\"")
	}
}

func Test_ProofAudit_ProofAuditRecognizesCoqIsabelleAndTLAObligationsAndHandlesEscapedTeXPercents(t *testing.T) {
	rules := proofRules()
	coq := proofScan("m.v", "(* Admitted.\n*)\nParameter T : Type.\nadmit .", rules)
	if !(len(coq) == 2 && coq[0].Line == 3 && coq[1].Line == 4) {
		t.Fatal("assert failed: !(len(coq) == 2 && coq[0].Line == 3 && coq[1].Line == 4)")
	}
	if !(coq[0].RuleID == "PROOF-COQ-AXIOM" && coq[1].RuleID == "PROOF-COQ-ADMITTED") {
		t.Fatal("assert failed: !(coq[0].RuleID == \"PROOF-COQ-AXIOM\" && coq[1].RuleID == \"PROOF-COQ-ADMITTED\")")
	}
	isa := proofScan("m.thy", "axiomatization T :: bool\noops", rules)
	if !(len(isa) == 2 && isa[0].RuleID == "PROOF-ISA-AXIOM" && isa[1].RuleID == "PROOF-ISA-SORRY") {
		t.Fatal("assert failed: !(len(isa) == 2 && isa[0].RuleID == \"PROOF-ISA-AXIOM\" && isa[1].RuleID == \"PROOF-ISA-SORRY\")")
	}
	tla := proofScan("m.tla", "(* OMITTED *)\n\\* OMITTED\nPROOF OMITTED", rules)
	if !(len(tla) == 1 && tla[0].Line == 3 && tla[0].RuleID == "PROOF-TLA-OMITTED") {
		t.Fatal("assert failed: !(len(tla) == 1 && tla[0].Line == 3 && tla[0].RuleID == \"PROOF-TLA-OMITTED\")")
	}
	if proofStrip("x\\%y%u\nz", "tex") != "x\\%y\nz" {
		t.Fatalf("%s", "assert failed: proofStrip(\"x\\\\%y%u\\nz\", \"tex\") != \"x\\\\%y\\nz\"")
	}
	if proofStrip("a; b\n;c\nd", "smt2") != "a\n\nd" {
		t.Fatal("assert failed: proofStrip(\"a; b\\n;c\\nd\", \"smt2\") != \"a\\n\\nd\"")
	}
}

func Test_ProofAudit_ProofAuditComparesMultilineLeanDeclarationsAndExactPrimedNamesAgainstTheManifest(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/.lake"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.lake/skip.lean", "sorry"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/Ch.lean", "private theorem main.foo'\n  (n : Nat) : n + 0 = n := by sorry\nabbrev T := Nat"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/Sol.lean", "lemma main.foo' (n : Nat) : n + 0 = n := rfl\nabbrev T := Nat"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/form.yaml", `nl_statement: identity
targets:
  - name: main.foo'
  - name: T
`); err != nil {
		t.Fatal(err)
	}
	opts := ProofAuditArgs{Path: "/repo", Challenge: new("/repo/Ch.lean"), Solution: new("/repo/Sol.lean"), Formalization: new("/repo/form.yaml")}
	good := proofAudit(h, opts)
	if !(good.Valid && good.ScannedFiles == 1) {
		t.Fatal("assert failed: !(good.Valid && good.ScannedFiles == 1)")
	}
	if err := h.Fs.WriteText("/repo/Sol.lean", "theorem main.foo' (n : Nat) : True := by sorry"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/form.yaml", "names: [main.foo, T]"); err != nil {
		t.Fatal(err)
	}
	bad := proofAudit(h, opts)
	if !(!bad.Valid && len(bad.Findings) == 1 && bad.Findings[0].File == "Sol.lean") {
		t.Fatal("assert failed: !(!bad.Valid && len(bad.Findings) == 1 && bad.Findings[0].File == \"Sol.lean\")")
	}
	if len(bad.ComparatorErrors) != 5 {
		t.Fatal("assert failed: len(bad.ComparatorErrors) != 5")
	}
	if !strings.Contains(bad.ComparatorErrors[0], "missing challenge declaration 'T'") {
		t.Fatal("assert failed: !strings.Contains(bad.ComparatorErrors[0], \"missing challenge declaration 'T'\")")
	}
	if !strings.Contains(bad.ComparatorErrors[1], "statement mismatch on 'main.foo''") {
		t.Fatal("assert failed: !strings.Contains(bad.ComparatorErrors[1], \"statement mismatch on 'main.foo''\")")
	}
	if !strings.Contains(bad.ComparatorErrors[2], "Sol.lean:1: [PROOF-LEAN-SORRY]") {
		t.Fatal("assert failed: !strings.Contains(bad.ComparatorErrors[2], \"Sol.lean:1: [PROOF-LEAN-SORRY]\")")
	}
	if !strings.Contains(bad.ComparatorErrors[3], "undocumented") {
		t.Fatal("assert failed: !strings.Contains(bad.ComparatorErrors[3], \"undocumented\")")
	}
	if !strings.Contains(bad.ComparatorErrors[4], "provenance") {
		t.Fatal("assert failed: !strings.Contains(bad.ComparatorErrors[4], \"provenance\")")
	}
}

func Test_ProofAudit_ProofAuditReportsMissingPathsAndMalformedFormalizationManifests(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	report := proofAudit(h, ProofAuditArgs{Path: "/missing"})
	if !(!report.Valid && report.ScannedFiles == 0) {
		t.Fatal("assert failed: !(!report.Valid && report.ScannedFiles == 0)")
	}
	if report.ComparatorErrors[0] != "path not found: /missing" {
		t.Fatal("assert failed: report.ComparatorErrors[0] != \"path not found: /missing\"")
	}
	if proofYamlError("source_claim: [a, b") == nil {
		t.Fatal("assert failed: proofYamlError(\"source_claim: [a, b\") == nil")
	}
	if !rt.Equal(proofYamlError("claims: [one,\n  # pending\n"), new("did not find expected node content at line 3 column 1, while parsing a flow node")) {
		t.Fatal("assert failed: !rt.Equal(proofYamlError(\"claims: [one,\\n  # pending\\n\"), new(\"did not find expected node content at line 3 column 1, while parsing a flow node\"))")
	}
	if proofYamlError("source_claim: a\nsource_claim: b") == nil {
		t.Fatal("assert failed: proofYamlError(\"source_claim: a\\nsource_claim: b\") == nil")
	}
}
