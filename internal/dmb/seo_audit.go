package dmb

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func seoError(rel string, rule, message string) SeoFinding {
	return SeoFinding{File: rel, Severity: "error", Rule: rule, Message: message}
}

func seoWarning(rel string, rule, message string) SeoFinding {
	return SeoFinding{File: rel, Severity: "warning", Rule: rule, Message: message}
}

func seoMetadata(text string, page *HtmlInspector) {
	if !strings.Contains(text, "export const metadata") {
		return
	}
	if len(page.Titles) == 0 {
		pattern := compileRule(`\btitle\s*:\s*['"]([^'"]+)['"]`)
		if found := findRule(pattern, text, 0); found != nil {
			page.Titles = append(page.Titles, rt.Trim(found.Groups[1]))
		}
	}
	var described bool
	found := false
	for _, meta := range page.Metas {
		v, _ := meta.Get("name")
		if rt.AsciiLower(v) == "description" {
			described = true
			found = true
			break
		}
	}
	if !found {
		described = false
	}
	if !described {
		pattern2 := compileRule(`\bdescription\s*:\s*['"]([^'"]+)['"]`)
		if found2 := findRule(pattern2, text, 0); found2 != nil {
			var meta2 rt.Map[string, string]
			meta2.Insert("name", "description")
			meta2.Insert("content", rt.Trim(found2.Groups[1]))
			page.Metas = append(page.Metas, meta2)
		}
	}
	if findRule(compileRule(`\bopenGraph\s*:\s*\{`), text, 0) != nil {
		for _, key := range []string{"og:title", "og:description", "og:image"} {
			var meta2 rt.Map[string, string]
			meta2.Insert("property", key)
			meta2.Insert("content", "metadata.openGraph")
			page.Metas = append(page.Metas, meta2)
		}
	}
}

func seoTitle(page HtmlInspector, rel string, out *[]SeoFinding) {
	if !page.HasLang {
		*out = append(*out, seoError(rel, "html-lang", "<html> is missing a non-empty lang attribute"))
	}
	if len(page.Titles) == 0 || page.Titles[0] == "" {
		*out = append(*out, seoError(rel, "title-missing", "Missing or empty <title>"))
	} else {
		n := utf8.RuneCountInString(page.Titles[0])
		if n < 15 || n > 70 {
			*out = append(*out, seoWarning(rel, "title-length", "<title> length is "+strconv.Itoa(n)+" chars (aim for 30-60)"))
		}
	}
}

func seoCanonical(page HtmlInspector, rel string, out *[]SeoFinding) {
	if len(page.Canonicals) == 0 {
		*out = append(*out, seoWarning(rel, "canonical-missing", "Missing <link rel='canonical'>"))
	} else if len(page.Canonicals) > 1 || !strings.HasPrefix(page.Canonicals[0], "https://") && !strings.HasPrefix(page.Canonicals[0], "http://") {
		var names []string
		for _, url := range page.Canonicals {
			names = append(names, jsonx.Encode(url))
		}
		*out = append(*out, seoError(rel, "canonical-invalid", "Invalid or duplicate canonical URL(s): ["+strings.Join(names, ", ")+"]"))
	}
}

func seoHead(page HtmlInspector, rel string, out *[]SeoFinding) {
	seoTitle(page, rel, out)
	var description *string
	viewport := false
	var props rt.Map[string, string]
	for _, meta := range page.Metas {
		v, _ := meta.Get("name")
		name := rt.AsciiLower(v)
		if name == "viewport" {
			viewport = true
		}
		if name == "description" && description == nil {
			if found := meta.Lookup("content"); found != nil {
				description = new(rt.Trim(*found))
			}
		}
		v2, v3 := meta.Get("property")
		if result := rt.TryOK(v2, v3, rt.NotFound{}); result.Err == nil {
			v5 := rt.AsciiLower(result.Value)
			v4, _ := meta.Get("content")
			props.Insert(v5, rt.Trim(v4))
		}
	}
	desc := rt.Or(description, "")
	if desc == "" {
		*out = append(*out, seoError(rel, "meta-description", "Missing or empty <meta name='description'>"))
	} else {
		n := utf8.RuneCountInString(desc)
		if n < 50 || n > 170 {
			*out = append(*out, seoWarning(rel, "meta-description-length", "Meta description is "+strconv.Itoa(n)+" chars (aim for 70-160)"))
		}
	}
	if !viewport {
		*out = append(*out, seoError(rel, "viewport", "Missing <meta name='viewport'>"))
	}
	seoCanonical(page, rel, out)
	for _, key := range []string{"og:title", "og:description", "og:image"} {
		v, _ := props.Get(key)
		if v == "" {
			*out = append(*out, seoWarning(rel, "opengraph", "Missing OpenGraph tag "+key))
		}
	}
}

