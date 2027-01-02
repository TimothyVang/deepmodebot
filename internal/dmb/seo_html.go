package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

var vagueLinkText []string = []string{"click here", "here", "read more", "learn more", "more", "link"}

type HtmlInspector struct {
	HasLang            bool
	Titles             []string
	Metas              []rt.Map[string, string]
	Canonicals         []string
	Headings           []rt.Tuple2[int, string]
	LdBlocks           []string
	ImgsMissingAlt     int
	ImgsMissingDims    int
	VagueLinks         int
	LabelFors          rt.Set[string]
	InputsNeedingLabel []rt.Tuple2[string, bool]
}

func seoQuote(b byte) bool {
	return b == 34 || b == 39
}

func seoBracedAttr(raw string, open int) (string, int) {
	i := open + 1
	start := i
	depth := 1
	for i < len(raw) && depth > 0 {
		if raw[i] == 123 {
			depth++
		} else if raw[i] == 125 {
			depth--
		}
		i++
	}
	var end int
	if depth == 0 {
		end = i - 1
	} else {
		end = i
	}
	value := rt.Trim(raw[start:end])
	a := 0
	b := len(value)
	for a < b && seoQuote(value[a]) {
		a++
	}
	for b > a && seoQuote(value[b-1]) {
		b--
	}
	return value[a:b], i
}

func seoAttrValue(raw string, pos int) (string, int) {
	i := pos
	for i < len(raw) && rewardAsciiSpace(raw[i]) {
		i++
	}
	if i == len(raw) {
		return "", i
	}
	first := raw[i]
	if seoQuote(first) {
		i++
		start := i
		for i < len(raw) && raw[i] != first {
			i++
		}
		value := raw[start:i]
		if i < len(raw) {
			i++
		}
		return value, i
	}
	if first == 123 {
		return seoBracedAttr(raw, i)
	}
	start2 := i
	for i < len(raw) && !rewardAsciiSpace(raw[i]) && raw[i] != 62 {
		i++
	}
	return raw[start2:i], i
}

func seoParseAttrs(raw string) rt.Map[string, string] {
	var attrs rt.Map[string, string]
	i := 0
	for i < len(raw) {
		start := i
		for i < len(raw) {
			b := raw[i]
			if rewardAsciiSpace(b) || b == 61 || b == 47 || b == 62 {
				break
			}
			i++
		}
		if i == start {
			i++
			continue
		}
		name := rt.AsciiLower(raw[start:i])
		for i < len(raw) && rewardAsciiSpace(raw[i]) {
			i++
		}
		if i < len(raw) && raw[i] == 61 {
			value, next := seoAttrValue(raw, i+1)
			attrs.Insert(name, value)
			i = next
		} else {
			attrs.Insert(name, "")
		}
	}
	return attrs
}

// JSX expressions and quoted text can both contain a greater-than sign.
func seoTagEnd(text string, start int) *int {
	i := start
	var quote byte
	depth := 0
	for i < len(text) {
		b := text[i]
		if quote != 0 {
			if b == 92 && i+1 < len(text) {
				i += 2
				continue
			}
			if b == quote {
				quote = 0
			}
		} else if seoQuote(b) {
			quote = b
		} else if b == 123 {
			depth++
		} else if b == 125 && depth > 0 {
			depth--
		} else if b == 62 && depth == 0 {
			return new(i)
		}
		i++
	}
	return nil
}

type SeoCapture struct {
	InTitle  bool
	Title    string
	Level    int
	Heading  string
	InLd     bool
	Ld       string
	InAnchor bool
	Anchor   string
	Aria     string
}

func seoLinkPunctuation(b byte) bool {
	return b == 32 || b == 46 || b == 33 || b == 63 || b == 58 || b == 59
}

func seoVagueLink(raw string) bool {
	a := 0
	b := len(raw)
	for a < b && seoLinkPunctuation(raw[a]) {
		a++
	}
	for b > a && seoLinkPunctuation(raw[b-1]) {
		b--
	}
	return slices.Contains(vagueLinkText, rt.AsciiLower(raw[a:b]))
}

func seoCloseTag(tag string, capture *SeoCapture, ins *HtmlInspector) {
	switch tag {
	case "title":
		if capture.InTitle {
			capture.InTitle = false
			ins.Titles = append(ins.Titles, rt.Trim(capture.Title))
			capture.Title = ""
		}
	case "h1", "h2", "h3", "h4", "h5", "h6":
		if capture.Level > 0 {
			ins.Headings = append(ins.Headings, rt.Tuple2[int, string]{A: capture.Level, B: strings.Join(rt.Fields(capture.Heading), " ")})
			capture.Level = 0
			capture.Heading = ""
		}
	case "a":
		if capture.InAnchor {
			var label string
			if capture.Aria == "" {
				label = strings.Join(rt.Fields(capture.Anchor), " ")
			} else {
				label = capture.Aria
			}
			if seoVagueLink(label) {
				ins.VagueLinks++
			}
			capture.InAnchor = false
			capture.Anchor = ""
			capture.Aria = ""
		}
	default:
	}
}

func seoLink(attrs rt.Map[string, string], ins *HtmlInspector) {
	v, _ := attrs.Get("rel")
	for _, rel := range rt.Fields(v) {
		if rt.AsciiLower(rel) == "canonical" {
			v2, _ := attrs.Get("href")
			ins.Canonicals = append(ins.Canonicals, rt.Trim(v2))
			break
		}
	}
}

