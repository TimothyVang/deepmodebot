package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_JobsWarm_OnlyPackagesWithoutARegistrySourceAreTheWorkspaceSOwn(t *testing.T) {
	lock := `version = 4

[[package]]
name = "serde"
version = "1"
source = "registry"

[[package]]
name = "dmb"
version = "0"
`
	if strings.Join(warmOwnPackages(lock), ",") != "dmb" {
		t.Fatal("assert failed: strings.Join(warmOwnPackages(lock), \",\") != \"dmb\"")
	}
}

func Test_JobsWarm_ABuildIsTiedToItsFolderByItsDependencyNotesOrAScriptRun(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/t/a/deps"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/t/b/run"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Write("/t/a/deps/x.d", []byte("x: src/lib.rs\n")); err != nil {
		t.Fatal(err)
	}
	if !(!warmTied(h, "/t/a") && warmTied(h, "/t/b")) {
		t.Fatal("assert failed: !(!warmTied(h, \"/t/a\") && warmTied(h, \"/t/b\"))")
	}
	if err := h.Fs.Write("/t/a/deps/y.d", []byte("# env-dep:OUT_DIR=/t\n")); err != nil {
		t.Fatal(err)
	}
	if !warmTied(h, "/t/a") {
		t.Fatal("assert failed: !warmTied(h, \"/t/a\")")
	}
}
