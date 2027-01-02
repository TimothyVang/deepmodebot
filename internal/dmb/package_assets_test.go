package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_PackageAssets_AssetRootsRequireMatchingPackageIdentityVersionAndPluginTree(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	pkg := "/fixture/package.json"
	if err := h.Fs.MakeDirAll("/fixture/plugins/deepmodebot"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(pkg, `{"name":"deepmodebot","version":"0.0.0"}`); err != nil {
		t.Fatal(err)
	}
	if assetsMatch(h, "/fixture") {
		t.Fatal("assert failed: assetsMatch(h, \"/fixture\")")
	}
	if err := h.Fs.WriteText(pkg, `{"name":"other","version":"`+dmbVersion+"\"}"); err != nil {
		t.Fatal(err)
	}
	if assetsMatch(h, "/fixture") {
		t.Fatal("assert failed: assetsMatch(h, \"/fixture\")")
	}
	if err := h.Fs.WriteText(pkg, `{"name":"deepmodebot","version":"`+dmbVersion+"\"}"); err != nil {
		t.Fatal(err)
	}
	if !assetsMatch(h, "/fixture") {
		t.Fatal("assert failed: !assetsMatch(h, \"/fixture\")")
	}
}
