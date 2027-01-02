package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func brandCheckLd(h *Host, out string) error {
	page := devJoin(out, "docs/index.html")
	if !fileExists(h, page) {
		return nil
	}
	text, err := devRead(h, page)
	if err != nil {
		failure := err.(DbError)
		return DbError{Message: "failed reading " + failure.Message}
	}
	opening := "<script type=\"application/ld+json\">"
	closing := "</script>"
	offset := 0
	for offset < len(text) {
		v, ok := rt.Find(text[offset:len(text)], opening)
		if !ok {
			break
		}
		start := offset + v + len(opening)
		v2, ok2 := rt.Find(text[start:len(text)], closing)
		if !ok2 {
			break
		}
		end := start + v2
		inner := text[start:end]
		if result := rt.Try(jsonx.Parse(inner)); result.Err != nil {
			bad := result.Err.(jsonx.Bad)
			return DbError{Message: "docs/index.html: JSON-LD block does not parse: " + seoJSONError(inner, bad)}
		}
		offset = end + len(closing)
	}
	return nil
}

func brandLegal(rel string) bool {
	parts := rt.Split(rel, "/")
	base := rt.AsciiUpper(parts[len(parts)-1])
	return strings.HasPrefix(base, "LICENSE") || strings.HasPrefix(base, "NOTICE")
}

// Source names are literal data. Keep the reference expression's alternative
// ordering without passing any user-supplied text to the pattern compiler.
type BrandForm struct {
	Words []string
	Key   string
}

func brandFormOrder(a, b BrandForm) int {
	if len(a.Key) > len(b.Key) {
		return -1
	}
	if len(a.Key) < len(b.Key) {
		return 1
	}
	if a.Key < b.Key {
		return -1
	}
	if a.Key > b.Key {
		return 1
	}
	return 0
}

func brandForms(src BrandSpec) []BrandForm {
	var forms []BrandForm
	var seen rt.Set[string]
	repo := rt.Split(src.Repo, "/")
	for _, name := range []string{src.Slug, src.Name, src.DisplayName, src.StackSkillName, repo[0], src.Author.Name} {
		var words []string
		i := 0
		for i < len(name) {
			if !rt.IsASCIIAlnum(name[i]) {
				i++
				continue
			}
			start := i
			for i < len(name) && rt.IsASCIIAlnum(name[i]) {
				i++
			}
			words = append(words, name[start:i])
		}
		if len(words) == 0 {
			continue
		}
		key := strings.Join(words, "[-_ ]?")
		if seen.Has(key) {
			continue
		}
		seen.Insert(key)
		var lower []string
		for _, word := range words {
			lower = append(lower, rt.AsciiLower(word))
		}
		forms = append(forms, BrandForm{Words: lower, Key: key})
	}
	slices.SortStableFunc(forms, brandFormOrder)
	return forms
}

// Unicode simple folding for [a-z0-9] also admits long s and Kelvin sign.
func brandWordByte(text string, i int) byte {
	c := text[i]
	if c >= 65 && c <= 90 {
		return c + 32
	}
	if rt.IsASCIIAlnum(c) {
		return c
	}
	if c == 197 && strings.HasPrefix(text[i:len(text)], "ſ") {
		return 115
	}
	if c == 226 && strings.HasPrefix(text[i:len(text)], "K") {
		return 107
	}
	return 0
}

func brandFormEnd(text string, start int, form BrandForm) *int {
	i := start
	for _, word := range form.Words {
		if i > start && i < len(text) {
			c := text[i]
			if c == 45 || c == 95 || c == 32 {
				i++
			}
		}
		for j := range len(word) {
			if i == len(text) || brandWordByte(text, i) != word[j] {
				return nil
			}
			i += rt.DecodeChar(text, i).Len
		}
	}
	if i < len(text) && brandWordByte(text, i) != 0 {
		return nil
	}
	return new(i)
}

func brandScanHit(text string, forms []BrandForm) *string {
	i := 0
	boundary := true
	for i < len(text) {
		c := brandWordByte(text, i)
		if boundary && c != 0 {
			for _, form := range forms {
				if form.Words[0][0] != c {
					continue
				}
				if found := brandFormEnd(text, i, form); found != nil {
					return new(text[i:*found])
				}
			}
		}
		boundary = c == 0
		i += rt.DecodeChar(text, i).Len
	}
	return nil
}

func brandValidateDst(src, dst BrandSpec) error {
	forms := brandForms(src)
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "name", B: dst.Name}, rt.Tuple2[string, string]{A: "displayName", B: dst.DisplayName}, rt.Tuple2[string, string]{A: "slug", B: dst.Slug}, rt.Tuple2[string, string]{A: "commandName", B: dst.CommandName}, rt.Tuple2[string, string]{A: "mainSkillName", B: dst.MainSkillName}, rt.Tuple2[string, string]{A: "stackSkillName", B: dst.StackSkillName}, rt.Tuple2[string, string]{A: "envPrefix", B: dst.EnvPrefix}, rt.Tuple2[string, string]{A: "botTrigger", B: dst.BotTrigger}, rt.Tuple2[string, string]{A: "repo", B: dst.Repo}, rt.Tuple2[string, string]{A: "homepage", B: dst.Homepage}, rt.Tuple2[string, string]{A: "supportUrl", B: dst.SupportUrl}, rt.Tuple2[string, string]{A: "author.name", B: dst.Author.Name}, rt.Tuple2[string, string]{A: "author.url", B: dst.Author.URL}} {
		if brandScanHit(item.B, forms) != nil {
			return DbError{Message: item.A + " " + simDebug(item.B) + " still contains the source name"}
		}
	}
	return nil
}

func brandLeftovers(h *Host, out string, src BrandSpec) []string {
	forms := brandForms(src)
	claim := compileRule(`pull/19\b|pr-19-thread|PR #19\b|PR 19\b|real run of|real terminal recording`)
	docs := []string{"md", "html", "txt", "json", "xml", "svg"}
	var found []string
	for _, rel := range repoCheckFiles(h, out) {
		if strings.HasPrefix(rel, "docs/evidence/") {
			continue
		}
		if brandScanHit(rel, forms) != nil {
			found = append(found, rel+": name in path")
		}
		if brandLegal(rel) {
			continue
		}
		data, err := h.Fs.Read(nativeJoin(out, rel))
		if err != nil {
			continue
		}
		text := rt.Lossy(data)
		v, _ := rt.Extension(rel)
		checkClaims := slices.Contains(docs, rt.AsciiLower(v))
		var claims []int
		ln := 0
		for _, line := range rt.Lines(text) {
			ln++
			if found2 := brandScanHit(line, forms); found2 != nil {
				found = append(found, rel+":"+strconv.Itoa(ln)+": "+simDebug(*found2))
			}
			if checkClaims && (strings.Contains(line, "19") || strings.Contains(line, "real ")) && findRule(claim, line, 0) != nil {
				claims = append(claims, ln)
			}
		}
		for _, line2 := range claims {
			found = append(found, rel+":"+strconv.Itoa(line2)+": claims a real run this copy has not made")
		}
	}
	return found
}
