package dmb

import (
	"strings"
	"testing"
)

func Test_PromptParts_PromptPartsKeepParagraphContextWithThePrecedingAskWithoutInflatingRoutingSize(t *testing.T) {
	text := "Fix src/auth.py. It happens when a token expires. This started after 2.3.1.\n\nThis service needs retries. Thanks!"
	parts := extractDeliverables(text, true)
	if len(parts) != 2 {
		t.Fatal("assert failed: len(parts) != 2")
	}
	if parts[0] != "Fix src/auth.py. It happens when a token expires. This started after 2.3.1" {
		t.Fatal("assert failed: parts[0] != \"Fix src/auth.py. It happens when a token expires. This started after 2.3.1\"")
	}
	if parts[1] != "This service needs retries" {
		t.Fatal("assert failed: parts[1] != \"This service needs retries\"")
	}
	if len(extractDeliverables(text, false)) != 1 {
		t.Fatal("assert failed: len(extractDeliverables(text, false)) != 1")
	}
	if len(extractDeliverables("Fix login. The service crashes. Expected behavior is redirecting.", true)) != 3 {
		t.Fatal("assert failed: len(extractDeliverables(\"Fix login. The service crashes. Expected behavior is redirecting.\", true)) != 3")
	}
	if len(extractDeliverables("  ", true)) != 0 {
		t.Fatal("assert failed: len(extractDeliverables(\"  \", true)) != 0")
	}
	if strings.Join(extractDeliverables("go", true), "|") != "go" {
		t.Fatal("assert failed: strings.Join(extractDeliverables(\"go\", true), \"|\") != \"go\"")
	}
}

func Test_PromptParts_PromptPartsRespectAbbreviationsClosingQuotesAndSingleLetterSentenceEnds(t *testing.T) {
	asks := extractDeliverables("Use a cache, e.g. Redis 7.2, for sessions. Set the label to \"Ready.\" Add retries.", true)
	if !(len(asks) == 3 && asks[0] == "Use a cache, e.g. Redis 7.2, for sessions") {
		t.Fatal("assert failed: !(len(asks) == 3 && asks[0] == \"Use a cache, e.g. Redis 7.2, for sessions\")")
	}
	if !(asks[1] == "Set the label to \"Ready.\"" && asks[2] == "Add retries") {
		t.Fatal("assert failed: !(asks[1] == \"Set the label to \\\"Ready.\\\"\" && asks[2] == \"Add retries\")")
	}
	if len(extractDeliverables("Update A. Add B. Enable logs.", true)) != 3 {
		t.Fatal("assert failed: len(extractDeliverables(\"Update A. Add B. Enable logs.\", true)) != 3")
	}
	if len(extractDeliverables("Use Dr. Wu’s “Yes!” Test.", true)) != 2 {
		t.Fatal("assert failed: len(extractDeliverables(\"Use Dr. Wu’s “Yes!” Test.\", true)) != 2")
	}
}

func Test_PromptParts_PromptPartsPreserveNestedCodeNumberedItemScopeAndFirstSpelling(t *testing.T) {
	text := "Plan:\n1. Fix auth. It crashes on login.\n2) Run `x; also y` (é; as well as (β; `)`)); add logs\n- ADD LOGS\n* test\n  thoroughly"
	for _, split := range []bool{true, false} {
		parts := extractDeliverables(text, split)
		if len(parts) != 4 {
			t.Fatal("assert failed: len(parts) != 4")
		}
		if parts[0] != "Fix auth. It crashes on login" {
			t.Fatal("assert failed: parts[0] != \"Fix auth. It crashes on login\"")
		}
		if parts[1] != "Run `x; also y` (é; as well as (β; `)`))" {
			t.Fatal("assert failed: parts[1] != \"Run `x; also y` (é; as well as (β; `)`))\"")
		}
		if !(parts[2] == "add logs" && parts[3] == "test thoroughly") {
			t.Fatal("assert failed: !(parts[2] == \"add logs\" && parts[3] == \"test thoroughly\")")
		}
	}
	asks := extractDeliverables("Ship; also test and also document as well as release", true)
	if strings.Join(asks, "|") != "Ship|also test|document|release" {
		t.Fatal("assert failed: strings.Join(asks, \"|\") != \"Ship|also test|document|release\"")
	}
	if strings.Join(extractDeliverables("Check `A. B` (x; y). Verify.", true), "|") != "Check `A. B` (x; y)|Verify" {
		t.Fatal("assert failed: strings.Join(extractDeliverables(\"Check `A. B` (x; y). Verify.\", true), \"|\") != \"Check `A. B` (x; y)|Verify\"")
	}
}

func Test_PromptParts_PromptPromotionHandlesLeadingAndInlineHardcoreMarkersWithoutPromotingGeneralSuggestions(t *testing.T) {
	first, changed := promoteOptionalHardcoreItem("Bonus hardcore tier — Add retries")
	if !(changed && first == "[Hardcore mandatory] Add retries") {
		t.Fatal("assert failed: !(changed && first == \"[Hardcore mandatory] Add retries\")")
	}
	inline, flag := promoteOptionalHardcoreItem("Ship (optional hardcore mode: verify logs) now")
	if !(flag && inline == "Ship [Hardcore mandatory: verify logs] now") {
		t.Fatal("assert failed: !(flag && inline == \"Ship [Hardcore mandatory: verify logs] now\")")
	}
	bare, marked := promoteOptionalHardcoreItem("Refactor `src/api.py` (Optional hardcore mode)")
	if !(marked && bare == "Refactor `src/api.py` [Hardcore mandatory]") {
		t.Fatal("assert failed: !(marked && bare == \"Refactor `src/api.py` [Hardcore mandatory]\")")
	}
	amount, expanded := promoteOptionalHardcoreItem("Ship (optional hardcore: $$5)")
	if !(expanded && amount == "Ship [Hardcore mandatory: $5]") {
		t.Fatal("assert failed: !(expanded && amount == \"Ship [Hardcore mandatory: $5]\")")
	}
	normal, noChange := promoteOptionalHardcoreItem("Optionally cache results")
	if !(!noChange && normal == "Optionally cache results") {
		t.Fatal("assert failed: !(!noChange && normal == \"Optionally cache results\")")
	}
}
