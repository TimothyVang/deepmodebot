package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_DocsXML_XMLTraversalPreservesSiblingOrder(t *testing.T) {
	root := XmlNode{LocalName: "body", Attrs: rt.Map[string, string]{}}
	root.Children = append(root.Children, XmlNode{LocalName: "t", Attrs: rt.Map[string, string]{}, Text: "one"})
	root.Children = append(root.Children, XmlNode{LocalName: "t", Attrs: rt.Map[string, string]{}, Text: "two"})
	if docText(root, "t") != "onetwo" {
		t.Fatal("assert failed: docText(root, \"t\") != \"onetwo\"")
	}
	if len(docNodes(root, "t")) != 2 {
		t.Fatal("assert failed: len(docNodes(root, \"t\")) != 2")
	}
	if docChild(root, "t") == nil {
		t.Fatal("assert failed: docChild(root, \"t\") == nil")
	}
}

func Test_DocsXML_XMLTraversalDecodesLocalNamesAttributesAndCDATAInDocumentOrder(t *testing.T) {
	xml := "<?xml version='1.0'?><w:doc xmlns:w='ns'><w:t r:id=\"a&gt;b\">a&amp;<!--x--><![CDATA[<raw>]]>&#x3bb;</w:t><x:t>&#65;</x:t><w:br/></w:doc>"
	root, err := docParseXML(xml)
	if err != nil {
		t.Fatal(err)
	}
	if !(root.LocalName == "doc" && len(root.Children) == 3) {
		t.Fatal("assert failed: !(root.LocalName == \"doc\" && len(root.Children) == 3)")
	}
	v, ok := root.Children[0].Attrs.Get("id")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != "a>b" {
		t.Fatal("assert failed: v != \"a>b\"")
	}
	if docText(root, "t") != "a&<raw>λA" {
		t.Fatal("assert failed: docText(root, \"t\") != \"a&<raw>λA\"")
	}
	if docDecodeXMLEntities("&amp;lt;&quot;&apos;&#xD800;&#1114112;&broken") != "&lt;\"'&#xD800;&#1114112;&broken" {
		t.Fatal("assert failed: docDecodeXMLEntities(\"&amp;lt;&quot;&apos;&#xD800;&#1114112;&broken\") != \"&lt;\\\"'&#xD800;&#1114112;&broken\"")
	}
}

func Test_DocsXML_XMLTraversalRejectsMismatchedNamesAndExcessiveNesting(t *testing.T) {
	if rt.Try(docParseXML("<a:t></b:t>")).Err == nil {
		t.Fatal("assert failed: rt.Try(docParseXML(\"<a:t></b:t>\")).Err == nil")
	}
	if rt.Try(docParseXML("<tag x=3/>")).Err == nil {
		t.Fatal("assert failed: rt.Try(docParseXML(\"<tag x=3/>\")).Err == nil")
	}
	if rt.Try(docParseXML("<a><!--")).Err == nil {
		t.Fatal("assert failed: rt.Try(docParseXML(\"<a><!--\")).Err == nil")
	}
	if rt.Try(docParseXML("<a></a></a>")).Err == nil {
		t.Fatal("assert failed: rt.Try(docParseXML(\"<a></a></a>\")).Err == nil")
	}
	var deep strings.Builder
	for range 256 {
		deep.WriteString("<a>")
	}
	var errorValue string
	subject := rt.Try(docParseXML(deep.String() + "<x/>"))
	if subject.Err != nil {
		e := subject.Err.(UsageError)

		errorValue = e.Message
	} else {
		errorValue = ""
	}
	if errorValue != "XML element nesting depth exceeds maximum (256)" {
		t.Fatal("assert failed: errorValue != \"XML element nesting depth exceeds maximum (256)\"")
	}
}
