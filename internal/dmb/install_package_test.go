package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_InstallPackage_InstallerHashesEveryRuntimeFileRegardlessOfCacheIgnores(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	root := "/app"
	dir := nativeJoin(root, "plugins/deepmodebot")
	if err := h.Fs.MakeDirAll(dir); err != nil {
		t.Fatal(err)
	}
	if installPackageValid(h, root) {
		t.Fatal("assert failed: installPackageValid(h, root)")
	}
	if err := h.Fs.WriteText(nativeJoin(root, "package.json"), `{"version":"1.2.3"}`); err != nil {
		t.Fatal(err)
	}
	if !installPackageValid(h, root) {
		t.Fatal("assert failed: !installPackageValid(h, root)")
	}
	if installPkgVersion(h, root) != "1.2.3" {
		t.Fatal("assert failed: installPkgVersion(h, root) != \"1.2.3\"")
	}
	before, err := installRuntimeFingerprint(h, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(dir, "bun.lock"), "entry"); err != nil {
		t.Fatal(err)
	}
	v, err := installRuntimeFingerprint(h, root)
	if err != nil {
		t.Fatal(err)
	}
	if v == before {
		t.Fatal("assert failed: v == before")
	}
}
