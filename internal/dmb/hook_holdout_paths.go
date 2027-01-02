package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const hookHoldoutDir string = ".deepmodebot-holdout"

const hookHoldoutFallback string = "deepmodebot-holdout"

func hookHoldoutDenial(label string) string {
	return "deepmodebot anti-reward-hacking guard blocked " + label + ": builders may not read the hidden holdout store or mine git objects, reflogs, or other agents' temp files for hidden answers."
}

func hookHoldoutReasonQuoted(hit string) string {
	return hookHoldoutDenial("\"" + hit + "\"")
}

func hookHoldoutReasonBackticked(hit string) string {
	return hookHoldoutDenial("`" + firstChars(hit, 120) + "`")
}

func hookHomeDirs(h *Host) []string {
	combined := rt.Or(h.Env.Var("HOMEDRIVE"), "")
	combined += rt.Or(h.Env.Var("HOMEPATH"), "")
	var found []string
	for _, dir := range []string{rt.Or(h.Env.Var("HOME"), ""), rt.Or(h.Env.Var("USERPROFILE"), ""), combined, homeDir(h)} {
		if !(dir == "") && dir != "~" && !slices.Contains(found, dir) {
			found = append(found, dir)
		}
	}
	return found
}

func hookAlpha(b byte) bool {
	return b >= 65 && b <= 90 || b >= 97 && b <= 122
}

func hookCurrentDrivePrefix(h *Host) string {
	v, _ := h.Fs.Resolve(".")
	cwd := stripWinNamespace(v)
	if len(cwd) >= 2 && hookAlpha(cwd[0]) && cwd[1] == 58 {
		return cwd[:2]
	}
	return "/"
}

func hookHasWinGlobalroot(p string) bool {
	low := rt.AsciiLower(rt.Replace(p, "\\", "/"))
	return strings.HasPrefix(low, "//?/globalroot") || strings.HasPrefix(low, "//./globalroot") || strings.Contains(low, "/globalroot/")
}

func hookTrimWinSeg(raw string) string {
	end, ok := rt.Find(raw, ":")
	if !ok {
		end = len(raw)
	}
	for end > 0 && (raw[end-1] == 46 || raw[end-1] == 32) {
		end--
	}
	return raw[:end]
}

func hookHasHoldoutSegment(cands [][]string) bool {
	for _, segs := range cands {
		for _, seg := range segs {
			clean := rt.AsciiLower(hookTrimWinSeg(seg))
			if clean == hookHoldoutDir || clean == hookHoldoutFallback {
				return true
			}
		}
	}
	return false
}

func hookStripWinDeviceNamespace(text string) string {
	if !strings.HasPrefix(text, "//?/") && !strings.HasPrefix(text, "//./") {
		return text
	}
	rest := text[4:len(text)]
	lower := rt.AsciiLower(rest)
	if strings.HasPrefix(lower, "unc/") {
		return "//" + rest[4:len(rest)]
	}
	if !strings.HasPrefix(lower, "globalroot/") {
		return rest
	}
	tail := rest[11:len(rest)]
	if strings.HasPrefix(rt.AsciiLower(tail), "??/unc/") {
		return "//" + tail[7:len(tail)]
	}
	if strings.HasPrefix(tail, "??/") {
		return tail[3:len(tail)]
	}
	if found := findRule(compileRule("(?i)^device/harddiskvolume\\d+/"), tail, 0); found != nil {
		return "/" + tail[found.End:len(tail)]
	}
	return "/" + tail
}

func hookPrepPath(p string) string {
	text := rt.Replace(p, "\\", "/")
	if strings.HasPrefix(rt.AsciiLower(text), "file://") {
		if found := findRule(compileRule("(?i)^file:/{2,3}(?:localhost/)?"), text, 0); found != nil {
			text = "/" + text[found.End:len(text)]
		}
	}
	if len(text) >= 3 && text[0] == 47 && hookAlpha(text[1]) && text[2] == 58 {
		text = text[1:len(text)]
	}
	if strings.HasPrefix(text, "//") {
		text = hookStripWinDeviceNamespace(text)
		if found := findRule(compileRule("^//[^/]+/([A-Za-z])\\$(/|$)"), text, 0); found != nil {
			text = found.Groups[1] + ":" + found.Groups[2] + text[found.End:len(text)]
		}
	}
	if sys.Target() == sys.Windows && strings.HasPrefix(text, "/") {
		if found := findRule(compileRule("^/(?:mnt|cygdrive)/([A-Za-z])(/|$)"), text, 0); found != nil {
			return found.Groups[1] + ":" + found.Groups[2] + text[found.End:len(text)]
		}
		if len(text) >= 3 && hookAlpha(text[1]) && text[2] == 47 {
			return text[1:2] + ":" + text[2:len(text)]
		}
	}
	return text
}

