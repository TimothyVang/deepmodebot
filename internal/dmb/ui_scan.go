package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func uiStripComments(text string, stripLineComments bool) string {
	return gateCSource(text, stripLineComments, false)
}

func uiSkipWs(text string, from int) int {
	i := from
	for i < len(text) {
		ch := rt.DecodeChar(text, i)
		if !rt.IsSpace(ch.C) {
			break
		}
		i += ch.Len
	}
	return i
}

func uiAny(text string, terms []string) bool {
	for _, term := range terms {
		if strings.Contains(text, term) {
			return true
		}
	}
	return false
}

func uiWord(c byte) bool {
	return rewardWord(c) || c == 45
}

func uiQuote(c byte) bool {
	return c == 34 || c == 39
}

func uiTokenEdge(c byte) bool {
	return uiQuote(c) || c == 96 || c == 9 || c == 32
}

func uiDeclValue(low string, start int) string {
	if start < len(low) && uiQuote(low[start]) {
		end := start + 1
		for end < len(low) && low[end] != low[start] {
			end++
		}
		return low[start+1 : end]
	}
	end := start
	for end < len(low) {
		c := low[end]
		if c == 59 || c == 125 || c == 123 || uiQuote(c) || c == 62 {
			break
		}
		end++
	}
	return rt.Trim(low[start:end])
}

func uiDeclValues(low string, props []string) []string {
	var out []string
	for _, prop := range props {
		pos := 0
		for {
			at, ok := rt.FindFrom(low, prop, pos)
			if !ok {
				break
			}
			pos = at + len(prop)
			if at > 0 && uiWord(low[at-1]) {
				continue
			}
			colon := uiSkipWs(low, pos)
			if colon >= len(low) || low[colon] != 58 || colon+1 < len(low) && low[colon+1] == 58 {
				continue
			}
			start := uiSkipWs(low, colon+1)
			out = append(out, uiDeclValue(low, start))
		}
	}
	return out
}

func uiPalette(text string, prefixes, hues []string) bool {
	for _, prefixValue := range prefixes {
		for _, hue := range hues {
			needle := prefixValue + "-" + hue + "-"
			v, ok := rt.Find(text, needle)
			if !ok {
				continue
			}
			end := v + len(needle)
			if end+2 <= len(text) && rt.IsASCIIDigit(text[end]) && rt.IsASCIIDigit(text[end+1]) {
				return true
			}
		}
	}
	return false
}

func uiUtility(text, token string) bool {
	pos := 0
	for {
		start, ok := rt.FindFrom(text, token, pos)
		if !ok {
			return false
		}
		pos = start + len(token)
		if start > 0 && pos < len(text) && uiTokenEdge(text[start-1]) && uiTokenEdge(text[pos]) {
			return true
		}
	}
}

func uiCSSWords(decls []string, digits bool) rt.Set[string] {
	var words rt.Set[string]
	for _, decl := range decls {
		start := 0
		for i := range len(decl) {
			c := decl[i]
			if c == 45 || rt.IsASCIIAlpha(c) || digits && rt.IsASCIIDigit(c) {
				continue
			}
			if i > start {
				words.Insert(decl[start:i])
			}
			start = i + 1
		}
		if start < len(decl) {
			words.Insert(decl[start:len(decl)])
		}
	}
	return words
}

func uiLayout(words rt.Set[string]) bool {
	for _, prop := range []string{"width", "height", "top", "left", "right", "bottom", "margin", "margin-top", "margin-right", "margin-bottom", "margin-left", "padding", "padding-top", "padding-right", "padding-bottom", "padding-left"} {
		if words.Has(prop) {
			return true
		}
	}
	return false
}

func uiEaseIn(low string) bool {
	if !strings.Contains(low, "ease-in") {
		return false
	}
	context := uiAny(low, []string{"transition", "animation", "timing-function", "easing", "ease:", "class=", "classname=", "clsx(", "cn(", "cva("})
	pos := 0
	for {
		at, ok := rt.FindFrom(low, "ease-in", pos)
		if !ok {
			return false
		}
		pos = at + 7
		var prev byte
		if at == 0 {
			prev = 0
		} else {
			prev = low[at-1]
		}
		var next byte
		if pos == len(low) {
			next = 0
		} else {
			next = low[pos]
		}
		if at > 0 && !(uiTokenEdge(prev) || prev == 58 || prev == 44 || prev == 40 || prev == 123 || prev == 59) {
			continue
		}
		if pos < len(low) && !(uiTokenEdge(next) || next == 44 || next == 41 || next == 125 || next == 59) {
			continue
		}
		if context || prev == 58 || prev == next && (uiQuote(prev) || prev == 96) {
			return true
		}
	}
}

