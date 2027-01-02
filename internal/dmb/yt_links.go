package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func ytValidID(vid string) bool {
	if len(vid) != 11 {
		return false
	}
	for _, b := range []byte(vid) {
		if !rt.IsASCIIAlnum(b) && b != 95 && b != 45 {
			return false
		}
	}
	return true
}

func ytParam(url rt.URL, key string) *string {
	if url.Query == nil {
		return nil
	}
	query := *url.Query
	for _, field := range rt.Split(query, "&") {
		at, ok := rt.Find(field, "=")
		if !ok {
			continue
		}
		if percentUnquote(rt.Replace(field[:at], "+", " ")) != key {
			continue
		}
		value := percentUnquote(rt.Replace(field[at+1:], "+", " "))
		if !(value == "") && (key != "v" || ytValidID(value)) {
			return new(value)
		}
	}
	return nil
}

func ytVideoID(value string) (string, error) {
	input := rt.Trim(value)
	if ytValidID(input) {
		return input, nil
	}
	message := "Could not extract YouTube video ID from: " + value
	url, err := rt.ParseURL(input)
	if err != nil {
		return "", UsageError{Message: message}
	}
	host := rt.AsciiLower(url.Host)
	var parts []string
	for _, part := range rt.Split(url.Path, "/") {
		if !(part == "") {
			parts = append(parts, part)
		}
	}
	if (host == "youtu.be" || host == "www.youtu.be") && !(len(parts) == 0) && ytValidID(parts[0]) {
		return parts[0], nil
	}
	if strings.Contains(host, "youtube.com") {
		if found := ytParam(url, "v"); found != nil {
			return *found, nil
		}
		if len(parts) >= 2 && ciIn([]string{"shorts", "live", "embed", "v"}, parts[0]) && ytValidID(parts[1]) {
			return parts[1], nil
		}
	}
	return "", UsageError{Message: message}
}

func ytCleanEnd(raw string) string {
	n := len(raw)
loop44:
	for n > 0 {
		subject := raw[n-1]
		switch subject {
		case 46, 44, 59, 58, 33, 63, 41, 34, 39:
			n--
		default:
			break loop44
		}
	}
	return raw[:n]
}

func ytUnwrap(raw string) string {
	cleaned := ytCleanEnd(rt.Trim(raw))
	url, err := rt.ParseURL(cleaned)
	if err != nil {
		return cleaned
	}
	if strings.HasSuffix(rt.AsciiLower(url.Host), "youtube.com") && url.Path == "/redirect" {
		if found := ytParam(url, "q"); found != nil {
			return ytCleanEnd(*found)
		}
	}
	return cleaned
}

func ytHost(host string, domains []string) bool {
	for _, domain := range domains {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}

func ytCategory(link string) *string {
	url, err := rt.ParseURL(link)
	if err != nil {
		return nil
	}
	host := rt.AsciiLower(url.Host)
	path := rt.AsciiLower(url.Path)
	if host == "" || ytHost(host, []string{"youtube.com", "youtu.be", "i.ytimg.com", "yt3.ggpht.com"}) {
		return nil
	}
	if ciIn([]string{"github.com", "www.github.com", "gist.github.com", "gitlab.com"}, host) {
		return new("github")
	}
	if ytHost(host, []string{"tldraw.com", "excalidraw.com", "figma.com", "miro.com", "whimsical.com"}) {
		return new("canvas")
	}
	if ytHost(host, []string{"speakerdeck.com", "slides.com", "slideshare.net", "docs.google.com"}) || strings.HasSuffix(path, ".pdf") || strings.HasSuffix(path, ".pptx") || strings.HasSuffix(path, ".key") {
		if host == "docs.google.com" && !strings.Contains(path, "/presentation/") {
			return new("docs_or_web")
		}
		return new("slides")
	}
	if ytHost(host, []string{"arxiv.org", "openreview.net", "aclanthology.org", "semanticscholar.org", "huggingface.co"}) {
		return new("paper")
	}
	if ytHost(host, []string{"podcasts.apple.com", "open.spotify.com", "overcast.fm", "transistor.fm", "simplecast.com", "buzzsprout.com"}) {
		return new("podcast")
	}
	if ytHost(host, []string{"x.com", "twitter.com", "linkedin.com", "bsky.app", "threads.net", "discord.gg", "discord.com"}) {
		return new("social")
	}
	return new("docs_or_web")
}

func ytLinks(texts, extra []string) jsonx.Value {
	urls := slices.Clone(extra)
	link := compileRule(`https?://[^\s<>()"'\]\\]+`)
	for _, text := range texts {
		pos := 0
		for pos < len(text) {
			found := findRule(link, text, pos)
			if found == nil {
				break
			}
			urls = append(urls, found.Groups[0])
			pos = found.End
		}
	}
	var seen rt.Set[string]
	var buckets rt.Map[string, []string]
	for _, raw := range urls {
		target := ytUnwrap(raw)
		if !seen.Insert(target) {
			continue
		}
		found := ytCategory(target)
		if found == nil {
			continue
		}
		found2 := buckets.Remove(*found)
		if found2 == nil {
			found2 = new([]string{})
		}
		items := *found2
		items = append(items, target)
		buckets.Insert(*found, items)
	}
	keys := slices.Clone(buckets.Keys())
	rt.Sort(keys)
	var values []rt.Tuple2[string, jsonx.Value]
	for _, key := range keys {
		v, _ := buckets.GetClone(key)
		v2, err := jsonx.Parse(jsonx.Encode(v))
		if err != nil {
			v2 = jsonx.Value{}
		}
		values = append(values, rt.Tuple2[string, jsonx.Value]{A: key, B: v2})
	}
	return cockpitObject(values)
}
