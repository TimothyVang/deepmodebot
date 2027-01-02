package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type ArxivPaper struct {
	ID         string
	Date       string
	Published  string
	Title      string
	Authors    []string
	Categories []string
	PdfURL     string
	CodeUrls   []string
	Summary    string
}

type ArxivFeed struct {
	Feed    bool
	Entry   bool
	Author  bool
	Field   string
	Text    string
	Comment string
	Primary string
	Paper   ArxivPaper
	Papers  []ArxivPaper
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *ArxivFeed) SetDefaults() {
	v.Paper = ArxivPaper{}
}

func extractGithubUrls(texts []string) []string {
	var rules rt.Map[string, Pattern]
	rules.Insert("url", compileRule(`https://github\.com/[^\s\u{0}-\u{1f})\]>'"]+`))
	prefixValue := "https://github.com/"
	var seen rt.Set[string]
	var urls []string
	for _, text := range texts {
		for _, hit := range captures(rules, "url", text) {
			raw := gapTrimEnd(hit.Groups[0], ".,;:")
			if strings.HasSuffix(raw, ".git") {
				raw = raw[:len(raw)-4]
			}
			parts := rt.Split(raw[len(prefixValue):], "/")
			if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
				continue
			}
			url := prefixValue + parts[0] + "/" + parts[1]
			if seen.Insert(url) {
				urls = append(urls, url)
			}
		}
	}
	return urls
}

func fpFinish(state *ArxivFeed) {
	parts := rt.Split(rt.Trim(state.Paper.ID), "/")
	id := parts[len(parts)-1]
	version, _ := rt.Find(id, "v")
	if version > 0 {
		id = id[:version]
	}
	state.Paper.ID = id
	state.Paper.Published = rt.Trim(state.Paper.Published)
	state.Paper.Date = firstChars(state.Paper.Published, 10)
	state.Paper.Title = workerNorm(state.Paper.Title)
	state.Paper.PdfURL = rt.Trim(state.Paper.PdfURL)
	if state.Paper.PdfURL == "" && !(id == "") {
		state.Paper.PdfURL = "https://arxiv.org/pdf/" + id + ".pdf"
	}
	if len(state.Paper.Categories) == 0 && !(rt.Trim(state.Primary) == "") {
		state.Paper.Categories = append(state.Paper.Categories, rt.Trim(state.Primary))
	}
	state.Paper.CodeUrls = extractGithubUrls([]string{state.Paper.Summary, state.Comment})
	state.Paper.Summary = truncateChars(workerNorm(state.Paper.Summary), 220)
	state.Papers = append(state.Papers, rt.Clone(state.Paper))
	state.Paper = ArxivPaper{}
	state.Author = false
	state.Entry = false
	state.Field = ""
	state.Text = ""
	state.Comment = ""
	state.Primary = ""
}

func fpEntryTag(state *ArxivFeed, name string, attrs rt.Map[string, string], single bool) {
	if name == "category" {
		v, _ := attrs.Get("term")
		term := rt.Trim(v)
		if !(term == "") && len(state.Paper.Categories) < 4 && !slices.Contains(state.Paper.Categories, term) {
			state.Paper.Categories = append(state.Paper.Categories, term)
		}
	} else if name == "primary_category" {
		v, v2 := attrs.Get("term")
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			state.Primary = result.Value
		}
	} else if name == "link" {
		v, _ := attrs.Get("title")
		ok3 := rt.AsciiLower(v) == "pdf"
		if !ok3 {
			v2, _ := attrs.Get("type")
			ok3 = rt.AsciiLower(v2) == "application/pdf"
		}
		if ok3 {
			v3, v4 := attrs.Get("href")
			if result := rt.TryOK(v3, v4, rt.NotFound{}); result.Err == nil {
				state.Paper.PdfURL = result.Value
			}
		}
	} else if !single {
		if name == "author" {
			state.Author = true
		} else if name == "name" && state.Author || !state.Author && ciIn([]string{"id", "title", "published", "summary", "comment"}, name) {
			state.Field = name
			state.Text = ""
		}
	}
}

func fpOpen(state *ArxivFeed, name string, attrs rt.Map[string, string], single bool) error {
	if !state.Feed {
		if name != "feed" {
			return UsageError{Message: "unexpected XML root element <" + name + ">, expected <feed>"}
		}
		state.Feed = true
		return nil
	}
	if !state.Entry {
		if name == "entry" && !single {
			state.Entry = true
		}
		return nil
	}
	fpEntryTag(state, name, attrs, single)
	return nil
}

func fpClose(state *ArxivFeed, name string) {
	if !state.Entry {
		return
	}
	if name == "entry" {
		fpFinish(state)
		return
	}
	if name == "author" {
		state.Author = false
		return
	}
	if state.Field != name {
		return
	}
	switch name {
	case "name":
		author := rt.Trim(state.Text)
		if !(author == "") && len(state.Paper.Authors) < 3 {
			state.Paper.Authors = append(state.Paper.Authors, author)
		}
	case "id":
		state.Paper.ID = state.Text
	case "published":
		state.Paper.Published = state.Text
	case "title":
		state.Paper.Title = state.Text
	case "summary":
		state.Paper.Summary = state.Text
	case "comment":
		state.Comment = state.Text
	default:
	}
	state.Field = ""
	state.Text = ""
}

func fpAttrEnd(raw string, start int) (int, error) {
	i := start
	for i < len(raw) && !docXMLSpace(raw[i]) && raw[i] != 61 && raw[i] != 47 {
		i++
	}
	if i < len(raw) && raw[i] == 47 {
		return 0, UsageError{Message: "unexpected '/' in XML attribute list"}
	}
	return i, nil
}

