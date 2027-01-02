package dmb

import (
	"slices"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_E2eRehearsalVerdict_RehearsalWorkflowChecksLockedEvidenceRoundLimitsAndApprovalResetUsingInMemorySQLite(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Clock = sys.FixedClock()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/ref.md", "original"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/demo.webm", "clip bytes"); err != nil {
		t.Fatal(err)
	}
	p, err := e2eRehPaths(h, "/repo", " D.E-M_O ")
	if err != nil {
		t.Fatal(err)
	}
	if p.Slug != "de-m_o" {
		t.Fatal("assert failed: p.Slug != \"de-m_o\"")
	}
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := e2eRehSchema(db); err != nil {
		t.Fatal(err)
	}
	init, err := e2eRehArgs([]string{"init", "--slug", p.Slug, "--app", "App", "--intent", "Run demo", "--beats", "open, close", "--max-rounds", "1", "--references", "ref.md", "--required-producer", "studio"})
	if err != nil {
		t.Fatal(err)
	}
	approval, err := e2eRehArgs([]string{"approve", "--slug", p.Slug, "--note", "Approved by user"})
	if err != nil {
		t.Fatal(err)
	}
	record, err := e2eRehArgs([]string{"record-run", "--slug", p.Slug, "--video", "demo.webm", "--duration-sec", "2.5", "--beats-covered", "close,open", "--auto-gate-ok", "--watched-full-video", "--video-notes", "The complete flow has no cuts or visual jumps.", "--critic-verdict", "approve", "--provenance-receipt", "studio:job-77", "--compared-references", "ref.md"})
	if err != nil {
		t.Fatal(err)
	}
	check, err := e2eRehArgs([]string{"verdict", "--slug", p.Slug, "--strict"})
	if err != nil {
		t.Fatal(err)
	}
	v, err := e2eRehAction(h, db, p, check)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(visualStrings(v, "failed_gates"), "workflow-not-initialized") {
		t.Fatal("assert failed: !slices.Contains(visualStrings(v, \"failed_gates\"), \"workflow-not-initialized\")")
	}
	if _, err := e2eRehAction(h, db, p, init); err != nil {
		t.Fatal(err)
	}
	before, err := e2eRehAction(h, db, p, check)
	if err != nil {
		t.Fatal(err)
	}
	if len(visualStrings(before, "failed_gates")) != 7 {
		t.Fatal("assert failed: len(visualStrings(before, \"failed_gates\")) != 7")
	}
	if _, err := e2eRehAction(h, db, p, approval); err != nil {
		t.Fatal(err)
	}
	result, err := e2eRehAction(h, db, p, record)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(result, "verdict", "") != "REHEARSAL_PASSED" {
		t.Fatal("assert failed: boardDisplay(result, \"verdict\", \"\") != \"REHEARSAL_PASSED\"")
	}
	v2, err := h.Fs.ReadText(p.Md)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v2, "2.5s | pass | yes | approve | 0 | PASS") {
		t.Fatal("assert failed: !strings.Contains(v2, \"2.5s | pass | yes | approve | 0 | PASS\")")
	}
	if rt.Try(e2eRehAction(h, db, p, record)).Err == nil {
		t.Fatal("assert failed: rt.Try(e2eRehAction(h, db, p, record)).Err == nil")
	}
	if err := h.Fs.WriteText("/repo/ref.md", "different"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/demo.webm", "other bytes"); err != nil {
		t.Fatal(err)
	}
	v3, err := e2eRehAction(h, db, p, check)
	if err != nil {
		t.Fatal(err)
	}
	failed := visualStrings(v3, "failed_gates")
	if strings.Join(failed, ",") != "full-e2e-video-recorded,reference-comparison-verified" {
		t.Fatal("assert failed: strings.Join(failed, \",\") != \"full-e2e-video-recorded,reference-comparison-verified\"")
	}
	if _, err := e2eRehAction(h, db, p, init); err != nil {
		t.Fatal(err)
	}
	reset, err := e2eRehAction(h, db, p, check)
	if err != nil {
		t.Fatal(err)
	}
	if !(!mcpBool(reset, "approved_by_user") && boardRenderScore(reset, "total_runs") == 0) {
		t.Fatal("assert failed: !(!mcpBool(reset, \"approved_by_user\") && boardRenderScore(reset, \"total_runs\") == 0)")
	}
}

func Test_E2eRehearsalVerdict_RehearsalFileChecksRejectEscapingPathsLinksEmptyFilesAndUnsupportedVideoTypes(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/clip.mp4", "outside"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/empty.mp4", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/f.txt", "text"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/clip.mp4", "/repo/link.mp4"); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"../clip.mp4", "empty.mp4", "f.txt", "link.mp4"} {
		if rt.Try3(e2eRehHash(h, "/repo", raw, true)).Err == nil {
			t.Fatal("assert failed: rt.Try3(e2eRehHash(h, \"/repo\", raw, true)).Err == nil")
		}
	}
	if e2eRehProvenance("mock:12345", "mock") {
		t.Fatal("assert failed: e2eRehProvenance(\"mock:12345\", \"mock\")")
	}
	if e2eRehProvenance("studio:todo", "studio") {
		t.Fatal("assert failed: e2eRehProvenance(\"studio:todo\", \"studio\")")
	}
	if !e2eRehProvenance("STUDIO:12345", "studio") {
		t.Fatal("assert failed: !e2eRehProvenance(\"STUDIO:12345\", \"studio\")")
	}
}