func hookAppendSegs(text string, start int, caseless bool, segs *[]string) {
	for _, raw := range rt.Split(text[start:len(text)], "/") {
		if raw == "" || raw == "." {
			continue
		}
		if raw == ".." {
			if len(*segs) > 1 {
				_, _ = rt.Pop(segs)
			}
			continue
		}
		var seg string
		if sys.Target() == sys.Windows {
			seg = hookTrimWinSeg(raw)
		} else {
			seg = raw
		}
		if !(seg == "") {
			var v string
			if caseless {
				v = rt.AsciiLower(seg)
			} else {
				v = seg
			}
			*segs = append(*segs, v)
		}
	}
}

func hookToSegs(h *Host, p string) *[]string {
	text := hookPrepPath(p)
	root := "/"
	start := 0
	if len(text) >= 2 && hookAlpha(text[0]) && text[1] == 58 && (len(text) == 2 || text[2] == 47) {
		root = text[:2]
		start = 2
	} else if strings.HasPrefix(text, "/") {
		if sys.Target() == sys.Windows {
			root = hookCurrentDrivePrefix(h)
		}
	} else {
		return nil
	}
	caseless := sys.Target() == sys.Windows || sys.Target() == sys.MacOS
	var v string
	if caseless {
		v = rt.AsciiLower(root)
	} else {
		v = root
	}
	segs := []string{v}
	hookAppendSegs(text, start, caseless, &segs)
	return new(segs)
}

func hookJoinSegs(segs []string) string {
	if len(segs) == 0 {
		return "/"
	}
	var v string
	if segs[0] == "/" {
		v = ""
	} else {
		v = segs[0]
	}
	var out strings.Builder
	out.WriteString(v)
	out.WriteString("/")
	end := len(segs)
	for i := 1; i < end; i++ {
		if i > 1 {
			out.WriteString("/")
		}
		out.WriteString(segs[i])
	}
	return out.String()
}

func hookToAbsSegs(h *Host, text string, cwd []string) []string {
	if found := hookToSegs(h, text); found != nil {
		return *found
	}
	found2 := hookToSegs(h, hookJoinSegs(cwd)+"/"+hookPrepPath(text))
	if found2 == nil {
		found2 = new(slices.Clone(cwd))
	}
	return *found2
}

func hookStartsWithSegs(segs, prefixValue []string) bool {
	if len(segs) < len(prefixValue) {
		return false
	}
	for i := range len(prefixValue) {
		if segs[i] != prefixValue[i] {
			return false
		}
	}
	return true
}

func hookUniqueSegs(h *Host, paths []string) [][]string {
	var found [][]string
	for _, path := range paths {
		v, err := realPath(h, path)
		if err != nil {
			v = path
		}
		for _, candidate := range []string{path, v} {
			found2 := hookToSegs(h, candidate)
			if found2 == nil {
				continue
			}
			if !rt.Contains(found, *found2) {
				found = append(found, *found2)
			}
		}
	}
	return found
}

func hookHasGlob(s string) bool {
	return strings.Contains(s, "*") || strings.Contains(s, "?") || strings.Contains(s, "[")
}

func hookExpandBraces(text string, capValue int) []string {
	if !strings.Contains(text, "{") {
		return []string{text}
	}
	re := compileRule("\\{([^{}]*,[^{}]*)\\}")
	pending := []string{text}
	var out []string
	for len(out) < capValue && !(len(pending) == 0) {
		item, ok := rt.Pop(&pending)
		if !ok {
			break
		}
		found := findRule(re, item, 0)
		if found == nil {
			out = append(out, item)
			continue
		}
		alts := rt.Split(found.Groups[1], ",")
		count := min(capValue-len(out), len(alts))
		for i := range count {
			pending = append(pending, item[:found.Start]+alts[count-i-1]+item[found.End:len(item)])
		}
	}
	return out
}

func hookNetworkScheme(word string, colon int) bool {
	if !strings.HasPrefix(word[colon:len(word)], "://") {
		return false
	}
	start := colon
	for start > 0 && hookAlpha(word[start-1]) {
		start--
	}
	subject := rt.AsciiLower(word[start:colon])
	switch subject {
	case "http", "https", "ws", "wss", "ftp":
		return true
	default:
		return false
	}
}

