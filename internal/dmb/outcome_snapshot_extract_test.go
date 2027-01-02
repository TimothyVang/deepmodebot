package dmb

import (
	"encoding/hex"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_OutcomeSnapshotExtract_SkillArchiveRejectsLinksTraversalDuplicateWritesAndVerifiesBinaryContentHashes(t *testing.T) {
	if rt.Try(outcomeSkillMember("root/../x", "root/", 8)).Err == nil {
		t.Fatal("assert failed: rt.Try(outcomeSkillMember(\"root/../x\", \"root/\", 8)).Err == nil")
	}
	if rt.Try(outcomeSkillMember("root/link", "root/", 10)).Err == nil {
		t.Fatal("assert failed: rt.Try(outcomeSkillMember(\"root/link\", \"root/\", 10)).Err == nil")
	}
	if rt.Try(outcomeSkillMember("wrong/x", "root/", 8)).Err == nil {
		t.Fatal("assert failed: rt.Try(outcomeSkillMember(\"wrong/x\", \"root/\", 8)).Err == nil")
	}
	v, err := outcomeSkillMember("root/tool/SKILL.md", "root/", 8)
	if err != nil {
		t.Fatal(err)
	}
	if v != "tool/SKILL.md" {
		t.Fatal("assert failed: v != \"tool/SKILL.md\"")
	}
	h := &Host{}
	h.Fs = sys.NewMemFs()
	zip := "504B030414000000000015129B5DC8444956050000000500000001000000613C6F6B2F3E"
	zip += "504B030414000000080015129B5DC844495607000000050000000100000062B3C9CFD6B70300"
	zip += "504B0102140014000000000015129B5DC8444956050000000500000001000000000000000000000000000000000061"
	zip += "504B0102140014000000080015129B5DC8444956070000000500000001000000000000000000000000002400000062"
	zip += "504B050600000000020002005E0000004A0000000000"
	archive, err := rt.HexDecode(zip)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/project"); err != nil {
		t.Fatal(err)
	}
	hashes, err := workflowExtractSkills(h, "/project", "", archive, "", "", ".omp/skills")
	if err != nil {
		t.Fatal(err)
	}
	v2, ok := hashes.Get("a")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v2 != hex.EncodeToString(rt.SHA256([]byte("<ok/>"))) {
		t.Fatal("assert failed: v2 != hex.EncodeToString(rt.SHA256([]byte(\"<ok/>\")))")
	}
	v3, ok2 := hashes.Get("b")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	v4, ok3 := hashes.Get("a")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if v3 != v4 {
		t.Fatal("assert failed: v3 != v4")
	}
	v5, err := h.Fs.ReadText("/project/.omp/skills/a")
	if err != nil {
		t.Fatal(err)
	}
	if v5 != "<ok/>" {
		t.Fatal("assert failed: v5 != \"<ok/>\"")
	}
	if rt.Try(workflowExtractSkills(h, "/project", "", archive, "", "", ".omp/skills")).Err == nil {
		t.Fatal("assert failed: rt.Try(workflowExtractSkills(h, \"/project\", \"\", archive, \"\", \"\", \".omp/skills\")).Err == nil")
	}
	archive[31] = 0
	if rt.Try(workflowExtractSkills(h, "/other", "", archive, "", "", ".omp/skills")).Err == nil {
		t.Fatal("assert failed: rt.Try(workflowExtractSkills(h, \"/other\", \"\", archive, \"\", \"\", \".omp/skills\")).Err == nil")
	}
}