func fpAttrValue(raw string, eq int, name, key string, attrs *rt.Map[string, string]) (int, error) {
	i := eq + 1
	for i < len(raw) && docXMLSpace(raw[i]) {
		i++
	}
	if i == len(raw) {
		return 0, UsageError{Message: "unterminated attribute value for " + name}
	}
	quote := raw[i]
	quoted := quote == 34 || quote == 39
	if quoted {
		i++
	}
	pos := i
	if quoted {
		for i < len(raw) && raw[i] != quote {
			i++
		}
		if i == len(raw) {
			return 0, UsageError{Message: "unclosed quote in attribute " + name}
		}
	} else {
		for i < len(raw) && !docXMLSpace(raw[i]) {
			i++
		}
	}
	if !attrs.Has(key) {
		attrs.Insert(key, docDecodeXMLEntities(raw[pos:i]))
	}
	if quoted {
		i++
	}
	return i, nil
}

func fpAttrs(raw string) (rt.Map[string, string], error) {
	var attrs rt.Map[string, string]
	i := 0
	for i < len(raw) {
		for i < len(raw) && docXMLSpace(raw[i]) {
			i++
		}
		if i == len(raw) {
			break
		}
		start := i
		v, err := fpAttrEnd(raw, start)
		if err != nil {
			return rt.Map[string, string]{}, err
		}
		i = v
		name := docLocalName(raw[start:i])
		key := rt.AsciiLower(name)
		for i < len(raw) && docXMLSpace(raw[i]) {
			i++
		}
		if i == len(raw) || raw[i] != 61 {
			if !(key == "") && !attrs.Has(key) {
				attrs.Insert(key, "")
			}
			if i == start {
				return rt.Map[string, string]{}, UsageError{Message: "malformed XML attribute list"}
			}
			continue
		}
		v2, err := fpAttrValue(raw, i, name, key, &attrs)
		if err != nil {
			return rt.Map[string, string]{}, err
		}
		i = v2
	}
	return attrs, nil
}

// Consume tokens directly so the response and an additional full token tree never coexist.
func fpStartTag(xml string, i int, state *ArxivFeed) (int, error) {
	end, err := docXMLTagEnd(xml, i+1)
	if err != nil {
		return 0, UsageError{Message: "unclosed XML start tag"}
	}
	inner := rt.Trim(xml[i+1 : end])
	single := strings.HasSuffix(inner, "/")
	if single {
		inner = rt.Trim(inner[:len(inner)-1])
	}
	if inner == "" {
		return 0, UsageError{Message: "empty XML tag"}
	}
	cut := 0
	for cut < len(inner) && !docXMLSpace(inner[cut]) {
		cut++
	}
	v2 := docLocalName(inner[:cut])
	v, err := fpAttrs(inner[cut:])
	if err != nil {
		return 0, err
	}
	if err := fpOpen(state, v2, v, single); err != nil {
		return 0, err
	}
	return end + 1, nil
}

func fpParse(xml string) ([]ArxivPaper, error) {
	state := ArxivFeed{Paper: ArxivPaper{}}
	i := 0
	for i < len(xml) {
		if err := fpParseNode(xml, &state, &i); err != nil {
			return nil, err
		}
	}
	if !state.Feed {
		return nil, UsageError{Message: "invalid arXiv Atom XML: missing <feed> root element"}
	}
	if state.Entry {
		return nil, UsageError{Message: "invalid arXiv Atom XML: unclosed <entry> element"}
	}
	return state.Papers, nil
}

func fpParseNode(xml string, state *ArxivFeed, i *int) error {
	if xml[*i] != 60 {
		end, ok := rt.FindFrom(xml, "<", *i)
		if !ok {
			end = len(xml)
		}
		if !(state.Field == "") {
			state.Text += docDecodeXMLEntities(xml[*i:end])
		}
		*i = end
		return nil
	}
	rest := xml[*i:]
	if strings.HasPrefix(rest, "<!--") {
		end, ok := rt.FindFrom(xml, "-->", *i+4)
		if !ok {
			return UsageError{Message: "unclosed XML comment"}
		}
		*i = end + 3
	} else if strings.HasPrefix(rest, "<![CDATA[") {
		end, ok := rt.FindFrom(xml, "]]>", *i+9)
		if !ok {
			return UsageError{Message: "unclosed CDATA section"}
		}
		if !(state.Field == "") {
			state.Text += xml[*i+9 : end]
		}
		*i = end + 3
	} else if strings.HasPrefix(rest, "<?") {
		end, ok := rt.FindFrom(xml, "?>", *i+2)
		if !ok {
			return UsageError{Message: "unclosed XML processing instruction"}
		}
		*i = end + 2
	} else if strings.HasPrefix(rest, "<!") {
		end, err := docXMLTagEnd(xml, *i+2)
		if err != nil {
			return UsageError{Message: "unclosed XML declaration"}
		}
		*i = end + 1
	} else if strings.HasPrefix(rest, "</") {
		end, ok := rt.FindFrom(xml, ">", *i+2)
		if !ok {
			return UsageError{Message: "unclosed XML end tag"}
		}
		fpClose(state, docLocalName(rt.Trim(xml[*i+2:end])))
		*i = end + 1
	} else {
		v, err := fpStartTag(xml, *i, state)
		if err != nil {
			return err
		}
		*i = v
	}
	return nil
}