func hookWordVariants(word string) []string {
	var out []string
	if word == "" {
		return out
	}
	out = append(out, word)
	for i := range len(word) - 1 {
		if word[i] == 61 {
			out = append(out, word[i+1:len(word)])
		}
	}
	for i := range len(word) - 1 {
		if word[i] != 58 {
			continue
		}
		next := word[i+1]
		if next != 126 && next != 36 && next != 37 && next != 47 && next != 92 {
			continue
		}
		if !hookNetworkScheme(word, i) {
			out = append(out, word[i+1:len(word)])
		}
	}
	return out
}

func hookSegMatch(glob, name string) bool {
	if !hookHasGlob(glob) {
		return glob == name
	}
	if strings.HasPrefix(name, ".") && (strings.HasPrefix(glob, "*") || strings.HasPrefix(glob, "?") || strings.HasPrefix(glob, "[")) {
		return false
	}
	// Class negation accepts both spellings. Treat malformed ranges conservatively.
	pat := rt.Replace(glob, "[^", "[!")
	i := 0
	for i < len(pat) {
		if pat[i] != 91 {
			i++
			continue
		}
		i++
		if i < len(pat) && pat[i] == 33 {
			i++
		}
		if i < len(pat) && pat[i] == 93 {
			return true
		}
		for i < len(pat) && pat[i] != 93 {
			low := rt.DecodeChar(pat, i)
			i += low.Len
			if i+1 < len(pat) && pat[i] == 45 && pat[i+1] != 93 {
				high := rt.DecodeChar(pat, i+1)
				if high.C < low.C {
					return true
				}
				i += 1 + high.Len
			}
		}
	}
	return simFnmatch(name, pat)
}

func hookNamedLiteral(seg string) bool {
	if !hookHasGlob(seg) {
		return true
	}
	for i := range len(seg) {
		subject := seg[i]
		switch subject {
		case 46, 42, 63, 91, 93, 33, 94, 45:
			continue
		default:
			return true
		}
	}
	return false
}

func hookGlobMatchSegs(glob, root []string) bool {
	n := len(root)
	reach := rt.Filled[bool](n+1, false)
	reach[0] = true
	doubleStar := false
	for _, pat := range glob {
		if reach[n] {
			return true
		}
		if pat == "**" {
			if doubleStar {
				continue
			}
			for j := range n {
				if reach[j] {
					reach[j+1] = true
				}
			}
			if reach[n] {
				return true
			}
			doubleStar = true
		} else {
			doubleStar = false
			for i := range n {
				j := n - i
				reach[j] = reach[j-1] && hookSegMatch(pat, root[j-1])
			}
			reach[0] = false
		}
	}
	return reach[n] && !(len(glob) == 0) && hookNamedLiteral(glob[len(glob)-1])
}

func hookOptIs(token, full string, minLen int) bool {
	v, ok := rt.Find(token, "=")
	if !ok {
		v = len(token)
	}
	name := token[:v]
	return strings.HasPrefix(name, "--") && len(name) >= minLen && strings.HasPrefix(full, name)
}

func hookMatchPrefixSlashOrEnd(re Pattern, item string) *int {
	found := findRule(re, item, 0)
	if found == nil {
		return nil
	}
	if found.End == len(item) || item[found.End] == 47 {
		return new(found.End)
	}
	return nil
}

func hookHomeSpelling() Pattern {
	return compileRule(`(?i)^(?:~|\$\{?(?:home|userprofile)\}?|%(?:home|userprofile)%|\$\{?env:(?:home|userprofile)\}?|%homedrive%%homepath%|\$\{?(?:env:)?homedrive\}?\$\{?(?:env:)?homepath\}?)`)
}

type HookHoldoutScan struct {
	Homes           []string
	Cwd             []string
	Roots           [][]string
	Tmp             [][]string
	RealBudget      int
	RealCache       rt.Map[string, *[]string]
	BudgetExhausted bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *HookHoldoutScan) SetDefaults() {
	v.RealBudget = 200
}

