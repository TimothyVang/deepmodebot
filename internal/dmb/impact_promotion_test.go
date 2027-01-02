package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ImpactPromotion_CampaignSignTestIgnoresTiesAndAccountsForTheModelFamily(t *testing.T) {
	if promotionSign(0, 0) != 1.0 {
		t.Fatal("assert failed: promotionSign(0, 0) != 1.0")
	}
	if promotionSign(5, 0) != 0.03125 {
		t.Fatal("assert failed: promotionSign(5, 0) != 0.03125")
	}
	if promotionSign(4, 1) != 0.1875 {
		t.Fatal("assert failed: promotionSign(4, 1) != 0.1875")
	}
	if promotionSign(30, 0) != 1.0/1073741824.0 {
		t.Fatal("assert failed: promotionSign(30, 0) != 1.0 / 1073741824.0")
	}
	if rt.Try(promotionSaving(PromotionPair{Baseline: ImpactMeasure{}, Candidate: ImpactMeasure{}})).Err == nil {
		t.Fatal("assert failed: rt.Try(promotionSaving(PromotionPair{Baseline: ImpactMeasure{}, Candidate: ImpactMeasure{}})).Err == nil")
	}
}
