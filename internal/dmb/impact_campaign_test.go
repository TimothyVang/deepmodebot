package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ImpactCampaign_CampaignGroupsPredeclareModelOrderAndRejectDuplicateIdentities(t *testing.T) {
	cfg, err := campaignConfig([]string{"campaign", "--plan-only", "--pool=a", "--history=b", "--id=test", "--model=a/b", "--model=c/d", "--cycles=3"})
	if err != nil {
		t.Fatal(err)
	}
	groups, err := campaignGroups(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(groups) == 3 && groups[2][1] == "test-c3-m1") {
		t.Fatal("assert failed: !(len(groups) == 3 && groups[2][1] == \"test-c3-m1\")")
	}
	cfg.Models = append(cfg.Models, "a/b")
	if rt.Try(campaignGroups(cfg)).Err == nil {
		t.Fatal("assert failed: rt.Try(campaignGroups(cfg)).Err == nil")
	}
	if rt.Try(campaignConfig([]string{"holdout", "--pool=a", "--history=b"})).Err == nil {
		t.Fatal("assert failed: rt.Try(campaignConfig([]string{\"holdout\", \"--pool=a\", \"--history=b\"})).Err == nil")
	}
	if rt.Try(campaignConfig([]string{"campaign", "--pool=a", "--history=b"})).Err == nil {
		t.Fatal("assert failed: rt.Try(campaignConfig([]string{\"campaign\", \"--pool=a\", \"--history=b\"})).Err == nil")
	}
	if rt.Try(campaignConfig([]string{"campaign", "--pool=a", "--history=b", "--plan-only", "--allow-model-runs"})).Err == nil {
		t.Fatal("assert failed: rt.Try(campaignConfig([]string{\"campaign\", \"--pool=a\", \"--history=b\", \"--plan-only\", \"--allow-model-runs\"})).Err == nil")
	}
	if !(!campaignModel("no-provider") && !campaignModel("a/model name")) {
		t.Fatal("assert failed: !(!campaignModel(\"no-provider\") && !campaignModel(\"a/model name\"))")
	}
}
