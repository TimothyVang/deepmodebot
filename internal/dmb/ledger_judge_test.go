package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LedgerJudge_SealedJudgeAcceptsASingleMatchingAssistantAndExcludesToolCalls(t *testing.T) {
	event := "{\"type\":\"message_end\",\"message\":{\"role\":\"assistant\",\"provider\":\"fixture\",\"model\":\"reviewer\",\"stopReason\":\"stop\",\"credentialId\":\"fixture-id\",\"content\":[{\"type\":\"text\",\"text\":\"```json\\n{\"},{\"type\":\"text\",\"text\":\"}\\n```\"}]}}"
	body, id, err := ledgerParseSealedNdjson("ignored\n"+event, "fixture/reviewer:high")
	if err != nil {
		t.Fatal(err)
	}
	if !(body == "{}" && id == "fixture-id") {
		t.Fatal("assert failed: !(body == \"{}\" && id == \"fixture-id\")")
	}
	_, runner, err := ledgerParseSealedNdjson(rt.Replace(event, "fixture-id", ""), "@default")
	if err != nil {
		t.Fatal(err)
	}
	if runner != "verified-runner" {
		t.Fatal("assert failed: runner != \"verified-runner\"")
	}
	if rt.Try2(ledgerParseSealedNdjson(event, "fixture/other")).Err == nil {
		t.Fatal("assert failed: rt.Try2(ledgerParseSealedNdjson(event, \"fixture/other\")).Err == nil")
	}
	for _, bad := range []string{event + "\n" + event, "{\"type\":\"tool_execution_start\"}\n" + event, rt.Replace(event, "\"text\"", "\"toolCall\""), rt.Replace(event, "\"stop\"", "\"length\"")} {
		if rt.Try2(ledgerParseSealedNdjson(bad, "@default")).Err == nil {
			t.Fatal("assert failed: rt.Try2(ledgerParseSealedNdjson(bad, \"@default\")).Err == nil")
		}
	}
}

func Test_LedgerJudge_SealedVerdictBindsAllImagesAndFallsBackToRejectOnMissingSafetyEvidence(t *testing.T) {
	payload := `{"schema_version":1,"artifact_sha256":"locked","vision_available":true,"verdict":"approve","open_p0_p1":0,"is_primitive_or_shortcut":false,"reference_observations":[{"ref":"ref.png"}],"render_observations":[{"render":"render.png"}],"goal_match_notes":"A substantive comment on the locked goal.","shortcut_audit":"No shortcut is present in the rendering."}`
	refs := []string{"ref.png"}
	renders := []string{"render.png"}
	v, err := ledgerValidateJudgeJSON(payload, "locked", refs, renders)
	if err != nil {
		t.Fatal(err)
	}
	if v.Verdict != "approve" {
		t.Fatal("assert failed: v.Verdict != \"approve\"")
	}
	for _, bad := range []string{rt.Replace(payload, ":0", ":1"), rt.Replace(payload, ":0", ":null"), rt.Replace(payload, ":false", ":true"), rt.Replace(payload, ":false", ":null")} {
		v2, err := ledgerValidateJudgeJSON(bad, "locked", refs, renders)
		if err != nil {
			t.Fatal(err)
		}
		if v2.Verdict != "reject" {
			t.Fatal("assert failed: v2.Verdict != \"reject\"")
		}
	}
	for _, bad2 := range []string{"{}", rt.Replace(payload, "locked", "other"), rt.Replace(payload, ":true", ":false"), rt.Replace(payload, "render.png", "other.png"), rt.Replace(payload, "ref.png", "other.png"), rt.Replace(payload, "No shortcut is present in the rendering.", "short")} {
		if rt.Try(ledgerValidateJudgeJSON(bad2, "locked", refs, renders)).Err == nil {
			t.Fatal("assert failed: rt.Try(ledgerValidateJudgeJSON(bad2, \"locked\", refs, renders)).Err == nil")
		}
	}
}

func Test_LedgerJudge_SealedTranscriptCopiesAreRehashedInsideTheStateDirectory(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	if err := h.Fs.MakeDirAll("/repo/state"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/transcript", "evidence"); err != nil {
		t.Fatal(err)
	}
	raw, stored, digest, err := ledgerTranscript(h, "/repo/state", "/repo/transcript")
	if err != nil {
		t.Fatal(err)
	}
	if !(raw == "evidence" && strings.HasPrefix(stored, "state:judge-")) {
		t.Fatal("assert failed: !(raw == \"evidence\" && strings.HasPrefix(stored, \"state:judge-\"))")
	}
	path, sha, err := ledgerHashStateOrRepoFile(h, "/repo", "/repo/state", stored)
	if err != nil {
		t.Fatal(err)
	}
	if sha != digest {
		t.Fatal("assert failed: sha != digest")
	}
	if err := h.Fs.WriteText(path, "changed"); err != nil {
		t.Fatal(err)
	}
	_, updated, err := ledgerHashStateOrRepoFile(h, "/repo", "/repo/state", stored)
	if err != nil {
		t.Fatal(err)
	}
	if updated == digest {
		t.Fatal("assert failed: updated == digest")
	}
	if rt.Try2(ledgerHashStateOrRepoFile(h, "/repo", "/repo/state", "state:../transcript")).Err == nil {
		t.Fatal("assert failed: rt.Try2(ledgerHashStateOrRepoFile(h, \"/repo\", \"/repo/state\", \"state:../transcript\")).Err == nil")
	}
}
