package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_Proof_ProofWritesOnlyInsideAProjectAndRefusesLinkTargets(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/other"); err != nil {
		t.Fatal(err)
	}
	if err := proofWrite(h, "/repo/.scratch/claim.json", "/repo", "{}"); err != nil {
		t.Fatal(err)
	}
	v, err := h.Fs.ReadText("/repo/.scratch/claim.json")
	if err != nil {
		t.Fatal(err)
	}
	if v != "{}" {
		t.Fatal("assert failed: v != \"{}\"")
	}
	if rt.TryUnit(proofWrite(h, "/other/result", "/repo", "outside")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(proofWrite(h, \"/other/result\", \"/repo\", \"outside\")).Err == nil")
	}
	if err := h.Fs.Symlink("/other", "/repo/link"); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(proofWrite(h, "/repo/link/result", "/repo", "outside")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(proofWrite(h, \"/repo/link/result\", \"/repo\", \"outside\")).Err == nil")
	}
	v2, err := h.Fs.Exists("/other/result")
	if err != nil {
		t.Fatal(err)
	}
	if v2 {
		t.Fatal("assert failed: v2")
	}
}
