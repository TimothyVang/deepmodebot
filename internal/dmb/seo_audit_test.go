package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_SeoAudit_SEOEnrichesOnlySupportedTemplatesFromStaticNextMetadata(t *testing.T) {
	source := "export const metadata = {title: 'A descriptive page title', description: \"A useful and detailed page description with enough characters for this test.\", openGraph: {}};\n<html lang='en'><head><meta name='viewport'><link rel='canonical' href='https://example.org/'></head><body><h1>Hello</h1></body></html>"
	if len(seoAuditHTMLText(source, "page.TSX")) != 0 {
		t.Fatal("assert failed: len(seoAuditHTMLText(source, \"page.TSX\")) != 0")
	}
	plain := seoAuditHTMLText(source, "page.html")
	if !(len(plain) == 5 && plain[0].Rule == "title-missing" && plain[1].Rule == "meta-description") {
		t.Fatal("assert failed: !(len(plain) == 5 && plain[0].Rule == \"title-missing\" && plain[1].Rule == \"meta-description\")")
	}
	duplicate := rt.Replace(source, "<head>", "<head><title>猫</title><meta name='Description' content=''>")
	hits := seoAuditHTMLText(duplicate, "page.astro")
	if !(len(hits) == 2 && hits[0].Message == "<title> length is 1 chars (aim for 30-60)") {
		t.Fatal("assert failed: !(len(hits) == 2 && hits[0].Message == \"<title> length is 1 chars (aim for 30-60)\")")
	}
	if hits[1].Rule != "meta-description" {
		t.Fatal("assert failed: hits[1].Rule != \"meta-description\"")
	}
}

func Test_SeoAudit_SEOReportsJSONLDShapeContextTypeAndSyntaxInBlockOrder(t *testing.T) {
	html := `<script type='application/ld+json'>[null,{}, {"@context":"https://schema.org","@graph":[]}]</script><script type='application/ld+json'>{bad</script>`
	hits := seoAuditHTMLText(html, "bad.html")
	n := len(hits)
	if !(n >= 4 && hits[n-4].Rule == "json-ld-shape" && hits[n-3].Rule == "json-ld-context") {
		t.Fatal("assert failed: !(n >= 4 && hits[n - 4].Rule == \"json-ld-shape\" && hits[n - 3].Rule == \"json-ld-context\")")
	}
	if !(hits[n-2].Rule == "json-ld-type" && hits[n-1].Rule == "json-ld-parse") {
		t.Fatal("assert failed: !(hits[n - 2].Rule == \"json-ld-type\" && hits[n - 1].Rule == \"json-ld-parse\")")
	}
	if hits[n-1].Message != "JSON-LD block #2 failed to parse: key must be a string at line 1 column 2" {
		t.Fatal("assert failed: hits[n - 1].Message != \"JSON-LD block #2 failed to parse: key must be a string at line 1 column 2\"")
	}
}

func Test_SeoAudit_SEOGroupsUnlabeledInputsAndReportsTheFirstHeadingGap(t *testing.T) {
	page := seoInspectHTML("<h1>A</h1><h3>B</h3><h6>C</h6><h1>D</h1><input id='a'><label for='a'>A</label><input aria-label='B'><input>")
	var findings []SeoFinding
	seoBody(page, "index.html", &findings)
	if len(findings) != 3 {
		t.Fatal("assert failed: len(findings) != 3")
	}
	if !(findings[0].Rule == "h1-multiple" && findings[1].Message == "Heading hierarchy skips from h1 to h3") {
		t.Fatal("assert failed: !(findings[0].Rule == \"h1-multiple\" && findings[1].Message == \"Heading hierarchy skips from h1 to h3\")")
	}
	if !(findings[2].Rule == "agentic-form-labels" && strings.HasPrefix(findings[2].Message, "1 form")) {
		t.Fatal("assert failed: !(findings[2].Rule == \"agentic-form-labels\" && strings.HasPrefix(findings[2].Message, \"1 form\"))")
	}
}

func Test_SeoAudit_SEOJSONLDSyntaxErrorsIncludeContainerAndPosition(t *testing.T) {
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "[1,\n]", B: "trailing comma at line 2 column 1"}, rt.Tuple2[string, string]{A: "{\"a\":1", B: "EOF while parsing an object at line 1 column 6"}, rt.Tuple2[string, string]{A: "not json", B: "expected ident at line 1 column 2"}} {
		hits := seoAuditHTMLText("<script type='application/ld+json'>"+item.A+"</script>", "bad.html")
		if !strings.HasSuffix(hits[len(hits)-1].Message, item.B) {
			t.Fatal("assert failed: !strings.HasSuffix(hits[len(hits) - 1].Message, item.B)")
		}
	}
}

func Test_SeoAudit_SEOJSONDiagnosticsDistinguishMissingDelimitersInNestedContainers(t *testing.T) {
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "{\"a\" 1}", B: "expected `:` at line 1 column 6"}, rt.Tuple2[string, string]{A: "{\"a\":1\ntrue}", B: "expected `,` or `}` at line 2 column 1"}, rt.Tuple2[string, string]{A: "[{\"k\":\"a\\\"}b\"}\nfalse]", B: "expected `,` or `]` at line 2 column 1"}, rt.Tuple2[string, string]{A: "[1", B: "EOF while parsing a list at line 1 column 2"}, rt.Tuple2[string, string]{A: "{\"a\":1,}", B: "trailing comma at line 1 column 8"}, rt.Tuple2[string, string]{A: "{} []", B: "trailing characters at line 1 column 4"}, rt.Tuple2[string, string]{A: "{\"a\":", B: "EOF while parsing a value at line 1 column 5"}} {
		result := rt.Try(jsonx.Parse(item.A))
		if result.Err == nil {
			if !false {
				t.Fatal("assert failed: !false")
			}
			continue
		}
		bad := result.Err.(jsonx.Bad)
		if seoJSONError(item.A, bad) != item.B {
			t.Fatal("assert failed: seoJSONError(item.A, bad) != item.B")
		}
	}
}
