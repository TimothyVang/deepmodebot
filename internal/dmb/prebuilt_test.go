package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_Prebuilt_ReleaseMarkersAndFilenamesAreCheckedIndependentlyOfTheBuildHost(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if prebuiltName("win32-x64") != "dmb.exe" {
		t.Fatal("assert failed: prebuiltName(\"win32-x64\") != \"dmb.exe\"")
	}
	if prebuiltName("darwin-arm64") != "dmb" {
		t.Fatal("assert failed: prebuiltName(\"darwin-arm64\") != \"dmb\"")
	}
	if prebuiltName("linux-x64") != "dmb" {
		t.Fatal("assert failed: prebuiltName(\"linux-x64\") != \"dmb\"")
	}
	if err := h.Fs.MakeDirAll("/pkg"); err != nil {
		t.Fatal(err)
	}
	if rt.Try(prebuiltVersion(h, "/pkg")).Err == nil {
		t.Fatal("assert failed: rt.Try(prebuiltVersion(h, \"/pkg\")).Err == nil")
	}
	if err := h.Fs.WriteText("/pkg/package.json", `{"version":"1.2.3"}`); err != nil {
		t.Fatal(err)
	}
	v, err := prebuiltVersion(h, "/pkg")
	if err != nil {
		t.Fatal(err)
	}
	if v != "1.2.3" {
		t.Fatal("assert failed: v != \"1.2.3\"")
	}
	if err := h.Fs.WriteText("/pkg/dmb", "deepmodebot-runtime:rust"); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(prebuiltMarker(h, "/pkg/dmb", "linux-x64")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(prebuiltMarker(h, \"/pkg/dmb\", \"linux-x64\")).Err == nil")
	}
	if err := h.Fs.WriteText("/pkg/dmb", "prefix deepmodebot-runtime:go"); err != nil {
		t.Fatal(err)
	}
	if err := prebuiltMarker(h, "/pkg/dmb", "linux-x64"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/pkg/dmb", "/pkg/linked"); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(prebuiltMarker(h, "/pkg/linked", "linux-x64")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(prebuiltMarker(h, \"/pkg/linked\", \"linux-x64\")).Err == nil")
	}
}

func Test_Prebuilt_ReleasePlanChecksExactVersionsAndRefusesInvalidRegistryAndWorkflowMetadata(t *testing.T) {
	v, err := prebuiltPlan("1.2.3", `["1.2.2","1.2.3"]`)
	if err != nil {
		t.Fatal(err)
	}
	if v != "version=1.2.3\npublish=false" {
		t.Fatal("assert failed: v != \"version=1.2.3\\npublish=false\"")
	}
	v2, err := prebuiltPlan("1.2.3", `["1.2.30","1.2.3-rc.1"]`)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "version=1.2.3\npublish=true" {
		t.Fatal("assert failed: v2 != \"version=1.2.3\\npublish=true\"")
	}
	v3, err := prebuiltPlan("1.2.3-rc.1+ci.7", "[]")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "version=1.2.3-rc.1+ci.7\npublish=true" {
		t.Fatal("assert failed: v3 != \"version=1.2.3-rc.1+ci.7\\npublish=true\"")
	}
	for _, raw := range []string{"", "{}", "null", "\"1.2.3\"", "[\"1.2.3\",null]"} {
		if rt.Try(prebuiltPlan("1.2.3", raw)).Err == nil {
			t.Fatal("assert failed: rt.Try(prebuiltPlan(\"1.2.3\", raw)).Err == nil")
		}
	}
	for _, bad := range []string{"1.2.3\npublish=true", "1.2.3\n", "1.2", "1.2.3-", "1.2.3+", "v1.2.3"} {
		if rt.Try(prebuiltPlan(bad, "[]")).Err == nil {
			t.Fatal("assert failed: rt.Try(prebuiltPlan(bad, \"[]\")).Err == nil")
		}
	}
}
