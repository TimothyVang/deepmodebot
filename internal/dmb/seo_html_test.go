package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_SeoHTML_SEOAttributeParsingKeepsIncompleteJSXAndUTF8Intact(t *testing.T) {
	v, ok := seoParseAttrs("alt={").Get("alt")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != "" {
		t.Fatal("assert failed: v != \"\"")
	}
	v2, ok2 := seoParseAttrs("alt={café").Get("alt")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2 != "café" {
		t.Fatal("assert failed: v2 != \"café\"")
	}
	attrs := seoParseAttrs("alt={\"hero\"} width={400} FLAG /data={{x: 1}}")
	v3, ok3 := attrs.Get("alt")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if v3 != "hero" {
		t.Fatal("assert failed: v3 != \"hero\"")
	}
	v4, ok4 := attrs.Get("width")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if v4 != "400" {
		t.Fatal("assert failed: v4 != \"400\"")
	}
	v5, ok5 := attrs.Get("flag")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if v5 != "" {
		t.Fatal("assert failed: v5 != \"\"")
	}
	v6, ok6 := attrs.Get("data")
	if !ok6 {
		t.Fatal(rt.NotFound{})
	}
	if v6 != "{x: 1}" {
		t.Fatal("assert failed: v6 != \"{x: 1}\"")
	}
}

func Test_SeoHTML_SEOInspectsMarkupNestedHeadingsAndStructuredDataWithoutScanningCommentedTags(t *testing.T) {
	html := "<!doctype html><HTML LANG='fr'><Title>  Café  </title><!--<title>ignore</title>-->\n<meta NAME=description content='a > b'><link rel='prev CANONICAL' href=' /home '><H2>Hello <span> world </span>!</H2><script type='Application/LD+JSON'>{\"name\":\"<img> café\"}</SCRIPT><img alt='' width={size > 0 ? size : 1} height={2}/><img>"
	ins := seoInspectHTML(html)
	if !(ins.HasLang && len(ins.Titles) == 1 && ins.Titles[0] == "Café") {
		t.Fatal("assert failed: !(ins.HasLang && len(ins.Titles) == 1 && ins.Titles[0] == \"Café\")")
	}
	v, ok := ins.Metas[0].Get("content")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !(v == "a > b" && ins.Canonicals[0] == "/home") {
		t.Fatal("assert failed: !(v == \"a > b\" && ins.Canonicals[0] == \"/home\")")
	}
	if !(ins.Headings[0].A == 2 && ins.Headings[0].B == "Hello world !") {
		t.Fatal("assert failed: !(ins.Headings[0].A == 2 && ins.Headings[0].B == \"Hello world !\")")
	}
	if ins.LdBlocks[0] != `{"name":"<img> café"}` {
		t.Fatal("assert failed: ins.LdBlocks[0] != `{\"name\":\"<img> café\"}`")
	}
	if !(ins.ImgsMissingAlt == 1 && ins.ImgsMissingDims == 1) {
		t.Fatal("assert failed: !(ins.ImgsMissingAlt == 1 && ins.ImgsMissingDims == 1)")
	}
}

func Test_SeoHTML_SEORecognizesAccessibleLinksAndFormControls(t *testing.T) {
	ins := seoInspectHTML("<a>Read <em>more</em>!</a><a aria-label='About us'>here</a><a aria-label='Link?'>docs</a><label htmlFor='email'>Mail</label><input id='email'><input type=HIDDEN><select aria-labelledby='name'></select><textarea></textarea>")
	if !(ins.VagueLinks == 2 && ins.LabelFors.Has("email")) {
		t.Fatal("assert failed: !(ins.VagueLinks == 2 && ins.LabelFors.Has(\"email\"))")
	}
	if !(len(ins.InputsNeedingLabel) == 3 && ins.InputsNeedingLabel[0].A == "email") {
		t.Fatal("assert failed: !(len(ins.InputsNeedingLabel) == 3 && ins.InputsNeedingLabel[0].A == \"email\")")
	}
	if !(!ins.InputsNeedingLabel[0].B && ins.InputsNeedingLabel[1].B && !ins.InputsNeedingLabel[2].B) {
		t.Fatal("assert failed: !(!ins.InputsNeedingLabel[0].B && ins.InputsNeedingLabel[1].B && !ins.InputsNeedingLabel[2].B)")
	}
}
