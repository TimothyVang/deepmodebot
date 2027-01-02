package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type RebrandBoundary int

const (
	RebrandBoundaryAny RebrandBoundary = iota
	RebrandBoundaryNotAlnum
	RebrandBoundaryNotWordDash
	RebrandBoundaryNotWordSlashDash
	RebrandBoundaryNotWordDotTildeSlashDash
	RebrandBoundaryNotWordDotTildeSlashColonDash
	RebrandBoundaryNotWordDotDash
	RebrandBoundaryNotWordColonDash
	RebrandBoundaryNotWordColonSlashDash
	RebrandBoundaryNotWord
	RebrandBoundaryLineStart
	RebrandBoundaryLineEnd
	RebrandBoundaryProseBefore
	RebrandBoundaryProseAfter
	RebrandBoundaryIdentBefore
	RebrandBoundaryIdentAfter
)

var rebrandBoundaryNames = [...]string{"Any", "NotAlnum", "NotWordDash", "NotWordSlashDash", "NotWordDotTildeSlashDash", "NotWordDotTildeSlashColonDash", "NotWordDotDash", "NotWordColonDash", "NotWordColonSlashDash", "NotWord", "LineStart", "LineEnd", "ProseBefore", "ProseAfter", "IdentBefore", "IdentAfter"}

func (v RebrandBoundary) String() string      { return "RebrandBoundary." + rebrandBoundaryNames[v] }
func (v RebrandBoundary) EnumNames() []string { return rebrandBoundaryNames[:] }

type RebrandEncoding int

const (
	RebrandEncodingPlain RebrandEncoding = iota
	RebrandEncodingHtml
	RebrandEncodingJson
)

var rebrandEncodingNames = [...]string{"Plain", "Html", "Json"}

func (v RebrandEncoding) String() string      { return "RebrandEncoding." + rebrandEncodingNames[v] }
func (v RebrandEncoding) EnumNames() []string { return rebrandEncodingNames[:] }

type RebrandRule struct {
	Old         string
	Replacement string
	HTML        string
	JSON        string
	Before      RebrandBoundary
	After       RebrandBoundary
	Prose       bool
	Order       int
}

type Rebrand struct {
	Src     BrandSpec
	Dst     BrandSpec
	Rules   []RebrandRule
	Initial [][]int
	Vowels  []string
}

func rebrandBefore(boundary RebrandBoundary, text string, i int) bool {
	if i == 0 {
		return !(boundary == RebrandBoundaryIdentBefore)
	}
	c := text[i-1]
	alnum := rt.IsASCIIAlnum(c)
	word := alnum || c == 95
	switch boundary {
	case RebrandBoundaryNotAlnum:
		return !alnum
	case RebrandBoundaryNotWordDotTildeSlashDash:
		return !word && c != 46 && c != 126 && c != 47 && c != 45
	case RebrandBoundaryNotWordDotTildeSlashColonDash:
		return !word && c != 46 && c != 126 && c != 47 && c != 58 && c != 45
	case RebrandBoundaryNotWordDotDash:
		return !word && c != 46 && c != 45
	case RebrandBoundaryLineStart:
		return c == 10
	case RebrandBoundaryProseBefore:
		return c == 40 || c == 42 || c == 62 || c == 124 || c == 34 || rt.IsSpace(rt.DecodeChar(text, rt.FloorCharBoundary(text, i-1)).C)
	case RebrandBoundaryIdentBefore:
		return c == 95 && i > 1 && rt.IsASCIIAlnum(text[i-2])
	default:
		return true
	}
}