func uiBlack(low string) bool {
	for _, value := range uiDeclValues(low, []string{"background", "background-color"}) {
		pos := 0
		for {
			v, ok := rt.FindFrom(value, "#", pos)
			if !ok {
				break
			}
			start := v + 1
			pos = start
			for pos < len(value) && rt.IsASCIIHexDigit(value[pos]) {
				pos++
			}
			if value[start:pos] == "000" || value[start:pos] == "000000" {
				return true
			}
		}
	}
	return false
}

func uiScaleZero(low string) bool {
	for _, decl := range uiDeclValues(low, []string{"transform"}) {
		pos := 0
		for {
			start, ok := rt.FindFrom(decl, "scale(", pos)
			if !ok {
				break
			}
			pos = start + 6
			if start > 0 && uiWord(decl[start-1]) {
				continue
			}
			end, ok2 := rt.FindFrom(decl, ")", pos)
			if !ok2 {
				break
			}
			arg := rt.Trim(decl[pos:end])
			if arg == "0" || strings.HasPrefix(arg, "0.") && rt.Replace(arg[2:len(arg)], "0", "") == "" {
				return true
			}
		}
	}
	return false
}

func uiOverflow(low string) bool {
	for _, value := range uiDeclValues(low, []string{"width"}) {
		if value == "100vw" || strings.HasPrefix(value, "100vw ") {
			return true
		}
	}
	return false
}

func uiBlur(low string) bool {
	for _, decl := range uiDeclValues(low, []string{"filter"}) {
		pos := 0
		for {
			v, ok := rt.FindFrom(decl, "blur(", pos)
			if !ok {
				break
			}
			pos = v + 5
			end, ok2 := rt.FindFrom(decl, ")", pos)
			if !ok2 {
				break
			}
			arg := rt.Trim(decl[pos:end])
			if strings.HasSuffix(arg, "px") {
				v2, _ := rt.ParseFloat(rt.Trim(arg[:len(arg)-2]))
				if v2 >= 12.0 {
					return true
				}
			}
		}
	}
	return false
}

func uiEndBrace(text string, start int) *int {
	depth := 0
	end := len(text)
	for i := start; i < end; i++ {
		if text[i] == 123 {
			depth++
		} else if text[i] == 125 {
			if depth > 0 {
				depth--
			}
			if depth == 0 {
				return new(i)
			}
		}
	}
	return nil
}

func uiCSSVariable(text string, requireLetter bool) bool {
	pos := 0
	for {
		at, ok := rt.FindFrom(text, "--", pos)
		if !ok {
			return false
		}
		pos = at + 2
		if at > 0 {
			prev := text[at-1]
			if !(prev == 32 || prev == 9 || prev == 10 || prev == 13 || prev == 59 || prev == 123) {
				continue
			}
		}
		end := pos
		for end < len(text) && uiWord(text[end]) {
			end++
		}
		if end == pos || requireLetter && !rt.IsASCIIAlpha(text[pos]) {
			continue
		}
		colon := uiSkipWs(text, end)
		if colon < len(text) && text[colon] == 58 {
			return true
		}
	}
}

func uiKeyframeVariable(low string) bool {
	if strings.Contains(low, "@property") {
		return false
	}
	pos := 0
	for {
		at, ok := rt.FindFrom(low, "@keyframes", pos)
		if !ok {
			return false
		}
		brace, ok2 := rt.FindFrom(low, "{", at)
		if !ok2 {
			return false
		}
		found := uiEndBrace(low, brace)
		if found == nil {
			return false
		}
		end := *found
		if uiCSSVariable(low[brace+1:end], false) {
			return true
		}
		pos = end + 1
	}
}

func uiGenericFonts(low, raw string) bool {
	if uiAny(raw, []string{"design-ok: system-font", "@font-face", "fonts.googleapis.com"}) {
		return false
	}
	generic := []string{"inter", "roboto", "arial", "helvetica", "helvetica neue", "sans-serif", "system-ui", "-apple-system", "blinkmacsystemfont", "segoe ui", "ui-sans-serif"}
	saw := false
	for _, value := range uiDeclValues(low, []string{"font-family"}) {
		if strings.Contains(value, "var(--") {
			return false
		}
		for _, part := range rt.Split(value, ",") {
			name := mdTrim(rt.Trim(part), "\"'")
			if name == "" || name == "inherit" || name == "initial" || name == "unset" {
				continue
			}
			if !slices.Contains(generic, name) {
				return false
			}
			saw = true
		}
	}
	return saw
}

