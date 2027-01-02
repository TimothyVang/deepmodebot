package dmb

import (
	"testing"
)

func Test_GenUI_SurfaceEscapesDataSeparatelyFromTitleAndPreservesLiteralTemplateTokens(t *testing.T) {
	html, err := genHTML("<title>__PAGE_TITLE__</title>__A2UI_JSON__", "__A2UI_JSON__<&", "</script>__PAGE_TITLE__")
	if err != nil {
		t.Fatal(err)
	}
	if html != "<title>__A2UI_JSON__&lt;&amp;</title>\\u003c/script>__PAGE_TITLE__" {
		t.Fatal("assert failed: html != \"<title>__A2UI_JSON__&lt;&amp;</title>\\\\u003c/script>__PAGE_TITLE__\"")
	}
	if genUri("C:\\a b\\c#d") != "file:///C:/a%20b/c%23d" {
		t.Fatalf("%s", "assert failed: genUri(\"C:\\\\a b\\\\c#d\") != \"file:///C:/a%20b/c%23d\"")
	}
}