func rebrandAfter(boundary RebrandBoundary, text string, end int) bool {
	if end == len(text) {
		return !(boundary == RebrandBoundaryIdentAfter)
	}
	c := text[end]
	alnum := rt.IsASCIIAlnum(c)
	word := alnum || c == 95
	switch boundary {
	case RebrandBoundaryNotAlnum:
		return !alnum
	case RebrandBoundaryNotWordDash:
		return !word && c != 45
	case RebrandBoundaryNotWordSlashDash:
		return !word && c != 47 && c != 45
	case RebrandBoundaryNotWordColonDash:
		return !word && c != 58 && c != 45
	case RebrandBoundaryNotWordColonSlashDash:
		return !word && c != 58 && c != 47 && c != 45
	case RebrandBoundaryNotWord:
		return !word
	case RebrandBoundaryLineEnd:
		return c == 10 || c == 13
	case RebrandBoundaryProseAfter:
		if c == 46 || c == 58 {
			return end+1 == len(text) || rt.IsSpace(rt.DecodeChar(text, end+1).C)
		}
		ch := rt.DecodeChar(text, end)
		return rt.IsSpace(ch.C) || strings.Contains("'’,;)*<?!|\"", text[end:end+ch.Len])
	case RebrandBoundaryIdentAfter:
		return c == 95 && end+1 < len(text) && rt.IsASCIIAlnum(text[end+1])
	default:
		return true
	}
}

func rebrandAdd(rules *[]RebrandRule, old, replacement string, before, after RebrandBoundary) {
	prose := before == RebrandBoundaryProseBefore
	if old == "" || old == replacement && !prose {
		return
	}
	json := rt.Replace(jsonx.Encode(replacement), "<", "\\u003c")
	order := len(*rules)
	*rules = append(*rules, RebrandRule{
		Old:         old,
		Replacement: replacement,
		HTML:        brandEscape(replacement),
		JSON:        json[1 : len(json)-1],
		Before:      before,
		After:       after,
		Prose:       prose,
		Order:       order,
	})
}

func rebrandBare(url string) string {
	start, ok := rt.Find(url, "://")
	if !ok {
		return gapTrimEnd(url, "/")
	}
	return gapTrimEnd(url[start+3:len(url)], "/")
}

func rebrandCapitalize(text string) string {
	if text == "" {
		return ""
	}
	upper := rt.AsciiUpper(text[:1])
	return upper + text[1:len(text)]
}

func rebrandVowel(name string) bool {
	if name == "" {
		return false
	}
	c := name[0]
	return c == 65 || c == 69 || c == 73 || c == 79 || c == 85 || c == 97 || c == 101 || c == 105 || c == 111 || c == 117
}

func rebrandSlugRules(rules *[]RebrandRule, src, dst BrandSpec) {
	under := rt.Replace(src.Slug, "-", "_")
	target := rt.Replace(dst.Slug, "-", "_")
	if strings.Contains(src.Slug, "-") {
		rebrandAdd(rules, under, target, RebrandBoundaryNotAlnum, RebrandBoundaryNotAlnum)
		rebrandAdd(rules, rt.Replace(src.Slug, "-", ""), rt.Replace(dst.Slug, "-", ""), RebrandBoundaryNotAlnum, RebrandBoundaryNotAlnum)
	}
	parts := rt.Split(src.Slug, "-")
	var title []string
	for _, part := range parts {
		title = append(title, rebrandCapitalize(part))
	}
	for _, separator := range []string{"-", " ", "_"} {
		joined := strings.Join(parts, separator)
		forms := []string{joined, strings.Join(title, separator), rebrandCapitalize(joined), rt.AsciiUpper(joined)}
		for _, form := range forms {
			if form == src.Slug || form == under || form == src.EnvPrefix {
				continue
			}
			if form == rt.AsciiUpper(form) {
				rebrandAdd(rules, form, rt.AsciiUpper(dst.DisplayName), RebrandBoundaryNotAlnum, RebrandBoundaryNotAlnum)
			} else {
				rebrandAdd(rules, form, dst.DisplayName, RebrandBoundaryNotAlnum, RebrandBoundaryNotAlnum)
			}
		}
	}
	for _, display := range []string{src.Name, src.DisplayName} {
		if display == src.Slug {
			continue
		}
		if display == src.DisplayName {
			rebrandAdd(rules, display, dst.DisplayName, RebrandBoundaryNotAlnum, RebrandBoundaryNotAlnum)
		} else {
			rebrandAdd(rules, display, dst.Name, RebrandBoundaryNotAlnum, RebrandBoundaryNotAlnum)
		}
	}
	rebrandAdd(rules, src.Slug, dst.Name, RebrandBoundaryProseBefore, RebrandBoundaryProseAfter)
	if !strings.Contains(src.Slug, "-") && strings.Contains(dst.Slug, "-") {
		rebrandAdd(rules, src.Slug, target, RebrandBoundaryIdentBefore, RebrandBoundaryNotAlnum)
		rebrandAdd(rules, src.Slug, target, RebrandBoundaryNotAlnum, RebrandBoundaryIdentAfter)
	}
	rebrandAdd(rules, src.Slug, dst.Slug, RebrandBoundaryNotAlnum, RebrandBoundaryNotAlnum)
}