func uiManyHexes(low string) bool {
	if strings.Contains(low, "oklch(") || uiCSSVariable(low, true) {
		return false
	}
	var colors rt.Set[string]
	pos := 0
	for {
		start, ok := rt.FindFrom(low, "#", pos)
		if !ok {
			break
		}
		pos = start + 1
		for pos < len(low) && rt.IsASCIIHexDigit(low[pos]) {
			pos++
		}
		if pos == start+7 {
			colors.Insert(low[start:pos])
		}
		if colors.Len() >= 6 {
			return true
		}
	}
	return false
}

func uiCheckbox(low string) bool {
	pos := 0
	for {
		start, ok := rt.FindFrom(low, "<", pos)
		if !ok {
			return false
		}
		v, ok2 := rt.FindFrom(low, ">", start)
		if !ok2 {
			return false
		}
		pos = v + 1
		tag := low[start:pos]
		check := strings.HasPrefix(tag, "<input") && uiAny(tag, []string{"type=\"checkbox\"", "type='checkbox'"}) || uiAny(tag, []string{"role=\"checkbox\"", "role='checkbox'"})
		if check && uiAny(tag, []string{"rounded-full", "border-radius: 50%", "border-radius:50%", "9999px"}) {
			return true
		}
	}
}

func uiHasReturnFalse(text string) bool {
	pos := 0
	for {
		start, ok := rt.FindFrom(text, "return", pos)
		if !ok {
			return false
		}
		pos = start + 6
		if start > 0 && rewardWord(text[start-1]) {
			continue
		}
		word := uiSkipWs(text, pos)
		if word <= pos || !strings.HasPrefix(text[word:len(text)], "false") {
			continue
		}
		if word+5 == len(text) || !rewardWord(text[word+5]) {
			return true
		}
	}
}

func uiPrevents(text string) bool {
	pos := 0
	for {
		v, ok := rt.FindFrom(text, "preventdefault", pos)
		if !ok {
			return false
		}
		pos = v + 14
		open := uiSkipWs(text, pos)
		if open < len(text) && text[open] == 40 {
			return true
		}
	}
}

// Inspect quoted HTML attributes and JSX expressions separately. Returning
// false blocks HTML paste handlers, while JSX requires an explicit call.
func uiAttributeMatches(tag string, start int, paste bool) bool {
	c := tag[start]
	if uiQuote(c) {
		end := start + 1
		for end < len(tag) && tag[end] != c {
			end++
		}
		if end >= len(tag) {
			return false
		}
		value := rt.Trim(tag[start+1 : end])
		if paste {
			if uiPrevents(value) || uiHasReturnFalse(value) {
				return true
			}
		} else if !(value == "") {
			return true
		}
	} else if c == 123 {
		if result, done := uiPasteValue(tag, start, paste); done {
			return result
		}
	}
	return false
}

func uiPasteValue(tag string, start int, paste bool) (bool, bool) {
	var end int
	if paste {
		found := uiEndBrace(tag, start)
		if found == nil {
			return false, true
		}
		end = *found
	} else {
		v, ok := rt.FindFrom(tag, "}", start)
		if !ok {
			return false, true
		}
		end = v
	}
	value := rt.Trim(tag[start+1 : end])
	if paste {
		if uiPrevents(value) {
			return true, true
		}
	} else if value != "" && value != "\"\"" && value != "''" {
		return true, true
	}
	return false, false
}

func uiAttribute(tag, name string, paste bool) bool {
	pos := 0
	for {
		at, ok := rt.FindFrom(tag, name, pos)
		if !ok {
			return false
		}
		pos = at + len(name)
		if at > 0 && uiWord(tag[at-1]) {
			continue
		}
		eq := uiSkipWs(tag, pos)
		if eq >= len(tag) || tag[eq] != 61 {
			continue
		}
		start := uiSkipWs(tag, eq+1)
		if start >= len(tag) {
			continue
		}
		if uiAttributeMatches(tag, start, paste) {
			return true
		}
	}
}

func uiCloseTag(text string, start int) *int {
	var quote byte
	braces := 0
	i := start
	for i < len(text) {
		c := text[i]
		if quote != 0 {
			if c == 92 {
				i += 2
				continue
			}
			if c == quote {
				quote = 0
			}
		} else if uiQuote(c) {
			quote = c
		} else if c == 123 {
			braces++
		} else if c == 125 && braces > 0 {
			braces--
		} else if c == 62 && braces == 0 {
			return new(i)
		}
		i++
	}
	return nil
}

func uiTagSuffix(text string, pos int) bool {
	return pos < len(text) && (rt.IsASCIIAlnum(text[pos]) || text[pos] == 45)
}

