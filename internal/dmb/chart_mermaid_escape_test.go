package dmb

import (
	"testing"
)

func Test_ChartMermaidEscape_StatechartMermaidGuardsSyntaxInsideLabelsAndTitles(t *testing.T) {
	if chartMmEscape("direction  LR [[[ C4Component", false) != "direction#32;LR #91;#91;[ C#52;Component" {
		t.Fatal("assert failed: chartMmEscape(\"direction  LR [[[ C4Component\", false) != \"direction#32;LR #91;#91;[ C#52;Component\"")
	}
	if chartMmEscape("A_B _X y_ %% <a ::", false) != "A_B #95;X y#95; #37;% #60;a #58;#58;" {
		t.Fatalf("%s", "assert failed: chartMmEscape(\"A_B _X y_ %% <a ::\", false) != \"A_B #95;X y#95; #37;% #60;a #58;#58;\"")
	}
	if chartMmEscape("x\"y", true) != "x#34;y" {
		t.Fatal("assert failed: chartMmEscape(\"x\\\"y\", true) != \"x#34;y\"")
	}
	if chartMmEscape("\t\x00", false) != "#32;" {
		t.Fatal("assert failed: chartMmEscape(\"\\t\\x00\", false) != \"#32;\"")
	}
	if chartMmEscape("ﬂ°¶ß", false) != "ﬂ#8288;#176;#182;#8288;ß" {
		t.Fatal("assert failed: chartMmEscape(\"ﬂ°¶ß\", false) != \"ﬂ#8288;#176;#182;#8288;ß\"")
	}
	if chartMmEscape("中文😀é\u0085Ω \ufeff", false) != "中文#128512;e#769; Ω #65279;" {
		t.Fatal("assert failed: chartMmEscape(\"中文😀é\\u0085Ω \\ufeff\", false) != \"中文#128512;e#769; Ω #65279;\"")
	}
	if chartMmEscape("<١ <Ω", false) != "<١ #60;Ω" {
		t.Fatal("assert failed: chartMmEscape(\"<١ <Ω\", false) != \"<١ #60;Ω\"")
	}
}
