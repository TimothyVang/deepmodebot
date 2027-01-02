package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_LoopLog_LoopBudgetsPreferTheLastStructuredTotalAndUseTextAsFallback(t *testing.T) {
	if !rt.Equal(loopExtractCostUsdFromLog(`spent: 3.4
{"cost_usd":1,"total_cost_usd":2.03}
Total cost: 4`), new(float64(2.03))) {
		t.Fatal("assert failed: !rt.Equal(loopExtractCostUsdFromLog(`spent: 3.4\n{\"cost_usd\":1,\"total_cost_usd\":2.03}\nTotal cost: 4`), new(float64(2.03)))")
	}
	if !rt.Equal(loopExtractCostUsdFromLog("Spent = 0.2"), new(float64(0.2))) {
		t.Fatal("assert failed: !rt.Equal(loopExtractCostUsdFromLog(\"Spent = 0.2\"), new(float64(0.2)))")
	}
	if loopExtractCostUsdFromLog("completed: 3") != nil {
		t.Fatal("assert failed: loopExtractCostUsdFromLog(\"completed: 3\") != nil")
	}
}

func Test_LoopLog_LoopStallKeysPreserveFailuresWhileNormalizingDurationsAndDates(t *testing.T) {
	first := "\x1b[31mFailed\x1b[0m 2024-01-02T10:58:41Z in 4.3s at 0xabcdef"
	if loopNormalizeStallOutput(first) != "Failed # in # at #" {
		t.Fatal("assert failed: loopNormalizeStallOutput(first) != \"Failed # in # at #\"")
	}
}