func uiTagViolation(low string, tags []string, paste bool) bool {
	for _, prefixValue := range tags {
		pos := 0
		for {
			at, ok := rt.FindFrom(low, prefixValue, pos)
			if !ok {
				break
			}
			pos = at + len(prefixValue)
			if uiTagSuffix(low, pos) {
				continue
			}
			found := uiCloseTag(low, at)
			if found == nil {
				break
			}
			pos = *found + 1
			tag := low[at:pos]
			if paste {
				if uiAttribute(tag, "onpaste", true) {
					return true
				}
			} else if strings.Contains(tag, "onclick=") && !(strings.Contains(tag, "role=") && strings.Contains(tag, "tabindex=")) {
				return true
			}
		}
	}
	return false
}

func uiStripIcon(text, name string) string {
	open := "<" + name
	closeValue := "</" + name + ">"
	pos := 0
	var out strings.Builder
	for {
		at, ok := rt.FindFrom(text, open, pos)
		if !ok {
			break
		}
		after := at + len(open)
		if uiTagSuffix(text, after) {
			out.WriteString(text[pos:at])
			out.WriteString(" ")
			pos = after
			continue
		}
		var next int
		v, v2 := rt.FindFrom(text, closeValue, at)
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			next = result.Value + len(closeValue)
		} else {
			v3, ok2 := rt.FindFrom(text, "/>", at)
			if !ok2 {
				break
			}
			next = v3 + 2
		}
		out.WriteString(text[pos:at])
		pos = next
	}
	out.WriteString(text[pos:len(text)])
	return out.String()
}

func uiIconOnly(inner string) bool {
	icon := false
	for _, tag := range []string{"<svg", "<i"} {
		pos := 0
		for {
			v, ok := rt.FindFrom(inner, tag, pos)
			if !ok {
				break
			}
			pos = v + len(tag)
			if pos >= len(inner) {
				break
			}
			c := inner[pos]
			if c == 32 || c == 9 || c == 62 || c == 47 {
				icon = true
				break
			}
		}
	}
	if !icon {
		return false
	}
	rest := uiStripIcon(uiStripIcon(inner, "svg"), "i")
	insideValue := false
	for ch := range rt.Chars(rest) {
		if ch == 60 {
			insideValue = true
		} else if ch == 62 {
			insideValue = false
		} else if !insideValue && !rt.IsSpace(ch) {
			return false
		}
	}
	return true
}

func uiUnlabeled(low string) bool {
	pos := 0
	for {
		at, ok := rt.FindFrom(low, "<button", pos)
		if !ok {
			return false
		}
		pos = at + 7
		if uiTagSuffix(low, pos) {
			continue
		}
		open, ok2 := rt.FindFrom(low, ">", at)
		if !ok2 {
			return false
		}
		closeValue, ok3 := rt.FindFrom(low, "</button>", open+1)
		if !ok3 {
			return false
		}
		pos = closeValue + 9
		attrs := low[at:open]
		if uiAttribute(attrs, "aria-label", false) || uiAttribute(attrs, "aria-labelledby", false) || uiAttribute(attrs, "title", false) {
			continue
		}
		if uiIconOnly(rt.Trim(low[open+1 : closeValue])) {
			return true
		}
	}
}

func uiZoomLock(low string) bool {
	pos := 0
	for {
		at, ok := rt.FindFrom(low, "<meta", pos)
		if !ok {
			return false
		}
		v, ok2 := rt.FindFrom(low, ">", at)
		if !ok2 {
			return false
		}
		pos = v + 1
		tag := []byte(nil)
		end := pos
		for i := at; i < end; i++ {
			if !rewardAsciiSpace(low[i]) {
				tag = append(tag, low[i])
			}
		}
		if uiViewportLocksZoom(tag) {
			return true
		}
	}
}

func uiViewportLocksZoom(tag []byte) bool {
	compactValue, err := rt.Text(tag)
	if err != nil {
		return false
	}
	if !uiAny(compactValue, []string{"name=\"viewport\"", "name='viewport'"}) {
		return false
	}
	from := 0
	for {
		v2, ok3 := rt.FindFrom(compactValue, "user-scalable=", from)
		if !ok3 {
			break
		}
		from = v2 + 14
		var start int
		if from < len(compactValue) && uiQuote(compactValue[from]) {
			start = from + 1
		} else {
			start = from
		}
		for _, token := range []string{"no", "0"} {
			end2 := start + len(token)
			if strings.HasPrefix(compactValue[start:len(compactValue)], token) && (end2 == len(compactValue) || !rt.IsASCIIAlnum(compactValue[end2])) {
				return true
			}
		}
	}
	return false
}

