package dmb

import (
	"encoding/binary"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_InstallStage_StagingAcceptsOnlyExplicitlyTaggedAndDigestVerifiedGoPrebuilts(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	root := "/fixture"
	target := "example"
	manifest := nativeJoin(root, "prebuilt/manifest.json")
	binaryValue := nativeJoin(root, "prebuilt/example/dmb"+sys.ExeSuffix)
	if err := h.Fs.MakeDirAll(nativeJoin(root, "prebuilt/example")); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(binaryValue, "fixture bytes"); err != nil {
		t.Fatal(err)
	}
	digest, err := installExecutableFingerprint(h, binaryValue)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(manifest, `{"version":"1.0.0","runtime":"rust"}`); err != nil {
		t.Fatal(err)
	}
	v, err := installPrebuilt(h, root, "1.0.0", target)
	if err != nil {
		t.Fatal(err)
	}
	if v != nil {
		t.Fatal("assert failed: v != nil")
	}
	if rt.Try(installGoSource(h, root)).Err == nil {
		t.Fatal("assert failed: rt.Try(installGoSource(h, root)).Err == nil")
	}
	body := `{"version":"1.0.0","runtime":"go","sha256":{"example":"` + digest + "\"}}"
	if err := h.Fs.WriteText(manifest, body); err != nil {
		t.Fatal(err)
	}
	v2, err := installPrebuilt(h, root, "1.0.0", target)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v2, new(binaryValue)) {
		t.Fatal("assert failed: !rt.Equal(v2, new(binaryValue))")
	}
	if rt.Try(installPrebuilt(h, root, "1.0.1", target)).Err == nil {
		t.Fatal("assert failed: rt.Try(installGoPrebuilt(h, root, \"1.0.1\", target)).Err == nil")
	}
	if err := h.Fs.WriteText(binaryValue, "different bytes"); err != nil {
		t.Fatal(err)
	}
	result := rt.Try(installPrebuilt(h, root, "1.0.0", target))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "prebuilt integrity check failed") {
		t.Fatal("assert failed: !(ok && failure.Message == \"prebuilt integrity check failed\")")
	}
}

func Test_InstallStage_StagingValidatesPackageIdentityAndRejectsLinkedGoSourceManifests(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	root := nativeJoin("/stage", "node_modules/deepmodebot")
	entry := nativeJoin(root, "cmd/dmb")
	meta := nativeJoin(root, "package.json")
	if err := h.Fs.MakeDirAll(nativeJoin(root, "plugins/deepmodebot")); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll(entry); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(meta, `{"name":"other","version":"1.2.0"}`); err != nil {
		t.Fatal(err)
	}
	if rt.Try(installStagePackage(h, "/stage", "1.2.0")).Err == nil {
		t.Fatal("assert failed: rt.Try(installStagePackage(h, \"/stage\", \"1.2.0\")).Err == nil")
	}
	if err := h.Fs.WriteText(meta, `{"name":"deepmodebot","version":"1.2.0"}`); err != nil {
		t.Fatal(err)
	}
	v, err := installStagePackage(h, "/stage", "1.2.0")
	if err != nil {
		t.Fatal(err)
	}
	if v != root {
		t.Fatal("assert failed: v != root")
	}
	path := nativeJoin(root, "go.mod")
	if err := h.Fs.WriteText(path, "module example"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(entry, "main.go"), "package main"); err != nil {
		t.Fatal(err)
	}
	v2, err := installGoSource(h, root)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != root {
		t.Fatal("assert failed: v2 != root")
	}
	if err := h.Fs.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink(meta, path); err != nil {
		t.Fatal(err)
	}
	if rt.Try(installGoSource(h, root)).Err == nil {
		t.Fatal("assert failed: rt.Try(installGoSource(h, root)).Err == nil")
	}
}

func Test_InstallStage_WindowsTargetFallbackValidatesThePESignatureAndMachine(t *testing.T) {
	bytesValue := rulesBytes("MZ")
	if installWindowsX64(bytesValue) {
		t.Fatal("assert failed: installWindowsX64(bytesValue)")
	}
	for i := 2; i < 60; i++ {
		bytesValue = append(bytesValue, 0)
	}
	bytesValue = binary.LittleEndian.AppendUint32(bytesValue, 64)
	bytesValue = binary.LittleEndian.AppendUint32(bytesValue, 0x4550)
	if installWindowsX64(bytesValue) {
		t.Fatal("assert failed: installWindowsX64(bytesValue)")
	}
	bytesValue = binary.LittleEndian.AppendUint32(bytesValue, 0x8664)
	if !installWindowsX64(bytesValue) {
		t.Fatal("assert failed: !installWindowsX64(bytesValue)")
	}
	rt.PutUint32At(bytesValue, 68, 0xaa64)
	if installWindowsX64(bytesValue) {
		t.Fatal("assert failed: installWindowsX64(bytesValue)")
	}
	rt.PutUint32At(bytesValue, 60, 0xffffffff)
	if installWindowsX64(bytesValue) {
		t.Fatal("assert failed: installWindowsX64(bytesValue)")
	}
}