func seoBody(page HtmlInspector, rel string, out *[]SeoFinding) {
	count := 0
	for _, heading := range page.Headings {
		if heading.A == 1 {
			count++
		}
	}
	if count == 0 {
		*out = append(*out, seoError(rel, "h1-missing", "No <h1> heading found"))
	} else if count > 1 {
		*out = append(*out, seoWarning(rel, "h1-multiple", "Found "+strconv.Itoa(count)+" <h1> headings; keep exactly one primary <h1>"))
	}
	previous := 0
	for _, heading2 := range page.Headings {
		if previous > 0 && heading2.A > previous+1 {
			*out = append(*out, seoWarning(rel, "heading-skip", "Heading hierarchy skips from h"+strconv.Itoa(previous)+" to h"+strconv.Itoa(heading2.A)))
			break
		}
		previous = heading2.A
	}
	if page.ImgsMissingAlt > 0 {
		*out = append(*out, seoError(rel, "img-alt", strconv.Itoa(page.ImgsMissingAlt)+" <img> element(s) missing alt attribute"))
	}
	if page.ImgsMissingDims > 0 {
		*out = append(*out, seoWarning(rel, "img-cls-dims", strconv.Itoa(page.ImgsMissingDims)+" <img> element(s) missing explicit width/height (CLS risk)"))
	}
	if page.VagueLinks > 0 {
		*out = append(*out, seoWarning(rel, "anchor-text", strconv.Itoa(page.VagueLinks)+" link(s) use non-descriptive anchor text (e.g. 'click here')"))
	}
	missing := 0
	for _, controlValue := range page.InputsNeedingLabel {
		if !controlValue.B && (controlValue.A == "" || !page.LabelFors.Has(controlValue.A)) {
			missing++
		}
	}
	if missing > 0 {
		*out = append(*out, seoWarning(rel, "agentic-form-labels", strconv.Itoa(missing)+" form control(s) lack an associated <label for> or aria-label (breaks Agentic Browsing)"))
	}
}

func seoLdItem(item jsonx.Value, rel string, number int, out *[]SeoFinding) {
	if !item.IsObject() {
		*out = append(*out, seoError(rel, "json-ld-shape", "JSON-LD block #"+strconv.Itoa(number)+" item must be an object"))
		return
	}
	var context string
	if found := item.Lookup("@context"); found != nil {
		found2 := found.AsString()
		if found2 == nil {
			found2 = new(found.Encode())
		}
		context = *found2
	} else {
		context = ""
	}
	if !strings.Contains(context, "schema.org") {
		*out = append(*out, seoError(rel, "json-ld-context", "JSON-LD block #"+strconv.Itoa(number)+" missing https://schema.org @context"))
	}
	var typed bool
	if found2 := item.Lookup("@type"); found2 != nil {
		typed = !rt.Equal(*found2, jsonx.Value{}) && !rt.Equal(found2.AsString(), new(""))
	} else {
		typed = false
	}
	var graph bool
	if found3 := item.Lookup("@graph"); found3 != nil {
		graph = !rt.Equal(*found3, jsonx.Value{})
	} else {
		graph = false
	}
	if !typed && !graph {
		*out = append(*out, seoError(rel, "json-ld-type", "JSON-LD block #"+strconv.Itoa(number)+" missing @type or @graph"))
	}
}

func seoAuditHTMLText(text, rel string) []SeoFinding {
	var out []SeoFinding
	page := seoInspectHTML(text)
	v, _ := rt.Extension(rel)
	subject := rt.AsciiLower(v)
	switch subject {
	case "jsx", "tsx", "astro":
		seoMetadata(text, &page)
	default:
	}
	seoHead(page, rel, &out)
	seoBody(page, rel, &out)
	for i := range len(page.LdBlocks) {
		raw := page.LdBlocks[i]
		var doc jsonx.Value
		subject2 := rt.Try(jsonx.Parse(raw))
		if subject2.Err == nil {
			doc = subject2.Value
		} else {
			bad := subject2.Err.(jsonx.Bad)
			out = append(out, seoError(rel, "json-ld-parse", "JSON-LD block #"+strconv.Itoa(i+1)+" failed to parse: "+seoJSONError(raw, bad)))
			continue
		}
		if doc.IsList() {
			items := doc.Items()

			for j := range len(items) {
				seoLdItem(items[j], rel, i+1, &out)
			}
		} else {
			seoLdItem(doc, rel, i+1, &out)
		}
	}
	return out
}

