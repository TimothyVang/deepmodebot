package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_GuardCatalog_CustomGuardrailsPreserveOrderedMarkdownRulesAndRejectReservedIDsAndLinks(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	dir := "/repo/.deepmodebot/guardrails"
	if err := h.Fs.MakeDirAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(dir+"/z.md", "---\nseverity: invalid\n---\nLast"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(dir+"/check_first.md", "---\r\n  # id: ignored\r\n Severity: 'p0'\r\nlinter: first, ,second alias\r\nglobs: a/**, b/* c/*.rs\r\npattern: \"bad:thing\"\r\n---\r\n Keep this.\r\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(dir+"/spoof.md", "---\nid: aI100\n---\nReserved"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(dir+"/empty.md", "---\nid: empty\n---\n "); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(dir+"/invalid.md", "No header"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink(dir+"/z.md", dir+"/link.md"); err != nil {
		t.Fatal(err)
	}
	var rules []GuardRule
	guardAppendCustom(h, "/repo", &rules)
	if len(rules) != 2 {
		t.Fatal("assert failed: len(rules) != 2")
	}
	if !(rules[0].ID == "CUSTOM-CHECK_FIRST" && rules[0].Slug == "check-first") {
		t.Fatal("assert failed: !(rules[0].ID == \"CUSTOM-CHECK_FIRST\" && rules[0].Slug == \"check-first\")")
	}
	if !(rules[0].Severity == "P0" && rules[0].Pattern == "bad:thing") {
		t.Fatal("assert failed: !(rules[0].Severity == \"P0\" && rules[0].Pattern == \"bad:thing\")")
	}
	if !(rules[0].Aliases[1] == "second alias" && len(rules[0].Globs) == 3) {
		t.Fatal("assert failed: !(rules[0].Aliases[1] == \"second alias\" && len(rules[0].Globs) == 3)")
	}
	if !(rules[0].CustomPrompt == "Keep this." && rules[0].MustDo == "Keep this.") {
		t.Fatal("assert failed: !(rules[0].CustomPrompt == \"Keep this.\" && rules[0].MustDo == \"Keep this.\")")
	}
	if !(rules[1].Globs[0] == "**/*" && rules[1].Severity == "P1") {
		t.Fatal("assert failed: !(rules[1].Globs[0] == \"**/*\" && rules[1].Severity == \"P1\")")
	}
	if rules[1].SourceFile != ".deepmodebot/guardrails/z.md" {
		t.Fatal("assert failed: rules[1].SourceFile != \".deepmodebot/guardrails/z.md\"")
	}
}

func Test_GuardCatalog_BuiltInRulesKeepAliasesButOmitEmptyCustomMetadata(t *testing.T) {
	file, err := jsonx.Decode[GuardCatalogFile](`{"rules":[{"id":"AI101","slug":"example","category":"test","surface":"code","severity":"P2","wrong":"a","must_do":"b","never_do":"c","verify":"d"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	raw := jsonx.Encode(file.Rules[0])
	if !(strings.Contains(raw, "\"aliases\":[]") && !strings.Contains(raw, "globs") && !strings.Contains(raw, "custom_prompt")) {
		t.Fatal("assert failed: !(strings.Contains(raw, \"\\\"aliases\\\":[]\") && !strings.Contains(raw, \"globs\") && !strings.Contains(raw, \"custom_prompt\"))")
	}
	var ids rt.Set[string]
	if !(guardReserved(" ai001 ", ids) && !guardReserved("AI101", ids)) {
		t.Fatal("assert failed: !(guardReserved(\" ai001 \", ids) && !guardReserved(\"AI101\", ids))")
	}
	ids.Insert("AI101")
	if !(guardReserved("ai101", ids) && !guardReserved("AI000", ids)) {
		t.Fatal("assert failed: !(guardReserved(\"ai101\", ids) && !guardReserved(\"AI000\", ids))")
	}
}
