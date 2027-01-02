package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_BrandLegal_BrandLegalCreditsPreserveBytesAndAddASingleBlankSeparator(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.Write("/LICENSE", []byte{255, 13, 10}); err != nil {
		t.Fatal(err)
	}
	if err := brandAppendCredit(h, "/LICENSE", "MIT"); err != nil {
		t.Fatal(err)
	}
	bytesValue, err := h.Fs.Read("/LICENSE")
	if err != nil {
		t.Fatal(err)
	}
	expected := []byte{255, 13, 10, 10, 77, 73, 84, 10}
	if len(bytesValue) != len(expected) {
		t.Fatal("assert failed: len(bytesValue) != len(expected)")
	}
	for i := range len(expected) {
		if bytesValue[i] != expected[i] {
			t.Fatal("assert failed: bytesValue[i] != expected[i]")
		}
	}
	if err := h.Fs.WriteText("/NOTICE.md", "original"); err != nil {
		t.Fatal(err)
	}
	if err := brandAppendCredit(h, "/NOTICE.md", "note"); err != nil {
		t.Fatal(err)
	}
	v, err := h.Fs.ReadText("/NOTICE.md")
	if err != nil {
		t.Fatal(err)
	}
	if v != "original\n\nnote\n" {
		t.Fatal("assert failed: v != \"original\\n\\nnote\\n\"")
	}
	if err := brandAppendCredit(h, "/NOTICE.md", "revision"); err != nil {
		t.Fatal(err)
	}
	v2, err := h.Fs.ReadText("/NOTICE.md")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != `original

note

revision
` {
		t.Fatal("assert failed: v2 != `original\n\nnote\n\nrevision\n`")
	}
}

func Test_BrandLegal_BrandCreditsRequireBothLegalFilesAndListOnlyDistinctRenamedDirectories(t *testing.T) {
	src := BrandSpec{
		Name:           "Acme",
		DisplayName:    "Acme",
		Slug:           "acme",
		CommandName:    "go",
		MainSkillName:  "acme",
		StackSkillName: "acme-stack",
		EnvPrefix:      "ACME",
		BotTrigger:     "/review",
		Tagline:        "sample",
		Description:    "fixture",
		Author:         BrandAuthor{Name: "Sam", URL: "https://example.org/author"},
		Homepage:       "https://example.org/",
		Repo:           "example/acme",
		SupportUrl:     "https://example.org/help",
		Logo:           "logo.svg",
		Favicon:        "favicon.svg",
		Colors:         BrandColors{Primary: "#123456", Accent: "#aabbcc", Background: "#000000", Surface: "#000000", Text: "#ffffff", Muted: "#aaaaaa"},
	}
	dst := src
	dst.Name = "Demo"
	dst.DisplayName = "Demo"
	dst.Slug = "demo"
	dst.MainSkillName = "demo"
	dst.StackSkillName = "demo-stack"
	dst.Author.Name = "Alex"
	dst.Repo = "team/demo"
	original := "`plugins/acme/skills/acme/LICENSE` and `plugins/acme/skills/acme/` and `plugins/other/acme`"
	credit, notes := brandLegalNotes(src, dst, original, "2026")
	if credit != "Copyright (c) 2026 Alex (the Demo rebrand of this software)" {
		t.Fatal("assert failed: credit != \"Copyright (c) 2026 Alex (the Demo rebrand of this software)\"")
	}
	if !strings.Contains(notes, "Demo is a rebranded copy of Acme (https://github.com/example/acme)") {
		t.Fatal("assert failed: !strings.Contains(notes, \"Demo is a rebranded copy of Acme (https://github.com/example/acme)\")")
	}
	if !strings.HasSuffix(notes, "\n\n- `plugins/acme/` is `plugins/demo/` here.\n- `plugins/acme/skills/acme/` is `plugins/demo/skills/demo/` here.") {
		t.Fatal("assert failed: !strings.HasSuffix(notes, \"\\n\\n- `plugins/acme/` is `plugins/demo/` here.\\n- `plugins/acme/skills/acme/` is `plugins/demo/skills/demo/` here.\")")
	}
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	if err := h.Fs.MakeDirAll("/source"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/copy"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/source/NOTICE.md", original); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/copy/LICENSE", "upstream\n"); err != nil {
		t.Fatal(err)
	}
	if err := brandCredits(h, src, dst, "/source", "/copy"); err != nil {
		t.Fatal(err)
	}
	v, err := h.Fs.ReadText("/copy/LICENSE")
	if err != nil {
		t.Fatal(err)
	}
	if v != "upstream\n" {
		t.Fatal("assert failed: v != \"upstream\\n\"")
	}
	if err := h.Fs.WriteText("/copy/NOTICE.md", "notices\n"); err != nil {
		t.Fatal(err)
	}
	if err := brandCredits(h, src, dst, "/source", "/copy"); err != nil {
		t.Fatal(err)
	}
	v2, err := h.Fs.ReadText("/copy/LICENSE")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(v2, "upstream\n\nCopyright (c) ") {
		t.Fatal("assert failed: !strings.HasPrefix(v2, \"upstream\\n\\nCopyright (c) \")")
	}
	v3, err := h.Fs.ReadText("/copy/NOTICE.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(v3, `notices

## Demo

`) {
		t.Fatal("assert failed: !strings.HasPrefix(v3, `notices\n\n## Demo\n\n`)")
	}
	v4, err := h.Fs.ReadText("/source/NOTICE.md")
	if err != nil {
		t.Fatal(err)
	}
	if v4 != original {
		t.Fatal("assert failed: v4 != original")
	}
}
