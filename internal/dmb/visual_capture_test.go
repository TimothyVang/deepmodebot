package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_VisualCapture_VisualAssetServerConfinesStaticRequestsToTheChosenDirectory(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/site"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/site/index.html", "hello"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/other.txt", "private"); err != nil {
		t.Fatal(err)
	}
	if visualAsset(h, "/site", "GET /?v=1 HTTP/1.1") == nil {
		t.Fatal("assert failed: visualAsset(h, \"/site\", \"GET /?v=1 HTTP/1.1\") == nil")
	}
	if visualAsset(h, "/site", "GET /../other.txt HTTP/1.1") != nil {
		t.Fatal("assert failed: visualAsset(h, \"/site\", \"GET /../other.txt HTTP/1.1\") != nil")
	}
	if visualAsset(h, "/site", "GET /..\\other.txt HTTP/1.1") != nil {
		t.Fatal("assert failed: visualAsset(h, \"/site\", \"GET /..\\\\other.txt HTTP/1.1\") != nil")
	}
}