func rebrandNew(src, dst BrandSpec) Rebrand {
	var rules []RebrandRule
	owner := rt.Split(src.Repo, "/")[0]
	nextOwner := rt.Split(dst.Repo, "/")[0]
	rebrandAdd(&rules, gapTrimEnd(src.Homepage, "/"), gapTrimEnd(dst.Homepage, "/"), RebrandBoundaryAny, RebrandBoundaryAny)
	rebrandAdd(&rules, rebrandBare(src.Homepage), rebrandBare(dst.Homepage), RebrandBoundaryAny, RebrandBoundaryAny)
	rebrandAdd(&rules, src.SupportUrl, dst.SupportUrl, RebrandBoundaryAny, RebrandBoundaryNotWordSlashDash)
	rebrandAdd(&rules, src.Author.URL, dst.Author.URL, RebrandBoundaryAny, RebrandBoundaryNotWordSlashDash)
	rebrandAdd(&rules, src.Repo, dst.Repo, RebrandBoundaryNotAlnum, RebrandBoundaryNotWordDash)
	rebrandAdd(&rules, owner, nextOwner, RebrandBoundaryNotAlnum, RebrandBoundaryNotAlnum)
	rebrandAdd(&rules, rt.AsciiLower(owner), rt.AsciiLower(nextOwner), RebrandBoundaryNotAlnum, RebrandBoundaryNotAlnum)
	rebrandAdd(&rules, src.Author.Name, dst.Author.Name, RebrandBoundaryNotAlnum, RebrandBoundaryNotAlnum)
	rebrandAdd(&rules, "/"+src.Slug+":"+src.CommandName, "/"+dst.Slug+":"+dst.CommandName, RebrandBoundaryAny, RebrandBoundaryNotWordDash)
	rebrandAdd(&rules, src.Slug+":"+src.MainSkillName, dst.Slug+":"+dst.MainSkillName, RebrandBoundaryNotAlnum, RebrandBoundaryNotWordDash)
	rebrandAdd(&rules, src.Slug+":"+src.StackSkillName, dst.Slug+":"+dst.StackSkillName, RebrandBoundaryNotAlnum, RebrandBoundaryNotWordDash)
	rebrandAdd(&rules, "/"+src.Slug+":", "/"+dst.Slug+":", RebrandBoundaryAny, RebrandBoundaryAny)
	rebrandAdd(&rules, src.BotTrigger, dst.BotTrigger, RebrandBoundaryNotWordDotTildeSlashDash, RebrandBoundaryNotWordColonSlashDash)
	rebrandAdd(&rules, "@"+src.Slug, dst.BotTrigger, RebrandBoundaryNotWordDotDash, RebrandBoundaryNotWordSlashDash)
	rebrandAdd(&rules, "skill://"+src.MainSkillName, "skill://"+dst.MainSkillName, RebrandBoundaryAny, RebrandBoundaryNotWordDash)
	rebrandAdd(&rules, "skills/"+src.MainSkillName, "skills/"+dst.MainSkillName, RebrandBoundaryNotAlnum, RebrandBoundaryNotWordDash)
	dollar := "$"
	rebrandAdd(&rules, dollar+src.MainSkillName, dollar+dst.MainSkillName, RebrandBoundaryAny, RebrandBoundaryNotWordColonDash)
	rebrandAdd(&rules, "name: "+src.MainSkillName, "name: "+dst.MainSkillName, RebrandBoundaryLineStart, RebrandBoundaryLineEnd)
	rebrandAdd(&rules, ".antigravity-plugin/skills/"+src.CommandName, ".antigravity-plugin/skills/"+dst.CommandName, RebrandBoundaryAny, RebrandBoundaryNotWordDash)
	rebrandAdd(&rules, "skills/"+src.CommandName, "skills/"+dst.CommandName, RebrandBoundaryNotAlnum, RebrandBoundaryNotWordDash)
	rebrandAdd(&rules, "name: "+src.CommandName, "name: "+dst.CommandName, RebrandBoundaryLineStart, RebrandBoundaryLineEnd)
	rebrandAdd(&rules, "commands/"+src.CommandName+".md", "commands/"+dst.CommandName+".md", RebrandBoundaryNotAlnum, RebrandBoundaryAny)
	rebrandAdd(&rules, "/"+src.CommandName, "/"+dst.CommandName, RebrandBoundaryNotWordDotTildeSlashColonDash, RebrandBoundaryNotWordDash)
	rebrandAdd(&rules, src.StackSkillName, dst.StackSkillName, RebrandBoundaryNotAlnum, RebrandBoundaryNotWord)
	rebrandAdd(&rules, src.EnvPrefix, dst.EnvPrefix, RebrandBoundaryNotAlnum, RebrandBoundaryNotAlnum)
	rebrandSlugRules(&rules, src, dst)
	slices.SortStableFunc(rules, func(a RebrandRule, b RebrandRule) int {
		if len(a.Old) > len(b.Old) {
			return -1
		}
		if len(a.Old) < len(b.Old) {
			return 1
		}
		if a.Prose != b.Prose {
			if a.Prose {
				return -1
			}
			return 1
		}
		if a.Order < b.Order {
			return -1
		}
		if a.Order > b.Order {
			return 1
		}
		return 0
	})
	var initial [][]int
	for range 256 {
		initial = append(initial, []int{})
	}
	for i := range len(rules) {
		initial[int(rules[i].Old[0])] = append(initial[int(rules[i].Old[0])], i)
	}
	var vowels []string
	if !rebrandVowel(src.Slug) {
		for _, name := range []string{dst.Name, dst.DisplayName, dst.Slug} {
			if rebrandVowel(name) && !slices.Contains(vowels, name) {
				vowels = append(vowels, name)
			}
		}
		rt.Sort(vowels)
	}
	return Rebrand{Src: src, Dst: dst, Rules: rules, Initial: initial, Vowels: vowels}
}

