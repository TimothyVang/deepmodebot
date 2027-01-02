package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type RhDocument struct {
	URL      string
	Kind     string
	Endpoint string
	Parent   string
	Depth    int
}

type RhBody struct {
	Text  string
	Links []string
}

func rhDocument(url string) *RhDocument {
	if len(url) > 180 {
		return nil
	}
	v, v2 := strings.CutPrefix(url, "https://github.com/")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		if findRule(compileRule("^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9_][A-Za-z0-9_.-]*$"), result.Value, 0) == nil {
			return nil
		}
		key := rt.AsciiLower(result.Value)
		return new(RhDocument{URL: "https://github.com/" + key, Kind: "readme", Endpoint: "https://api.github.com/repos/" + key + "/readme"})
	}
	v3, v4 := strings.CutPrefix(url, "https://openalex.org/")
	if result2 := rt.TryOK(v3, v4, rt.NotFound{}); result2.Err == nil {
		if findRule(compileRule("^W[0-9]+$"), result2.Value, 0) == nil {
			return nil
		}
		return new(RhDocument{
			URL:      url,
			Kind:     "abstract",
			Endpoint: "https://api.openalex.org/works/" + result2.Value + "?select=id,is_retracted,abstract_inverted_index,referenced_works",
		})
	}
	for _, prefixValue := range []string{"https://arxiv.org/abs/", "https://arxiv.org/html/", "https://doi.org/10.48550/arXiv.", "https://doi.org/10.48550/arxiv."} {
		id, ok := strings.CutPrefix(url, prefixValue)
		if !ok {
			continue
		}
		if findRule(compileRule("^[0-9]{4}\\.[0-9]{4,5}(?:v[0-9]+)?$"), id, 0) == nil {
			return nil
		}
		html := "https://arxiv.org/html/" + id
		return new(RhDocument{URL: html, Kind: "article_html", Endpoint: html})
	}
	return nil
}

func rhAbstractText(index jsonx.Value) *string {
	if !index.IsObject() {
		return nil
	}
	keys := index.Keys()
	values := index.Items()
	words := rt.Filled[string](4096, "")
	size := 0
	bytesValue := 0
	for i := range len(keys) {
		value := values[i]
		if !value.IsList() {
			return nil
		}
		items := value.Items()
		for j := range len(items) {
			found := items[j].AsInt()
			if found == nil {
				return nil
			}
			pos := *found
			if pos >= len(words) || !(words[pos] == "") || keys[i] == "" {
				return nil
			}
			bytesValue += len(keys[i]) + 1
			if bytesValue > 1048576 {
				return nil
			}
			words[pos] = keys[i]
			size++
		}
	}
	ordered := slices.Clone(words[0:size])
	if slices.Contains(ordered, "") {
		return nil
	}
	return new(strings.Join(ordered, " "))
}

func rhDecodeDocument(doc RhDocument, raw string) *RhBody {
	if doc.Kind == "article_html" {
		if !strings.Contains(raw, "<article") {
			return nil
		}
		return new(RhBody{Text: rhStripHTMLTags(raw)})
	}
	data, err := jsonx.Parse(raw)
	if err != nil {
		return nil
	}
	if doc.Kind == "abstract" {
		ok2 := boardDisplay(data, "id", "") != doc.URL
		if !ok2 {
			v, _ := data.Get("is_retracted")
			ok2 = !rt.Equal(v.AsBool(), new(false))
		}
		if ok2 {
			return nil
		}
		v2, _ := data.Get("abstract_inverted_index")
		found := rhAbstractText(v2)
		if found == nil {
			return nil
		}
		text := *found
		return new(RhBody{Text: text, Links: visualStrings(data, "referenced_works")})
	}
	if boardDisplay(data, "encoding", "") != "base64" {
		return nil
	}
	content := rt.Replace(rt.Replace(boardDisplay(data, "content", ""), "\n", ""), "\r", "")
	bytesValue, err := rt.Base64Decode([]byte(content), rt.Base64Standard)
	if err != nil {
		return nil
	}
	v, err := rt.Text(bytesValue)
	if err != nil {
		return nil
	}
	return new(RhBody{Text: v})
}
