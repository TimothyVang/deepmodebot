package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_InstallCLI_PrebuiltInstallationOnlyAcceptsItsDedicatedSwitch(t *testing.T) {
	h := &Host{}
	h.Stdio = sys.NullStdio()
	v, err := installOptions(h, "build-native", []string{"--prebuilt"})
	if err != nil {
		t.Fatal(err)
	}
	if v == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !v.Prebuilt {
		t.Fatal("assert failed: !v.Prebuilt")
	}
	v2, err := installOptions(h, "build-native", []string{})
	if err != nil {
		t.Fatal(err)
	}
	if v2 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if v2.Prebuilt {
		t.Fatal("assert failed: v2.Prebuilt")
	}
	if rt.Try(installOptions(h, "build-native", []string{"--prebuilt", "--prebuilt"})).Err == nil {
		t.Fatal("assert failed: rt.Try(installOptions(h, \"build-native\", []string{\"--prebuilt\", \"--prebuilt\"})).Err == nil")
	}
	if rt.Try(installOptions(h, "build-native", []string{"--quiet"})).Err == nil {
		t.Fatal("assert failed: rt.Try(installOptions(h, \"build-native\", []string{\"--quiet\"})).Err == nil")
	}
	if rt.Try(installOptions(h, "setup", []string{"--prebuilt"})).Err == nil {
		t.Fatal("assert failed: rt.Try(installOptions(h, \"setup\", []string{\"--prebuilt\"})).Err == nil")
	}
}
