package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_OutcomeRuntime_LocalImageIdentityMustMatchTheRequestedLinuxImage(t *testing.T) {
	id := "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	data := `{"Id":"` + id + `","Os":"linux"}`
	v, err := outcomeImageIdentity("test", data)
	if err != nil {
		t.Fatal(err)
	}
	if v != id+"\n" {
		t.Fatal("assert failed: v != id + \"\\n\"")
	}
	if rt.Try(outcomeImageIdentity(rt.Replace(id, "0", "1"), data)).Err == nil {
		t.Fatal("assert failed: rt.Try(outcomeImageIdentity(rt.Replace(id, \"0\", \"1\"), data)).Err == nil")
	}
	if rt.Try(outcomeImageIdentity(id, rt.Replace(data, "linux", "windows"))).Err == nil {
		t.Fatal("assert failed: rt.Try(outcomeImageIdentity(id, rt.Replace(data, \"linux\", \"windows\"))).Err == nil")
	}
}