func uiPulse(low string) bool {
	if uiAny(low, []string{"aria-live", "role=\"status\"", "role='status'"}) {
		return false
	}
	pos := 0
	for {
		start, ok := rt.FindFrom(low, "<span", pos)
		if !ok {
			return false
		}
		v, ok2 := rt.FindFrom(low, ">", start)
		if !ok2 {
			return false
		}
		end := v + 1
		tag := low[start:end]
		if strings.HasSuffix(tag, "/>") {
			pos = end
		} else {
			v2, ok3 := rt.FindFrom(low, "</span>", end)
			if !ok3 {
				return false
			}
			pos = v2 + 7
		}
		if !strings.Contains(tag, "animate-pulse") {
			continue
		}
		word := uiSkipWs(low, pos)
		for _, label := range []string{"live", "online", "synced"} {
			after := word + len(label)
			if strings.HasPrefix(low[word:len(low)], label) && (after == len(low) || !uiWord(low[after])) {
				return true
			}
		}
	}
}

func uiCopyPhrase(low string) bool {
	for _, phrase := range []string{"elevate your", "revolutionize your", "seamless experience", "unlock the power", "supercharge your", "cutting-edge solution", "cutting edge solution", "next-generation platform", "next generation platform", "crafting digital experiences", "lorem ipsum", "acme corp"} {
		at, ok := rt.Find(low, phrase)
		if !ok {
			continue
		}
		end := at + len(phrase)
		if (at == 0 || !rt.IsASCIIAlnum(low[at-1])) && (end == len(low) || !rt.IsASCIIAlnum(low[end])) {
			return true
		}
	}
	return false
}

func uiNonpassiveScroll(low string, at, pos int) bool {
	open := uiSkipWs(low, pos)
	if open >= len(low) || low[open] != 40 {
		return false
	}
	start := uiSkipWs(low, open+1)
	var matched bool
	found := false
	for _, ev := range []string{"'scroll'", "\"scroll\"", "'wheel'", "\"wheel\"", "'touchmove'", "\"touchmove\""} {
		if strings.HasPrefix(low[start:len(low)], ev) {
			matched = true
			found = true
			break
		}
	}
	if !found {
		matched = false
	}
	if !matched {
		return false
	}
	end := min(at+260, len(low))
	for end > at && end < len(low) && low[end]&192 == 128 {
		end--
	}
	window := low[at:end]
	v, v2 := rt.Find(window, "passive")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		colon := uiSkipWs(window, result.Value+7)
		if colon < len(window) && window[colon] == 58 && strings.HasPrefix(rt.Trim(window[colon+1:len(window)]), "true") {
			return false
		}
	}
	return true
}

func uiScrollLines(low, raw string) []int {
	var out []int
	if strings.Contains(raw, "design-ok: nonpassive-scroll") {
		return out
	}
	pos := 0
	line := 1
	counted := 0
	for {
		at, ok := rt.FindFrom(low, "addeventlistener", pos)
		if !ok {
			break
		}
		pos = at + 16
		if at > 0 && rewardWord(low[at-1]) {
			continue
		}
		if !uiNonpassiveScroll(low, at, pos) {
			continue
		}
		for i := counted; i < at; i++ {
			if low[i] == 10 {
				line++
			}
		}
		counted = at
		out = append(out, line)
	}
	return out
}

func uiFades(low string) bool {
	count := 0
	pos := 0
	for {
		v, ok := rt.FindFrom(low, "initial", pos)
		if !ok {
			return false
		}
		pos = v + 7
		eq := uiSkipWs(low, pos)
		if eq >= len(low) || low[eq] != 61 {
			continue
		}
		open := uiSkipWs(low, eq+1)
		if !strings.HasPrefix(low[open:len(low)], "{{") {
			continue
		}
		closeValue, ok2 := rt.FindFrom(low, "}}", open+2)
		if !ok2 {
			continue
		}
		body := low[open+2 : closeValue]
		if strings.Contains(body, "opacity") && uiAny(body, []string{": 0", ":0"}) && uiAny(body, []string{"y:", "y :"}) {
			count++
		}
		if count >= 4 {
			return true
		}
	}
}

func uiOccurrences(text, term string, minimum int) bool {
	pos := 0
	for range minimum {
		v, ok := rt.FindFrom(text, term, pos)
		if !ok {
			return false
		}
		pos = v + len(term)
	}
	return true
}

type UiScanContext struct {
	Rel           string
	Markup        bool
	Style         bool
	Intrinsic     bool
	AllowGradient bool
	AllowGlow     bool
	AllowCursor   bool
}

