package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_RewardContract_RewardContractsCheckBothImmutableSectionsAndReportMissingOrMalformedLocks(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	dir := "/repo/.scratch/reward-guard/example"
	if err := h.Fs.MakeDirAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(dir+"/reward-guard.db", ""); err != nil {
		t.Fatal(err)
	}
	missing := rewardContracts(h, "/repo")
	if !(len(missing) == 1 && strings.Contains(missing[0].Message, "was deleted")) {
		t.Fatal("assert failed: !(len(missing) == 1 && strings.Contains(missing[0].Message, \"was deleted\"))")
	}
	if err := h.Fs.WriteText(dir+"/contract-lock.json", "{"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rewardContracts(h, "/repo")[0].Message, "malformed JSON") {
		t.Fatal("assert failed: !strings.Contains(rewardContracts(h, \"/repo\")[0].Message, \"malformed JSON\")")
	}
	hash := "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	if err := h.Fs.WriteText("/repo/gate", "abc"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/ref", "abc"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(dir+"/contract-lock.json", `{"gates":{"gate":"`+hash+`"},"references":{"ref":"`+hash+`","other":false}}`); err != nil {
		t.Fatal(err)
	}
	if len(rewardContracts(h, "/repo")) != 0 {
		t.Fatal("assert failed: len(rewardContracts(h, \"/repo\")) != 0")
	}
	if err := h.Fs.WriteText("/repo/gate", "edited"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/ref", "modified"); err != nil {
		t.Fatal(err)
	}
	changed := rewardContracts(h, "/repo")
	if len(changed) != 2 {
		t.Fatal("assert failed: len(changed) != 2")
	}
	if !(changed[0].File == "gate" && changed[1].File == "ref") {
		t.Fatal("assert failed: !(changed[0].File == \"gate\" && changed[1].File == \"ref\")")
	}
	if !(strings.Contains(changed[0].Message, "ba7816bf8f") && changed[0].Severity == "P0") {
		t.Fatal("assert failed: !(strings.Contains(changed[0].Message, \"ba7816bf8f\") && changed[0].Severity == \"P0\")")
	}
}