func seoInput(attrs rt.Map[string, string], ins *HtmlInspector) {
	v, ok := attrs.Get("type")
	if !ok {
		v = "text"
	}
	kind := rt.AsciiLower(v)
	switch kind {
	case "hidden", "submit", "reset", "button", "image":
	default:
		v2, _ := attrs.Get("aria-label")
		ok4 := !(rt.Trim(v2) == "")
		if !ok4 {
			v3, _ := attrs.Get("aria-labelledby")
			ok4 = !(rt.Trim(v3) == "")
		}
		labeled := ok4
		v4, _ := attrs.Get("id")
		ins.InputsNeedingLabel = append(ins.InputsNeedingLabel, rt.Tuple2[string, bool]{A: rt.Trim(v4), B: labeled})
	}
}

func seoOpenTag(inner string, capture *SeoCapture, ins *HtmlInspector) {
	paired := !strings.HasSuffix(inner, "/")
	i := 0
	for i < len(inner) && !rewardAsciiSpace(inner[i]) && inner[i] != 47 {
		i++
	}
	tag := rt.AsciiLower(inner[:i])
	attrs := seoParseAttrs(inner[i:len(inner)])
	switch tag {
	case "html":
		v, _ := attrs.Get("lang")
		if !(rt.Trim(v) == "") {
			ins.HasLang = true
		}
	case "title":
		if paired {
			capture.InTitle = true
			capture.Title = ""
		}
	case "meta":
		ins.Metas = append(ins.Metas, attrs)
	case "link":
		seoLink(attrs, ins)
	case "h1", "h2", "h3", "h4", "h5", "h6":
		if paired {
			v2, _ := rt.ParseCount(tag[1:2])
			capture.Level = v2
			capture.Heading = ""
		}
	case "script":
		if paired {
			v2, _ := attrs.Get("type")
			if rt.AsciiLower(rt.Trim(v2)) == "application/ld+json" {
				capture.InLd = true
				capture.Ld = ""
			}
		}
	case "img":
		seoCheckImage(ins, attrs)
	case "a":
		if paired {
			capture.InAnchor = true
			capture.Anchor = ""
			v3, _ := attrs.Get("aria-label")
			capture.Aria = rt.Trim(v3)
		}
	case "label":
		v3, ok := attrs.Get("for")
		if !ok {
			v4, _ := attrs.Get("htmlfor")
			v3 = v4
		}
		id := rt.Trim(v3)
		if !(id == "") {
			ins.LabelFors.Insert(id)
		}
	case "input", "select", "textarea":
		seoInput(attrs, ins)
	default:
	}
}

func seoCheckImage(ins *HtmlInspector, attrs rt.Map[string, string]) {
	if attrs.Lookup("alt") == nil {
		ins.ImgsMissingAlt++
	}
	v2, _ := attrs.Get("width")
	ok3 := rt.Trim(v2) == ""
	if !ok3 {
		v3, _ := attrs.Get("height")
		ok3 = rt.Trim(v3) == ""
	}
	if ok3 {
		ins.ImgsMissingDims++
	}
}

func seoCaptureText(rest string, capture *SeoCapture) int {
	n, ok := rt.Find(rest, "<")
	if !ok {
		n = len(rest)
	}
	chunk := rest[:n]
	if capture.InTitle {
		capture.Title += chunk
	}
	if capture.Level > 0 {
		capture.Heading += chunk
	}
	if capture.InLd {
		capture.Ld += chunk
	}
	if capture.InAnchor {
		capture.Anchor += chunk
	}
	return n
}

func seoInspectHTML(text string) HtmlInspector {
	ins := HtmlInspector{}
	capture := SeoCapture{}
	i := 0
	for i < len(text) {
		rest := text[i:len(text)]
		if text[i] != 60 {
			i += seoCaptureText(rest, &capture)
		} else if strings.HasPrefix(rest, "<!--") {
			end, ok := rt.Find(rest[4:len(rest)], "-->")
			if !ok {
				break
			}
			i += end + 7
		} else if strings.HasPrefix(rest, "<!") || strings.HasPrefix(rest, "<?") {
			end, ok := rt.Find(rest, ">")
			if !ok {
				break
			}
			i += end + 1
		} else if capture.InLd {
			if len(rest) >= 9 && rest[8] == 62 && rt.AsciiLower(rest[:9]) == "</script>" {
				capture.InLd = false
				ins.LdBlocks = append(ins.LdBlocks, capture.Ld)
				capture.Ld = ""
				i += 9
			} else {
				capture.Ld += "<"
				i++
			}
		} else {
			found := seoTagEnd(text, i+1)
			if found == nil {
				break
			}
			gt := *found
			inner := rt.Trim(text[i+1 : gt])
			i = gt + 1
			seoTag(&ins, &capture, inner)
		}
	}
	return ins
}

func seoTag(ins *HtmlInspector, capture *SeoCapture, inner string) {
	if strings.HasPrefix(inner, "/") {
		tag, _ := rt.At(rt.Fields(inner[1:len(inner)]), 0)
		seoCloseTag(rt.AsciiLower(tag), capture, ins)
	} else if !(inner == "") {
		seoOpenTag(inner, capture, ins)
	}
}