func uiScanLine(ctx UiScanContext, raw string, ln int, out *[]UiFinding) {
	low := rt.AsciiLower(raw)
	transitions := uiCSSWords(uiDeclValues(low, []string{"transition", "transition-property"}), false)
	if transitions.Has("all") {
		*out = append(*out, UiFinding{
			Severity: "P1",
			Rule:     "ui-transition-all",
			File:     ctx.Rel,
			Line:     ln,
			Message:  "`transition: all` animates layout properties; list explicit properties.",
		})
	}
	if !transitions.Has("all") && !ctx.Intrinsic && uiLayout(transitions) {
		*out = append(*out, UiFinding{
			Severity: "P1",
			Rule:     "ui-layout-transition",
			File:     ctx.Rel,
			Line:     ln,
			Message:  "Avoid animating layout box properties (width/height/margin/padding/top/left); use transform/opacity.",
		})
	}
	if uiEaseIn(low) {
		*out = append(*out, UiFinding{
			Severity: "P1",
			Rule:     "ui-ease-in",
			File:     ctx.Rel,
			Line:     ln,
			Message:  "Avoid `ease-in` on UI transitions; use ease-out or spring curves.",
		})
	}
	if uiPalette(raw, []string{"bg", "text", "border"}, []string{"zinc", "slate", "gray", "neutral", "stone"}) {
		*out = append(*out, UiFinding{
			Severity: "P1",
			Rule:     "ui-raw-tailwind-gray",
			File:     ctx.Rel,
			Line:     ln,
			Message:  "Raw Tailwind gray utility; use semantic surface/text/border tokens.",
		})
	}
	if ctx.Markup && uiCheckbox(low) {
		*out = append(*out, UiFinding{
			Severity: "P1",
			Rule:     "ui-circular-checkbox",
			File:     ctx.Rel,
			Line:     ln,
			Message:  "Checkboxes must stay rectangular/squircle; circular `rounded-full`/`50%` signifies single-select radios.",
		})
	}
	if ctx.Markup && uiUnlabeled(low) {
		*out = append(*out, UiFinding{
			Severity: "P1",
			Rule:     "ui-icon-button-unlabeled",
			File:     ctx.Rel,
			Line:     ln,
			Message:  "Icon-only `<button>` missing `aria-label`/`aria-labelledby` (and tooltip).",
		})
	}
	if ctx.Markup && uiZoomLock(low) {
		*out = append(*out, UiFinding{
			Severity: "P1",
			Rule:     "ui-no-zoom-disable",
			File:     ctx.Rel,
			Line:     ln,
			Message:  "Never disable browser zoom (`user-scalable=no`); size mobile `<input>` text `>= 16px` instead.",
		})
	}
	if ctx.Markup && uiTagViolation(low, []string{"<input", "<textarea"}, true) {
		*out = append(*out, UiFinding{
			Severity: "P1",
			Rule:     "ui-no-paste-block",
			File:     ctx.Rel,
			Line:     ln,
			Message:  "Never disable paste (`onPaste` `preventDefault`/`return false`) on `<input>` or `<textarea>`.",
		})
	}
	uiSurfaceChecks(ctx, raw, low, ln, out)
}

func uiSurfaceChecks(ctx UiScanContext, raw, low string, ln int, out *[]UiFinding) {
	if uiBlack(low) || ctx.Markup && uiUtility(raw, "bg-black") {
		*out = append(*out, UiFinding{
			Severity: "P1",
			Rule:     "ui-pure-black-surface",
			File:     ctx.Rel,
			Line:     ln,
			Message:  "Avoid `#000000` / `bg-black` dark surfaces (OLED scroll smearing); use brand-tinted dark tokens.",
		})
	}
	if uiScaleZero(low) {
		*out = append(*out, UiFinding{
			Severity: "P1",
			Rule:     "ui-scale-zero",
			File:     ctx.Rel,
			Line:     ln,
			Message:  "Avoid `scale(0)` UI entries; start popovers/menus at `scale(0.95)` from trigger origin.",
		})
	}
	if ctx.Style && uiOverflow(low) {
		*out = append(*out, UiFinding{
			Severity: "P2",
			Rule:     "ui-100vw-overflow",
			File:     ctx.Rel,
			Line:     ln,
			Message:  "Avoid `width: 100vw` (causes horizontal scrollbar overflow); use `100%` with `overflow-x: clip`.",
		})
	}
	if ctx.Markup && uiPulse(low) {
		*out = append(*out, UiFinding{
			Severity: "P2",
			Rule:     "ui-fake-live-pulse",
			File:     ctx.Rel,
			Line:     ln,
			Message:  "Avoid unwired `animate-pulse` decorative LIVE/ONLINE/SYNCED status dots; bind to real `role=\"status\"` state.",
		})
	}
	if strings.Contains(low, "box-shadow:") && strings.Contains(low, "rgba(0, 0, 0, 0.") {
		*out = append(*out, UiFinding{
			Severity: "P2",
			Rule:     "ui-heavy-rgba-shadow",
			File:     ctx.Rel,
			Line:     ln,
			Message:  "Heavy generic black shadow; prefer tinted layered elevation tokens.",
		})
	}
	if ctx.Markup && strings.Contains(low, "<img") && !strings.Contains(low, "alt=") {
		*out = append(*out, UiFinding{Severity: "P1", Rule: "ui-img-missing-alt", File: ctx.Rel, Line: ln, Message: "`<img>` tag missing `alt` attribute."})
	}
	if ctx.Style && uiBlur(low) {
		*out = append(*out, UiFinding{
			Severity: "P1",
			Rule:     "ui-heavy-blur",
			File:     ctx.Rel,
			Line:     ln,
			Message:  "Avoid heavy element `filter: blur(>=12px)` (GPU perf bomb); use compositor transform/opacity.",
		})
	}
	if !ctx.AllowCursor && (uiCSSWords(uiDeclValues(low, []string{"cursor"}), true).Has("none") || ctx.Markup && uiUtility(raw, "cursor-none")) {
		*out = append(*out, UiFinding{
			Severity: "P1",
			Rule:     "ui-cursor-none",
			File:     ctx.Rel,
			Line:     ln,
			Message:  "Never hide the native OS cursor (`cursor: none`); use a non-blocking follower instead.",
		})
	}
	uiMarkupChecks(ctx, raw, low, ln, out)
}

