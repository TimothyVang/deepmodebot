package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_BrandScan_BrandScanChecksEveryCompleteJSONLDScriptAndReportsParsePositions(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/copy/docs"); err != nil {
		t.Fatal(err)
	}
	if err := brandCheckLd(h, "/copy"); err != nil {
		t.Fatal(err)
	}
	valid := `<script type="application/ld+json">
{"name":"A"}
</script>`
	if err := h.Fs.WriteText("/copy/docs/index.html", valid+"<script>invalid</script>"); err != nil {
		t.Fatal(err)
	}
	if err := brandCheckLd(h, "/copy"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/copy/docs/index.html", valid+"<script type=\"application/ld+json\">[1,\n]</script>"); err != nil {
		t.Fatal(err)
	}
	result := rt.TryUnit(brandCheckLd(h, "/copy"))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	failure, ok := result.Err.(DbError)
	if !ok {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if failure.Message != "docs/index.html: JSON-LD block does not parse: trailing comma at line 2 column 1" {
		t.Fatal("assert failed: failure.Message != \"docs/index.html: JSON-LD block does not parse: trailing comma at line 2 column 1\"")
	}
}

func Test_BrandScan_BrandScanMatchesWholeSourceFormsAndReportsNamesBeforeClaimsWhilePreservingLegalContentAndEvidence(t *testing.T) {
	src := BrandSpec{
		Name:           "Acme",
		DisplayName:    "Acme Pro",
		Slug:           "acme",
		CommandName:    "go",
		MainSkillName:  "acme",
		StackSkillName: "acme-stack",
		EnvPrefix:      "ACME",
		BotTrigger:     "/review",
		Tagline:        "sample",
		Description:    "fixture",
		Author:         BrandAuthor{Name: "Sam Jones", URL: "https://example.org/author"},
		Homepage:       "https://example.org/",
		Repo:           "old-owner/acme",
		SupportUrl:     "https://example.org/help",
		Logo:           "logo.svg",
		Favicon:        "favicon.svg",
		Colors:         BrandColors{Primary: "#123456", Accent: "#aabbcc", Background: "#000000", Surface: "#000000", Text: "#ffffff", Muted: "#aaaaaa"},
	}
	forms := brandForms(src)
	if !rt.Equal(brandScanHit("prefix.ACME_PRO!", forms), new("ACME_PRO")) {
		t.Fatal("assert failed: !rt.Equal(brandScanHit(\"prefix.ACME_PRO!\", forms), new(\"ACME_PRO\"))")
	}
	if !rt.Equal(brandScanHit("aCmeStack", forms), new("aCmeStack")) {
		t.Fatal("assert failed: !rt.Equal(brandScanHit(\"aCmeStack\", forms), new(\"aCmeStack\"))")
	}
	if brandScanHit("catacme acme2 old--owner sam.jones", forms) != nil {
		t.Fatal("assert failed: brandScanHit(\"catacme acme2 old--owner sam.jones\", forms) != nil")
	}
	if !rt.Equal(brandScanHit("Sam-Jones/old-owner", forms), new("Sam-Jones")) {
		t.Fatal("assert failed: !rt.Equal(brandScanHit(\"Sam-Jones/old-owner\", forms), new(\"Sam-Jones\"))")
	}
	if !(brandLegal("src/License.txt") && brandLegal("NOTICE.md") && !brandLegal("NOTICE/other.md")) {
		t.Fatal("assert failed: !(brandLegal(\"src/License.txt\") && brandLegal(\"NOTICE.md\") && !brandLegal(\"NOTICE/other.md\"))")
	}
	dst := src
	dst.Name = "Demo"
	dst.DisplayName = "Demo"
	dst.Slug = "demo"
	dst.MainSkillName = "demo"
	dst.StackSkillName = "demo-stack"
	dst.EnvPrefix = "DEMO"
	dst.Repo = "new-owner/demo"
	dst.Author.Name = "New author"
	if err := brandValidateDst(src, dst); err != nil {
		t.Fatal(err)
	}
	dst.Author.URL = "https://example.org/OldOwner"
	result := rt.TryUnit(brandValidateDst(src, dst))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	failure, ok := result.Err.(DbError)
	if !ok {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if failure.Message != "author.url \"https://example.org/OldOwner\" still contains the source name" {
		t.Fatal("assert failed: failure.Message != \"author.url \\\"https://example.org/OldOwner\\\" still contains the source name\"")
	}
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/copy/docs/evidence"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/copy/docs/evidence/acme.md", "Acme"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/copy/NOTICE-acme.txt", "Acme PR #19"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/copy/about.MD", "PR 19\nold_owner ACME\nreal terminal recording\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/copy/source.rs", "PR #19\nSam Jones"); err != nil {
		t.Fatal(err)
	}
	hits := brandLeftovers(h, "/copy", src)
	if len(hits) != 5 {
		t.Fatal("assert failed: len(hits) != 5")
	}
	if hits[0] != "NOTICE-acme.txt: name in path" {
		t.Fatal("assert failed: hits[0] != \"NOTICE-acme.txt: name in path\"")
	}
	if hits[1] != "about.MD:2: \"old_owner\"" {
		t.Fatal("assert failed: hits[1] != \"about.MD:2: \\\"old_owner\\\"\"")
	}
	if hits[2] != "about.MD:1: claims a real run this copy has not made" {
		t.Fatal("assert failed: hits[2] != \"about.MD:1: claims a real run this copy has not made\"")
	}
	if hits[3] != "about.MD:3: claims a real run this copy has not made" {
		t.Fatal("assert failed: hits[3] != \"about.MD:3: claims a real run this copy has not made\"")
	}
	if hits[4] != "source.rs:2: \"Sam Jones\"" {
		t.Fatal("assert failed: hits[4] != \"source.rs:2: \\\"Sam Jones\\\"\"")
	}
}
