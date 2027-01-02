package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ImpactWorkflowCLI_AppWorkflowRequiresTargetConsentAndBoundedPositiveTimeouts(t *testing.T) {
	if rt.Try(appFlags([]string{"fuzz", "--target", "desktop"})).Err == nil {
		t.Fatal("assert failed: rt.Try(appFlags([]string{\"fuzz\", \"--target\", \"desktop\"})).Err == nil")
	}
	if rt.Try(appFlags([]string{"fuzz", "--target", "desktop", "--allow-disposable-targets", "--replay", "a", "--subject", "b"})).Err == nil {
		t.Fatal("assert failed: rt.Try(appFlags([]string{\"fuzz\", \"--target\", \"desktop\", \"--allow-disposable-targets\", \"--replay\", \"a\", \"--subject\", \"b\"})).Err == nil")
	}
	for _, arg := range []string{"0", "-1", "inf", "NaN", "junk"} {
		if rt.Try(appDuration(arg, 1000.0)).Err == nil {
			t.Fatal("assert failed: rt.Try(appDuration(arg, 1000.0)).Err == nil")
		}
	}
	v, err := appDuration("0.0001", 1000.0)
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
}
