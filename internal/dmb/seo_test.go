package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_Seo_SeoSiteFilesSeparateStrictWarningsFromMissingPages(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/site"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/site/robots.txt", "User-agent: *"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/site/llms.txt", "# Title\n> Summary"); err != nil {
		t.Fatal(err)
	}
	loose := seoScan(h, "/site", false)
	if !(loose.OK && loose.Warnings == 2 && loose.HTMLFilesChecked == 0) {
		t.Fatal("assert failed: !(loose.OK && loose.Warnings == 2 && loose.HTMLFilesChecked == 0)")
	}
	if seoScan(h, "/site", true).OK {
		t.Fatal("assert failed: seoScan(h, \"/site\", true).OK")
	}
	if err := h.Fs.WriteText("/site/robots.txt", "User-agent: ClaudeBot\nSITEMAP: https://site.example/sitemap.xml"); err != nil {
		t.Fatal(err)
	}
	if !seoScan(h, "/site", true).OK {
		t.Fatal("assert failed: !seoScan(h, \"/site\", true).OK")
	}
}
