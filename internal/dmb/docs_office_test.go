package dmb

import (
	"strings"
	"testing"
)

func Test_DocsOffice_PowerPointFiltersSlidePathsAndJoinsRunsWithinEachShape(t *testing.T) {
	if !(docSlideName("ppt/slides/slide12.xml") && docSlideName("ppt/slides/slide٣.xml")) {
		t.Fatal("assert failed: !(docSlideName(\"ppt/slides/slide12.xml\") && docSlideName(\"ppt/slides/slide٣.xml\"))")
	}
	if !(!docSlideName("ppt/slides/slide.xml") && !docSlideName("ppt/slides/slide1.xml.rels")) {
		t.Fatal("assert failed: !(!docSlideName(\"ppt/slides/slide.xml\") && !docSlideName(\"ppt/slides/slide1.xml.rels\"))")
	}
	if !(!docSlideName("ppt/slides/slideA.xml") && !docSlideName("ppt/slides/Slide1.xml")) {
		t.Fatal("assert failed: !(!docSlideName(\"ppt/slides/slideA.xml\") && !docSlideName(\"ppt/slides/Slide1.xml\"))")
	}
	var rows []DocFinding
	slide := "ppt/slides/slide1.xml"
	root, err := docParseXML("<p:sld><p:sp><a:t>Hello   {</a:t><a:t>{CLIENT}}</a:t></p:sp></p:sld>")
	if err != nil {
		t.Fatal(err)
	}
	docSlide(root, slide, "deck.pptx", &rows)
	if !(len(rows) == 1 && rows[0].Rule == "pptx-unfilled-placeholder") {
		t.Fatal("assert failed: !(len(rows) == 1 && rows[0].Rule == \"pptx-unfilled-placeholder\")")
	}
	if rows[0].Message != "ppt/slides/slide1.xml still contains template token in 'Hello {{CLIENT}}'" {
		t.Fatal("assert failed: rows[0].Message != \"ppt/slides/slide1.xml still contains template token in 'Hello {{CLIENT}}'\"")
	}
	v, err := docParseXML("<sld><t>outside a shape</t></sld>")
	if err != nil {
		t.Fatal(err)
	}
	docSlide(v, slide, "deck.pptx", &rows)
	if !(len(rows) == 2 && rows[1].Rule == "pptx-blank-slide") {
		t.Fatal("assert failed: !(len(rows) == 2 && rows[1].Rule == \"pptx-blank-slide\")")
	}
	var prefixValue strings.Builder
	for range 60 {
		prefixValue.WriteString("é")
	}
	long, err := docParseXML("<sld><sp><t>" + prefixValue.String() + " {{name}}</t></sp></sld>")
	if err != nil {
		t.Fatal(err)
	}
	docSlide(long, slide, "deck.pptx", &rows)
	if rows[2].Message != "ppt/slides/slide1.xml still contains template token in '"+prefixValue.String()+"'" {
		t.Fatal("assert failed: rows[2].Message != \"ppt/slides/slide1.xml still contains template token in '\" + prefixValue.String() + \"'\"")
	}
}

func Test_DocsOffice_PowerPointDensityCountsWordsAcrossShapesAndExcludesThe140WordBoundary(t *testing.T) {
	var text strings.Builder
	for range 140 {
		text.WriteString("word ")
	}
	var rows []DocFinding
	v, err := docParseXML("<sld><sp><t>" + text.String() + "</t></sp></sld>")
	if err != nil {
		t.Fatal(err)
	}
	docSlide(v, "s", "deck", &rows)
	if len(rows) != 0 {
		t.Fatal("assert failed: len(rows) != 0")
	}
	v2, err := docParseXML("<sld><sp><t>" + text.String() + "</t></sp><sp><t>last</t></sp></sld>")
	if err != nil {
		t.Fatal(err)
	}
	docSlide(v2, "s", "deck", &rows)
	if !(len(rows) == 1 && rows[0].Message == "s has 141 words (>140 risk text overflow)") {
		t.Fatal("assert failed: !(len(rows) == 1 && rows[0].Message == \"s has 141 words (>140 risk text overflow)\")")
	}
}

func Test_DocsOffice_WordCountsParagraphsSeparatesRunsAndWarnsOnWhitespaceOnlyText(t *testing.T) {
	var rows []DocFinding
	visible, err := docParseXML("<w:body><w:p><w:t>{</w:t><w:t>{name}}</w:t></w:p><w:p/></w:body>")
	if err != nil {
		t.Fatal(err)
	}
	if !(docWordBody(visible, "file", &rows) == 2 && len(rows) == 0) {
		t.Fatal("assert failed: !(docWordBody(visible, \"file\", &rows) == 2 && len(rows) == 0)")
	}
	token, err := docParseXML("<body><p><t>{{name</t><t>}}</t></p></body>")
	if err != nil {
		t.Fatal(err)
	}
	if !(docWordBody(token, "file", &rows) == 1 && rows[0].Rule == "docx-unfilled-placeholder") {
		t.Fatal("assert failed: !(docWordBody(token, \"file\", &rows) == 1 && rows[0].Rule == \"docx-unfilled-placeholder\")")
	}
	blank, err := docParseXML("<body><p><t>  </t></p></body>")
	if err != nil {
		t.Fatal(err)
	}
	if !(docWordBody(blank, "file", &rows) == 1 && rows[1].Rule == "docx-empty-text") {
		t.Fatal("assert failed: !(docWordBody(blank, \"file\", &rows) == 1 && rows[1].Rule == \"docx-empty-text\")")
	}
}
