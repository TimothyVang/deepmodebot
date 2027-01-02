package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

func Test_MemoryFormat_EmptyMemoryOmitsOptionalCounts(t *testing.T) {
	payload := MemoryPayload{Repo: "demo", BudgetTokens: 800, Items: []MemoryEntry{}}
	if formatXML(payload) != "<deepmode-memory repo=\"demo\" count=\"0\" tokens=\"0/800\">\n</deepmode-memory>" {
		t.Fatal("assert failed: formatXML(payload) != \"<deepmode-memory repo=\\\"demo\\\" count=\\\"0\\\" tokens=\\\"0/800\\\">\\n</deepmode-memory>\"")
	}
	if formatYaml(payload) != `repo: "demo"
budget_tokens: 800
used_tokens: 0
pending_rules: 0
items:` {
		t.Fatal("assert failed: formatYaml(payload) != `repo: \"demo\"\nbudget_tokens: 800\nused_tokens: 0\npending_rules: 0\nitems:`")
	}
	if strings.Contains(jsonx.Encode(payload), "flagged_dropped") {
		t.Fatal("assert failed: strings.Contains(jsonx.Encode(payload), \"flagged_dropped\")")
	}
}

func Test_MemoryFormat_MemoryXMLAndYAMLQuoteFieldsAndPreserveOrder(t *testing.T) {
	payload := MemoryPayload{
		Repo:           "A&B",
		BudgetTokens:   10,
		UsedTokens:     7,
		PendingRules:   1,
		FlaggedDropped: new(2),
		Items:          []MemoryEntry{MemoryEntry{Key: "x\"", Kind: "fact", Priority: 0, Content: "<ok>\n&", Source: "a&b", Tags: []string{"a", "b>"}}, MemoryEntry{Key: "k", Kind: "decision", Content: "yes", Priority: 2}},
	}
	if formatXML(payload) != strings.Join([]string{`<deepmode-memory repo="A&amp;B" count="2" tokens="7/10" unapproved-conventions-hidden="1" flagged-notes-dropped="2">`, "  <m k=\"x&quot;\" kind=\"fact\" p=\"0\" src=\"a&amp;b\" tags=\"a,b&gt;\">&lt;ok&gt;\n&amp;</m>", `  <m k="k" kind="decision" p="2">yes</m>`, "</deepmode-memory>"}, "\n") {
		t.Fatal("assert failed: formatXML(payload) != strings.Join([]string{`<deepmode-memory repo=\"A&amp;B\" count=\"2\" tokens=\"7/10\" unapproved-conventions-hidden=\"1\" flagged-notes-dropped=\"2\">`, \"  <m k=\\\"x&quot;\\\" kind=\\\"fact\\\" p=\\\"0\\\" src=\\\"a&amp;b\\\" tags=\\\"a,b&gt;\\\">&lt;ok&gt;\\n&amp;</m>\", `  <m k=\"k\" kind=\"decision\" p=\"2\">yes</m>`, \"</deepmode-memory>\"}, \"\\n\")")
	}
	if formatYaml(payload) != strings.Join([]string{"repo: \"A&B\"", "budget_tokens: 10", "used_tokens: 7", "pending_rules: 1", "flagged_dropped: 2", "items:", `  - key: "x\""`, "    kind: fact", "    priority: 0", "    source: \"a&b\"", `    tags: ["a", "b>"]`, `    content: "<ok>\n&"`, "  - key: \"k\"", "    kind: decision", "    priority: 2", "    content: \"yes\""}, "\n") {
		t.Fatal("assert failed: formatYaml(payload) != strings.Join([]string{\"repo: \\\"A&B\\\"\", \"budget_tokens: 10\", \"used_tokens: 7\", \"pending_rules: 1\", \"flagged_dropped: 2\", \"items:\", `  - key: \"x\\\"\"`, \"    kind: fact\", \"    priority: 0\", \"    source: \\\"a&b\\\"\", `    tags: [\"a\", \"b>\"]`, `    content: \"<ok>\\n&\"`, \"  - key: \\\"k\\\"\", \"    kind: decision\", \"    priority: 2\", \"    content: \\\"yes\\\"\"}, \"\\n\")")
	}
}
