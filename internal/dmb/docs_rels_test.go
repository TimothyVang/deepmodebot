package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_DocsRels_OOXMLRelationshipTargetsStayRelativeToTheirSourcePartOrThePackageRoot(t *testing.T) {
	var names rt.Map[string, bool]
	names.Insert("ppt/media/photo.png", true)
	names.Insert("docProps/core.xml", true)
	var findings []DocFinding
	xml := `<Relationships>
        <Relationship Target="../media/./photo.png"/>
        <Relationship Target="/docProps/core.xml"/>
        <Relationship TargetMode="ExTerNal" Target="https://example.org"/>
        <Relationship Target='#fragment'/>
        <Relationship/>
        <Relationship Target="..//media/gone.png"/>
    </Relationships>`
	docRelCheck("ppt/slides/_rels/slide1.xml.rels", xml, names, "deck.pptx", &findings)
	if len(findings) != 1 {
		t.Fatal("assert failed: len(findings) != 1")
	}
	if !(findings[0].File == "deck.pptx" && findings[0].Rule == "ooxml-broken-rel") {
		t.Fatal("assert failed: !(findings[0].File == \"deck.pptx\" && findings[0].Rule == \"ooxml-broken-rel\")")
	}
	if findings[0].Message != "ppt/slides/_rels/slide1.xml.rels references missing archive member 'ppt/media/gone.png'" {
		t.Fatal("assert failed: findings[0].Message != \"ppt/slides/_rels/slide1.xml.rels references missing archive member 'ppt/media/gone.png'\"")
	}
	docRelCheck("_rels/.rels", "<Relationship Target='../docProps/core.xml'/>", names, "deck.pptx", &findings)
	if len(findings) != 1 {
		t.Fatal("assert failed: len(findings) != 1")
	}
	docRelCheck("_rels/.rels", "<Relationships>", names, "deck.pptx", &findings)
	if !(len(findings) == 2 && findings[1].Rule == "ooxml-xml-parse") {
		t.Fatal("assert failed: !(len(findings) == 2 && findings[1].Rule == \"ooxml-xml-parse\")")
	}
	if !strings.HasPrefix(findings[1].Message, "_rels/.rels: ") {
		t.Fatal("assert failed: !strings.HasPrefix(findings[1].Message, \"_rels/.rels: \")")
	}
}
