package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_HookGitRules_GitGuardCompilesEveryBuiltInRuleAndDistinguishesBranchExceptions(t *testing.T) {
	branches := 0
	for _, raw := range hookGitRulesValue {
		rule, err := hookGitParse(raw, true)
		if err != nil {
			t.Fatal(err)
		}
		if rule.Branch != nil {
			branches++
		}
		if rule.Requested && !(rule.Git && findRule(rule.Command, "git push origin main", 0) != nil) {
			t.Fatal("assert failed: !(rule.Git && findRule(rule.Command, \"git push origin main\", 0) != nil)")
		}
		if rule.Merged && !(rule.Git && findRule(rule.Command, "git branch -D sample", 0) != nil) {
			t.Fatal("assert failed: !(rule.Git && findRule(rule.Command, \"git branch -D sample\", 0) != nil)")
		}
	}
	if branches != 2 {
		t.Fatal("assert failed: branches != 2")
	}
	if rt.Try(hookGitParse("[", false)).Err == nil {
		t.Fatal("assert failed: rt.Try(hookGitParse(\"[\", false)).Err == nil")
	}
}
