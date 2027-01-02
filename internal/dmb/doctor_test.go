package dmb

import (
	"slices"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_Doctor_DoctorRequiresToolchainsOnlyForTheCheckedProjectSManifests(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/native/blood"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(doctorRequired(h, "/repo"), ",") != "dmb,git,node" {
		t.Fatal("assert failed: strings.Join(doctorRequired(h, \"/repo\"), \",\") != \"dmb,git,node\"")
	}
	if err := h.Fs.WriteText("/repo/native/blood/parity.test.mjs", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/native/blood/package.blood", ""); err != nil {
		t.Fatal(err)
	}
	if strings.Join(doctorRequired(h, "/repo"), ",") != "dmb,git,node,blood" {
		t.Fatal("assert failed: strings.Join(doctorRequired(h, \"/repo\"), \",\") != \"dmb,git,node,blood\"")
	}
	if strings.Join(doctorRequired(h, "/repo/native/blood"), ",") != "dmb,git,node,blood" {
		t.Fatal("assert failed: strings.Join(doctorRequired(h, \"/repo/native/blood\"), \",\") != \"dmb,git,node,blood\"")
	}
	if err := h.Fs.WriteText("/repo/Cargo.toml", ""); err != nil {
		t.Fatal(err)
	}
	if strings.Join(doctorRequired(h, "/repo"), ",") != "dmb,git,node,blood,cargo" {
		t.Fatal("assert failed: strings.Join(doctorRequired(h, \"/repo\"), \",\") != \"dmb,git,node,blood,cargo\"")
	}
	if err := h.Fs.MakeDirAll("/rust"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/rust/Cargo.toml", ""); err != nil {
		t.Fatal(err)
	}
	if strings.Join(doctorRequired(h, "/rust"), ",") != "dmb,git,node,cargo" {
		t.Fatal("assert failed: strings.Join(doctorRequired(h, \"/rust\"), \",\") != \"dmb,git,node,cargo\"")
	}
}

func Test_Doctor_StandaloneAndEmbeddedBloodPackagesNeedNodeOnlyForJavaScriptTooling(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/app/native/blood"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/app/native/blood/package.blood", ""); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{"/app", "/app/native/blood"} {
		if strings.Join(doctorRequired(h, root), ",") != "dmb,git,blood" {
			t.Fatal("assert failed: strings.Join(doctorRequired(h, root), \",\") != \"dmb,git,blood\"")
		}
	}
	if err := h.Fs.WriteText("/app/package.json", "{}"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(doctorRequired(h, "/app"), ",") != "dmb,git,node,blood" {
		t.Fatal("assert failed: strings.Join(doctorRequired(h, \"/app\"), \",\") != \"dmb,git,node,blood\"")
	}
	if err := h.Fs.MakeDirAll("/app/native/blood/test"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/app/native/blood/test/cli.js", ""); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(doctorRequired(h, "/app/native/blood"), "node") {
		t.Fatal("assert failed: !slices.Contains(doctorRequired(h, \"/app/native/blood\"), \"node\")")
	}
}