func uiMarkupChecks(ctx UiScanContext, raw, low string, ln int, out *[]UiFinding) {
	if ctx.Markup && uiCopyPhrase(low) {
		*out = append(*out, UiFinding{
			Severity: "P1",
			Rule:     "ui-ai-slop-copy",
			File:     ctx.Rel,
			Line:     ln,
			Message:  "Generic AI-slop copy phrase detected; replace with concrete domain-specific copy.",
		})
	}
	if ctx.Markup && !ctx.AllowGradient && strings.Contains(low, "bg-clip-text") && strings.Contains(low, "text-transparent") && uiPalette(low, []string{"from", "via", "to"}, []string{"purple", "indigo", "violet", "fuchsia", "pink"}) {
		*out = append(*out, UiFinding{
			Severity: "P1",
			Rule:     "ui-gradient-text-slop",
			File:     ctx.Rel,
			Line:     ln,
			Message:  "Avoid purple/indigo `bg-clip-text text-transparent` hero slop; use high-contrast solid display type.",
		})
	}
	if ctx.Markup && !ctx.AllowGlow && uiAny(low, []string{"blur-2xl", "blur-3xl", "blur-["}) && uiPalette(low, []string{"bg"}, []string{"purple", "indigo", "violet", "fuchsia"}) {
		*out = append(*out, UiFinding{
			Severity: "P2",
			Rule:     "ui-purple-slop-glow",
			File:     ctx.Rel,
			Line:     ln,
			Message:  "Avoid decorative purple/indigo blur glow blobs; use intentional OKLCH surface depth.",
		})
	}
	if ctx.Markup && uiTagViolation(low, []string{"<div", "<span"}, false) {
		*out = append(*out, UiFinding{
			Severity: "P1",
			Rule:     "ui-clickable-div",
			File:     ctx.Rel,
			Line:     ln,
			Message:  "Clickable `<div>`/`<span>` without both `role` and `tabIndex`; use native `<button>` or `<a>`.",
		})
	}
	if strings.Contains(raw, "ScrollTrigger.killAll(") {
		*out = append(*out, UiFinding{
			Severity: "P1",
			Rule:     "ui-scrolltrigger-killall",
			File:     ctx.Rel,
			Line:     ln,
			Message:  "Never call `ScrollTrigger.killAll()` globally; scope triggers to `gsap.context()` and `ctx.revert()`.",
		})
	}
}

func uiDocumentChecks(ctx UiScanContext, low, raw string, out *[]UiFinding) {
	for _, nl := range uiScrollLines(low, raw) {
		*out = append(*out, UiFinding{
			Severity: "P1",
			Rule:     "ui-nonpassive-scroll",
			File:     ctx.Rel,
			Line:     nl,
			Message:  "Attach scroll/wheel/touchmove listeners with `{ passive: true }` to avoid main-thread scroll blocking.",
		})
	}
	if ctx.Style && uiKeyframeVariable(low) {
		*out = append(*out, UiFinding{
			Severity: "P1",
			Rule:     "ui-keyframe-css-var",
			File:     ctx.Rel,
			Line:     1,
			Message:  "Animating CSS custom properties inside `@keyframes` without `@property` triggers subtree style recalcs.",
		})
	}
	if ctx.Style && uiOccurrences(low, "will-change:", 6) {
		*out = append(*out, UiFinding{
			Severity: "P2",
			Rule:     "ui-will-change-overuse",
			File:     ctx.Rel,
			Line:     1,
			Message:  "Excessive static `will-change` declarations (>5); promote layers only during active scrub.",
		})
	}
	if ctx.Style && uiGenericFonts(low, raw) {
		*out = append(*out, UiFinding{
			Severity: "P1",
			Rule:     "ui-generic-inter-only",
			File:     ctx.Rel,
			Line:     1,
			Message:  "Stylesheet relies exclusively on generic/Inter/system fonts; pair a distinct display/body typeface.",
		})
	}
	if ctx.Style && uiManyHexes(low) {
		*out = append(*out, UiFinding{
			Severity: "P2",
			Rule:     "ui-raw-hex-soup",
			File:     ctx.Rel,
			Line:     1,
			Message:  "6+ raw hex colors without CSS custom properties or OKLCH tokens; define semantic role tokens.",
		})
	}
}

