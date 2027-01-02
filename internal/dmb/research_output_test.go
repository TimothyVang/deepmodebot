package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

func Test_ResearchOutput_ResearchTextSuppressesEmptySectionsAndPreservesTheTerminalNewline(t *testing.T) {
	out, err := jsonx.Parse(`{"sources_requested":["one"],"hits":[],"cache_hits":0,"guard_quarantined":0}`)
	if err != nil {
		t.Fatal(err)
	}
	if rhText(out) != "dmb-net research: 0 hit(s) (0 peer-reviewed, 0 retracted) from 0/1 sources\n" {
		t.Fatal("assert failed: rhText(out) != \"dmb-net research: 0 hit(s) (0 peer-reviewed, 0 retracted) from 0/1 sources\\n\"")
	}
}

func Test_ResearchOutput_ResearchTextPreservesZeroCitesRetractionsAndOrderedDiagnostics(t *testing.T) {
	out, err := jsonx.Parse(`{
        "total_hits":2,"peer_reviewed_hits":1,"retracted_hits":1,
        "sources_succeeded":["a","b"],"sources_requested":["a","b","c"],
        "resolved_universities":[{"name":"East"},{"name":"West"}],
        "hits":[{"source":"a","year":2023,"citations":0,"evidence_hint":"survey","retracted":true,
                 "title":"Report","institutions":["A","B","C"],"url":"one"},
                {"source":"b","title":"Article","evidence_hint":"news","url":"two"}],
        "route_reason":"mixed","cache_hits":2,"cached_sources":["b","a"],"guard_quarantined":1,
        "quarantined_hits":[{"source":"a","id":"abc","rules":["one","two"]}],
        "warnings":["check data"],"source_errors":[{"source":"c","error":"no results"}]
    }`)
	if err != nil {
		t.Fatal(err)
	}
	lines := []string{"dmb-net research: 2 hit(s) (1 peer-reviewed, 1 retracted) from 2/3 sources", "  Universities: East, West", "  [a | 2023 | survey | cites:0 [RETRACTED]] Report [A, B] — one", "  [b | n.d. | news] Article — two", "  Route: mixed", "  Cache hits: 2 (b, a)", "  Guard quarantined: 1 hit(s)", "    ! quarantined [a abc]: one, two", "  ! warning: check data", "  ! source error [c]: no results", ""}
	if rhText(out) != strings.Join(lines, "\n") {
		t.Fatal("assert failed: rhText(out) != strings.Join(lines, \"\\n\")")
	}
}
