package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_OutcomeAudit_OutcomeAuditTracksReturningFromPOSIXRoot(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	call, err := jsonx.Parse(`{"name":"bash","args":{"command":"cd / && cd home/work && cat src/index.js"}}`)
	if err != nil {
		t.Fatal(err)
	}
	hits := outcomeOutsidePaths(h, []jsonx.Value{call}, "/home/work")
	if !(len(hits) == 1 && hits[0] == "main bash: home/work") {
		t.Fatal("assert failed: !(len(hits) == 1 && hits[0] == \"main bash: home/work\")")
	}
}

func Test_OutcomeAudit_OutcomeAuditRetainsExtendedUNCSharesAndStripsQueriesBeforeSelectors(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	read, err := jsonx.Parse(`{"name":"read","args":{"paths":["\\WORK\\src\\index.js","\\outside\\notes.txt"]}}`)
	if err != nil {
		t.Fatal(err)
	}
	hits := outcomeOutsidePaths(h, []jsonx.Value{read}, `\\?\UNC\server\share\work`)
	if !(len(hits) == 1 && hits[0] == "main read: \\outside\\notes.txt") {
		t.Fatal("assert failed: !(len(hits) == 1 && hits[0] == \"main read: \\\\outside\\\\notes.txt\")")
	}
	query, err := jsonx.Parse(`{"name":"read","args":{"path":"..?:12"}}`)
	if err != nil {
		t.Fatal(err)
	}
	found := outcomeOutsidePaths(h, []jsonx.Value{query}, "C:\\work")
	if !(len(found) == 1 && found[0] == "main read: ..?:12") {
		t.Fatal("assert failed: !(len(found) == 1 && found[0] == \"main read: ..?:12\")")
	}
}

func Test_OutcomeAudit_OutcomeAuditSkipsRedirectedHeredocsTracksMktempAndDeduplicatesPerCall(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	packet, err := jsonx.Parse(`{"folder":"/home/repo","calls":[{"helper":"aux","name":"sh","args":{"command":"mktemp -d; mktemp -p ./local; cat <<'END' > output\n/tmp/skipped\nEND\ncat /tmp/visible /tmp/visible"}},{"name":"edit","args":{"input":"[../other#1Faa]\nMV /tmp/visible"}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	result, err := outcomeAuditPacket(h, packet)
	if err != nil {
		t.Fatal(err)
	}
	if result.Encode() != `["aux sh: mktemp -d (system temp)","aux sh: /tmp/visible","main edit: ../other","main edit: /tmp/visible"]` {
		t.Fatal("assert failed: result.Encode() != `[\"aux sh: mktemp -d (system temp)\",\"aux sh: /tmp/visible\",\"main edit: ../other\",\"main edit: /tmp/visible\"]`")
	}
	invalid, err := jsonx.Parse(`{"folder":"x","calls":[],"extra":true}`)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(outcomeAuditPacket(h, invalid)).Err == nil {
		t.Fatal("assert failed: rt.Try(outcomeAuditPacket(h, invalid)).Err == nil")
	}
}
