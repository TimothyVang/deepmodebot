package dmb

import (
	"encoding/hex"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_CiIncremental_CIDependencyCacheVerifiesTheEnvelopeIdentityAndRoot(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	cache := CiDependencies{}
	digest := hex.EncodeToString(rt.SHA256([]byte("example")))
	cache.Current.Insert("pkg", CiEntry{Stamp: "local", Identity: "0:" + digest})
	ciDepSave(h, "/repo", cache)
	if !ciDepLoad(h, "/repo").Old.Has("pkg") {
		t.Fatal("assert failed: !ciDepLoad(h, \"/repo\").Old.Has(\"pkg\")")
	}
	path := nativeJoin("/repo", ciDepFile)
	raw, err := h.Fs.ReadText(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(path, rt.Replace(raw, "local", "other")); err != nil {
		t.Fatal(err)
	}
	if ciDepLoad(h, "/repo").Old.Len() != 0 {
		t.Fatal("assert failed: ciDepLoad(h, \"/repo\").Old.Len() != 0")
	}
	cache.Current.Insert("pkg", CiEntry{Stamp: "local", Identity: "0:bogus"})
	ciDepSave(h, "/repo", cache)
	if ciDepLoad(h, "/repo").Old.Len() != 0 {
		t.Fatal("assert failed: ciDepLoad(h, \"/repo\").Old.Len() != 0")
	}
	if err := h.Fs.MakeDirAll("/other/.scratch"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin("/other", ciDepFile), raw); err != nil {
		t.Fatal(err)
	}
	if ciDepLoad(h, "/other").Old.Len() != 0 {
		t.Fatal("assert failed: ciDepLoad(h, \"/other\").Old.Len() != 0")
	}
}

func Test_CiIncremental_CIWindowsAliasParserRequiresTheApplicationTagAndCompleteUTF16(t *testing.T) {
	data := []byte{27, 0, 0, 128, 16, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 67, 0, 58, 0, 92, 0, 0, 0}
	if !rt.Equal(ciAliasTarget(data), new("C:\\")) {
		t.Fatal("assert failed: !rt.Equal(ciAliasTarget(data), new(\"C:\\\\\"))")
	}
	if ciAliasTarget(data[:23]) != nil {
		t.Fatal("assert failed: ciAliasTarget(data[:23]) != nil")
	}
	data[0] = 12
	if ciAliasTarget(data) != nil {
		t.Fatal("assert failed: ciAliasTarget(data) != nil")
	}
}