// The Rust expression consumes one non-alphanumeric character on each
// side of the article. Preserve that behavior for adjacent matches.
func rebrandArticles(text, name string) string {
	var out strings.Builder
	start := 0
	i := 0
	from := 0
	for i+2+len(name) <= len(text) {
		c := text[i]
		if (c == 65 || c == 97) && text[i+1] == 32 && (i == 0 || i > from && !rt.IsASCIIAlnum(text[i-1])) && strings.HasPrefix(text[i+2:len(text)], name) {
			end := i + 2 + len(name)
			if end == len(text) || !rt.IsASCIIAlnum(text[end]) {
				out.WriteString(text[start : i+1])
				out.WriteString("n")
				start = i + 1
				i = end
				if end < len(text) {
					i += rt.DecodeChar(text, end).Len
				}
				from = i
				continue
			}
		}
		i++
	}
	out.WriteString(text[start:len(text)])
	return out.String()
}

func rebrandRewrite(rb Rebrand, text string, prose bool, encoding RebrandEncoding) string {
	var out strings.Builder
	start := 0
	i := 0
	for i < len(text) {
		pos := i
		for _, index := range rb.Initial[int(text[i])] {
			rule := rb.Rules[index]
			if rule.Prose && !prose {
				continue
			}
			end := i + len(rule.Old)
			if end > len(text) || !strings.HasPrefix(text[i:len(text)], rule.Old) {
				continue
			}
			if !rebrandBefore(rule.Before, text, i) || !rebrandAfter(rule.After, text, end) {
				continue
			}
			out.WriteString(text[start:i])
			switch encoding {
			case RebrandEncodingPlain:
				out.WriteString(rule.Replacement)
			case RebrandEncodingHtml:
				out.WriteString(rule.HTML)
			case RebrandEncodingJson:
				out.WriteString(rule.JSON)
			}
			i = end
			start = end
			break
		}
		if i == pos {
			i += rt.DecodeChar(text, i).Len
		}
	}
	out.WriteString(text[start:len(text)])
	if prose {
		for _, name := range rb.Vowels {
			text2 := rebrandArticles(out.String(), name)
			out.Reset()
			out.WriteString(text2)
		}
	}
	return out.String()
}