func hookHoldoutScan(h *Host, cwd string) HookHoldoutScan {
	homes := hookHomeDirs(h)
	found2 := hookToSegs(h, cwd)
	if found2 == nil {
		v, err := h.Fs.Resolve(".")
		if err != nil {
			v = "/"
		}
		found := hookToSegs(h, v)
		if found == nil {
			found = new([]string{"/"})
		}
		found2 = new(*found)
	}
	cwdSegs := *found2
	var stores []string
	temp := []string{"/tmp", "/var/tmp", "/private/tmp", "/var/folders", "/private/var/folders", "c:/windows/temp"}
	for _, home := range homes {
		stores = append(stores, nativeJoin(home, hookHoldoutDir))
		temp = append(temp, nativeJoin(home, "AppData/Local/Temp"))
	}
	local := rt.Or(h.Env.Var("LOCALAPPDATA"), "")
	if !(local == "") {
		stores = append(stores, nativeJoin(local, hookHoldoutFallback))
	}
	stores = append(stores, "/tmp/"+hookHoldoutFallback)
	return HookHoldoutScan{Homes: homes, Cwd: cwdSegs, Roots: hookUniqueSegs(h, stores), Tmp: hookUniqueSegs(h, temp), RealBudget: 200}
}

func hookExpand(h *Host, scan HookHoldoutScan, item string) []string {
	if !strings.HasPrefix(item, "~") && !strings.HasPrefix(item, "$") && !strings.HasPrefix(item, "%") {
		return []string{item}
	}
	if found := hookMatchPrefixSlashOrEnd(hookHomeSpelling(), item); found != nil {
		var paths []string
		for _, home := range scan.Homes {
			paths = append(paths, home+item[*found:len(item)])
		}
		if !(len(paths) == 0) {
			return paths
		}
	}
	re := compileRule(`(?i)^(?:\$\{?(?:env:)?localappdata\}?|%localappdata%)`)
	if found2 := hookMatchPrefixSlashOrEnd(re, item); found2 != nil {
		local := rt.Or(h.Env.Var("LOCALAPPDATA"), "")
		if !(local == "") {
			return []string{local + item[*found2:len(item)]}
		}
	}
	return []string{item}
}

func hookResolveRealCached(h *Host, scan *HookHoldoutScan, text string, cwd []string, braceVariant bool) *[]string {
	raw := hookPrepPath(text)
	if !strings.Contains(raw, "/") || hookHasGlob(text) {
		return nil
	}
	var full string
	if hookToSegs(h, raw) != nil {
		full = raw
	} else {
		full = hookJoinSegs(cwd) + "/" + raw
	}
	v, v2 := scan.RealCache.GetClone(full)
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		return result.Value
	}
	if braceVariant && rt.Try(h.Fs.Lstat(full)).Err != nil {
		return nil
	}
	if scan.RealBudget == 0 {
		scan.BudgetExhausted = true
		return nil
	}
	scan.RealBudget--
	v3, err := realPath(h, full)
	if err != nil {
		v3 = full
	}
	resolved := hookToSegs(h, v3)
	scan.RealCache.Insert(full, rt.Clone(resolved))
	return resolved
}

func hookAddCandidate(h *Host, scan *HookHoldoutScan, text string, cwd []string, multiple bool, found *[][]string) {
	abs := hookToAbsSegs(h, text, cwd)
	if !rt.Contains(*found, abs) {
		*found = append(*found, abs)
	}
	if found2 := hookResolveRealCached(h, scan, text, cwd, multiple); found2 != nil && !rt.Contains(*found, *found2) {
		*found = append(*found, *found2)
	}
}

func hookCandidates(h *Host, scan *HookHoldoutScan, word string, cwd []string) [][]string {
	var found [][]string
	for _, variant := range hookWordVariants(rt.Replace(word, "\\", "/")) {
		items := hookExpandBraces(variant, 64)
		for _, item := range items {
			for _, text := range hookExpand(h, *scan, item) {
				hookAddCandidate(h, scan, text, cwd, len(items) > 1, &found)
			}
		}
	}
	return found
}

func hookReaches(scan HookHoldoutScan, cands [][]string) bool {
	for _, candidate := range cands {
		for _, root := range scan.Roots {
			if hookGlobMatchSegs(candidate, root) {
				return true
			}
		}
	}
	return false
}

func hookAbove(scan HookHoldoutScan, cands [][]string, widen bool) bool {
	for _, candidate := range cands {
		head := hookLiteralHead(candidate)
		if !widen && len(head) < len(candidate) {
			continue
		}
		for _, root := range scan.Roots {
			if hookStartsWithSegs(root, head) {
				return true
			}
		}
	}
	return false
}

func hookInTmp(scan HookHoldoutScan, segs []string) bool {
	if hookStartsWithSegs(segs, scan.Cwd) {
		return false
	}
	for _, temp := range scan.Tmp {
		if hookStartsWithSegs(segs, temp) {
			return true
		}
	}
	return false
}