// Track the last significant token and its innermost container. Quoted
// punctuation belongs to the string, including escaped quotes.
type SeoJsonPrefix struct {
	Container byte
	Last      byte
	Key       bool
}

func seoAfterString(raw string, start, limit int) int {
	i := start + 1
	for i < limit {
		c := raw[i]
		i++
		if c == 34 {
			break
		}
		if c == 92 && i < limit {
			i++
		}
	}
	return i
}

func seoJSONPrefix(raw string, limit int) SeoJsonPrefix {
	var stack []byte
	key := false
	var last byte
	i := 0
	for i < limit {
		c := raw[i]
		i++
		switch c {
		case 32, 9, 10, 13:
			continue
		case 34:
			key = !(len(stack) == 0) && stack[len(stack)-1] == 123 && (last == 123 || last == 44)
			i = seoAfterString(raw, i-1, limit)
			last = c
			continue
		case 123, 91:
			stack = append(stack, c)
		case 125, 93:
			_, _ = rt.Pop(&stack)
		default:
		}
		key = false
		last = c
	}
	v, _ := rt.Pop(&stack)
	return SeoJsonPrefix{Container: v, Last: last, Key: key}
}

func seoJSONDelimiter(container byte, eof bool) string {
	switch container {
	case 123:
		if eof {
			return "EOF while parsing an object"
		}
		return "expected `,` or `}`"
	case 91:
		if eof {
			return "EOF while parsing a list"
		}
		return "expected `,` or `]`"
	default:
		return "trailing characters"
	}
}

func seoJSONLiteralEnd(raw string, at int) *int {
	var expected string
	subject := raw[at]
	switch subject {
	case 110:
		expected = "null"
	case 116:
		expected = "true"
	case 102:
		expected = "false"
	default:
		return nil
	}
	j := 0
	for j < len(expected) && at+j < len(raw) && raw[at+j] == expected[j] {
		j++
	}
	if at+j >= len(raw) {
		return nil
	}
	return new(at + j + 1)
}

func seoJSONDiagnostic(raw string, bad jsonx.Bad) *rt.Tuple2[string, int] {
	prefixValue := seoJSONPrefix(raw, bad.At)
	eof := bad.Found == jsonx.End
	var end int
	if eof {
		end = len(raw)
	} else {
		end = bad.At + 1
	}
	if prefixValue.Key {
		var v string
		if eof {
			v = "EOF while parsing an object"
		} else {
			v = "expected `:`"
		}
		return new(rt.Tuple2[string, int]{A: v, B: end})
	}
	object := prefixValue.Container == 123
	switch prefixValue.Last {
	case 44:
		var closeValue jsonx.Token
		if object {
			closeValue = jsonx.Close
		} else {
			closeValue = jsonx.CloseList
		}
		if bad.Found == closeValue {
			return new(rt.Tuple2[string, int]{A: "trailing comma", B: end})
		}
	case 0, 91, 123, 58:
	default:
		return new(rt.Tuple2[string, int]{A: seoJSONDelimiter(prefixValue.Container, eof), B: end})
	}
	if eof {
		return nil
	}
	if object && (prefixValue.Last == 123 || prefixValue.Last == 44) {
		return new(rt.Tuple2[string, int]{A: "key must be a string", B: end})
	}
	found := seoJSONLiteralEnd(raw, bad.At)
	if found == nil {
		return nil
	}
	return new(rt.Tuple2[string, int]{A: "expected ident", B: *found})
}

func seoJSONError(raw string, bad jsonx.Bad) string {
	found := seoJSONDiagnostic(raw, bad)
	if found == nil {
		return guardJSONError(raw, bad)
	}
	line := 1
	column := 0
	for i := range found.B {
		if raw[i] == 10 {
			line++
			column = 0
		} else {
			column++
		}
	}
	return found.A + " at line " + strconv.Itoa(line) + " column " + strconv.Itoa(column)
}