func uiInteractionChecks(ctx UiScanContext, low, cleaned string, html bool, out *[]UiFinding) {
	if ctx.Markup && uiFades(low) {
		*out = append(*out, UiFinding{
			Severity: "P2",
			Rule:     "ui-uniform-fade-up-spam",
			File:     ctx.Rel,
			Line:     1,
			Message:  "4+ repeated `initial={{ opacity: 0, y: ... }}` fade-ups; use one intentional motion verb.",
		})
	}
	if !ctx.Markup && len(cleaned) > 200 && uiAny(low, []string{"@keyframes", "transition:"}) && !strings.Contains(low, "prefers-reduced-motion") {
		*out = append(*out, UiFinding{
			Severity: "P1",
			Rule:     "ui-missing-reduced-motion",
			File:     ctx.Rel,
			Line:     1,
			Message:  "Animated stylesheet has no `@media (prefers-reduced-motion: reduce)` rule.",
		})
	}
	if !ctx.Markup && len(cleaned) > 200 && uiAny(low, []string{"button", ":hover"}) && !strings.Contains(low, ":focus-visible") {
		*out = append(*out, UiFinding{
			Severity: "P1",
			Rule:     "ui-missing-focus-visible",
			File:     ctx.Rel,
			Line:     1,
			Message:  "Interactive stylesheet missing `:focus-visible` ring.",
		})
	}
	if ctx.Style && uiOccurrences(low, "px solid", 12) {
		*out = append(*out, UiFinding{
			Severity: "P2",
			Rule:     "ui-border-budget",
			File:     ctx.Rel,
			Line:     1,
			Message:  "High solid-border count (>= 12); prefer spacing, ground shifts, or hairlines.",
		})
	}
	if html && strings.Contains(low, "<html") && !strings.Contains(low, "lang=") {
		*out = append(*out, UiFinding{
			Severity: "P1",
			Rule:     "ui-missing-lang",
			File:     ctx.Rel,
			Line:     1,
			Message:  "HTML document missing `lang` attribute on `<html>`.",
		})
	}
	if html && strings.Contains(low, "<html") && !uiAny(low, []string{"name=\"viewport\"", "name='viewport'"}) {
		*out = append(*out, UiFinding{
			Severity: "P1",
			Rule:     "ui-missing-viewport",
			File:     ctx.Rel,
			Line:     1,
			Message:  "HTML document missing `<meta name=\"viewport\">`.",
		})
	}
}

func uiScan(rel, text string) []UiFinding {
	v, _ := rt.Extension(rel)
	ext := rt.AsciiLower(v)
	markup := ext != "css" && ext != "scss"
	html := ext == "html" || ext == "htm"
	raw := rt.AsciiLower(text)
	cleaned := uiStripComments(text, ext == "scss" || ext == "jsx" || ext == "tsx" || ext == "astro")
	low := rt.AsciiLower(cleaned)
	ctx := UiScanContext{
		Rel:           rel,
		Markup:        markup,
		Style:         !markup || html && strings.Contains(low, "<style"),
		Intrinsic:     strings.Contains(low, "interpolate-size"),
		AllowGradient: strings.Contains(raw, "design-ok: gradient-text"),
		AllowGlow:     strings.Contains(raw, "design-ok: purple-glow"),
		AllowCursor:   strings.Contains(raw, "design-ok: cursor-none"),
	}
	var out []UiFinding
	ln := 0
	for _, line := range rt.Lines(cleaned) {
		ln++
		uiScanLine(ctx, line, ln, &out)
	}
	uiDocumentChecks(ctx, low, raw, &out)
	uiInteractionChecks(ctx, low, cleaned, html, &out)
	for _, finding := range uiCraftScan(ctx, ext, cleaned, low) {
		out = append(out, finding)
	}
	return out
}

func uiTestRules(rel, text string) rt.Set[string] {
	var names rt.Set[string]
	for _, item := range uiScan(rel, text) {
		names.Insert(item.Rule)
	}
	return names
}