func rebrandPath(rb Rebrand, rel string) string {
	return rebrandRewrite(rb, rel, false, RebrandEncodingPlain)
}

func rebrandFile(rb Rebrand, rel, text string) string {
	v, _ := rt.Extension(rel)
	ext := rt.AsciiLower(v)
	prose := ext == "md" || ext == "html" || ext == "txt"
	if ext == "json" {
		return rebrandRewrite(rb, text, false, RebrandEncodingJson)
	}
	if ext != "html" && ext != "svg" {
		return rebrandRewrite(rb, text, prose, RebrandEncodingPlain)
	}
	open := "<script type=\"application/ld+json\">"
	closeValue := "</script>"
	var out strings.Builder
	last := 0
	for last < len(text) {
		offset, ok := rt.Find(text[last:len(text)], open)
		if !ok {
			break
		}
		start := last + offset
		body := start + len(open)
		width, ok2 := rt.Find(text[body:len(text)], closeValue)
		if !ok2 {
			break
		}
		end := body + width + len(closeValue)
		out.WriteString(rebrandRewrite(rb, text[last:start], prose, RebrandEncodingHtml))
		out.WriteString(rebrandRewrite(rb, text[start:end], prose, RebrandEncodingJson))
		last = end
	}
	out.WriteString(rebrandRewrite(rb, text[last:len(text)], prose, RebrandEncodingHtml))
	return out.String()
}

func rebrandFixture() (BrandSpec, BrandSpec) {
	src := BrandSpec{
		Name:           "deepmodebot",
		DisplayName:    "Deepmodebot",
		Slug:           "deepmodebot",
		CommandName:    "deep",
		MainSkillName:  "deepmodebot",
		StackSkillName: "deep-stack",
		EnvPrefix:      "DEEPMODEBOT",
		BotTrigger:     "@deepmodebot",
		Tagline:        "sample",
		Description:    "example",
		Author:         BrandAuthor{Name: "Example Person", URL: "https://github.com/Example"},
		Homepage:       "https://example.github.io/deepmodebot/",
		Repo:           "Example/deepmodebot",
		SupportUrl:     "https://github.com/Example/deepmodebot/issues",
		Logo:           "logo.svg",
		Favicon:        "favicon.svg",
		Colors:         BrandColors{Primary: "#123456", Accent: "#aabbcc", Background: "#000000", Surface: "#000000", Text: "#ffffff", Muted: "#aaaaaa"},
	}
	dst := src
	dst.Name = "Zeta Review"
	dst.DisplayName = "Zeta Review"
	dst.Slug = "zeta-review"
	dst.CommandName = "z"
	dst.MainSkillName = "zeta"
	dst.StackSkillName = "zeta-stack"
	dst.EnvPrefix = "ZETA"
	dst.BotTrigger = "/zeta-bot"
	dst.Author = BrandAuthor{Name: "Zeta Inc.", URL: "https://zeta.example"}
	dst.Homepage = "https://zeta.example/"
	dst.Repo = "zeta-co/zeta-review"
	dst.SupportUrl = "https://zeta.example/help"
	return src, dst
}
