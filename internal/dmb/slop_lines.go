package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func slopQuote(c byte) bool {
	return c == 34 || c == 39 || c == 96
}

func slopUnquoted(line, needle string) bool {
	i := 0
	for i < len(line) {
		v, ok := rt.Find(line[i:len(line)], needle)
		if !ok {
			break
		}
		at := v + i
		i = at + len(needle)
		if at == 0 || i == len(line) || !slopQuote(line[at-1]) || !slopQuote(line[i]) {
			return true
		}
	}
	return false
}

func slopIdent(c byte) bool {
	return rt.IsASCIIAlnum(c) || c == 95 || c == 36
}

func slopJsQuoted(line string, i *int, quote *byte, out *string) {
	c := line[*i]
	if c == 92 && *i+1 < len(line) {
		*out += "  "
		*i += 2
		return
	}
	if c == *quote {
		*out += line[*i : *i+1]
		*quote = 0
	} else {
		*out += " "
	}
	*i++
}

func slopJs(line string) string {
	out := ""
	var quote byte
	i := 0
	for i < len(line) {
		c := line[i]
		if quote != 0 {
			slopJsQuoted(line, &i, &quote, &out)
			continue
		}
		if c == 47 && i+1 < len(line) {
			if line[i+1] == 47 {
				break
			}
			if line[i+1] == 42 {
				v, ok := rt.Find(line[i+2:len(line)], "*/")
				if !ok {
					break
				}
				span := v + 4
				out += " "
				i += span
				continue
			}
		}
		if slopQuote(c) {
			quote = c
		}
		start := i
		i++
		for i < len(line) && line[i] >= 128 && line[i] < 192 {
			i++
		}
		out += line[start:i]
	}
	return out
}

func slopWords(line, word string) []int {
	i := 0
	var ends []int
	for i < len(line) {
		v, ok := rt.Find(line[i:len(line)], word)
		if !ok {
			break
		}
		at := i + v
		i = at + len(word)
		if at > 0 && slopIdent(line[at-1]) {
			continue
		}
		if i == len(line) || !slopIdent(line[i]) {
			ends = append(ends, i)
		}
	}
	return ends
}

func slopPublicName(line string, at, i int) bool {
	end := i
	valid := true
	for end < len(line) && slopIdent(line[end]) {
		c := line[end]
		if c == 36 || c >= 97 && c <= 122 {
			valid = false
		}
		end++
	}
	if valid {
		name := line[at:end]
		for _, key := range []string{"SECRET", "PRIVATE_KEY", "SERVICE_ROLE", "DATABASE_URL", "WEBHOOK_SECRET"} {
			if strings.Contains(name, key) {
				return true
			}
		}
	}
	return false
}

func slopClientVar(line string) bool {
	for _, prefixValue := range []string{"NEXT_PUBLIC_", "VITE_", "EXPO_PUBLIC_", "NUXT_PUBLIC_"} {
		i := 0
		for i < len(line) {
			v, ok := rt.Find(line[i:len(line)], prefixValue)
			if !ok {
				break
			}
			at := i + v
			i = at + len(prefixValue)
			if at > 0 && slopIdent(line[at-1]) {
				continue
			}
			if slopPublicName(line, at, i) {
				return true
			}
		}
	}
	return false
}

func slopWordPrefix(value, word string) bool {
	return strings.HasPrefix(value, word) && (len(word) == len(value) || !slopIdent(value[len(word)]))
}

func slopBrowser(js string) bool {
	for _, end := range slopWords(js, "dangerouslyAllowBrowser") {
		rest := rt.Trim(js[end:len(js)])
		if strings.HasPrefix(rest, ":") && slopWordPrefix(rt.Trim(rest[1:len(rest)]), "true") {
			return true
		}
	}
	return false
}

func slopSpaceAfter(s string, n int) bool {
	return n < len(s) && (s[n] == 32 || s[n] == 9)
}

func slopWorkersClass(js string) bool {
	for _, end := range slopWords(js, "class") {
		if !slopSpaceAfter(js, end) {
			continue
		}
		body := js[end:len(js)]
		v, ok := rt.Find(body, "{")
		if !ok {
			v = len(body)
		}
		header := body[:v]
		for _, pos := range slopWords(header, "implements") {
			if slopSpaceAfter(header, pos) && !(len(slopWords(header[pos:len(header)], "DurableObject")) == 0) {
				return true
			}
		}
	}
	return false
}

func slopWorkersCtx(js string) bool {
	for _, decl := range []string{"let", "var", "const"} {
		for _, end := range slopWords(js, decl) {
			rest := rt.Trim(js[end:len(js)])
			if !strings.HasPrefix(rest, "{") {
				continue
			}
			closeValue, ok := rt.Find(rest, "}")
			if !ok {
				continue
			}
			if len(slopWords(rest[1:closeValue], "waitUntil")) == 0 {
				continue
			}
			rhs := rt.Trim(rest[closeValue+1 : len(rest)])
			if strings.HasPrefix(rhs, "=") && slopWordPrefix(rt.Trim(rhs[1:len(rhs)]), "ctx") {
				return true
			}
		}
	}
	return false
}

func slopKeyChars(line, prefixValue string, start, n int) bool {
	end := start + n
	for i := start; i < end; i++ {
		c := line[i]
		if prefixValue == "AKIA" {
			if !(c >= 65 && c <= 90 || c >= 48 && c <= 57) {
				return false
			}
		} else if !rt.IsASCIIAlnum(c) && c != 95 && c != 45 {
			return false
		}
	}
	return true
}

func slopKey(line string) (string, string) {
	if strings.HasPrefix(rt.Trim(line), "re.compile(") || strings.Contains(line, "SECRET_PATTERNS") {
		return "", ""
	}
	v, v2 := rt.Find(line, "-----BEGIN ")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		before := rt.Trim(line[:result.Value])
		if strings.Contains(line, "PRIVATE KEY-----") && !strings.HasSuffix(before, "\"") && !strings.HasSuffix(before, "'") {
			return "secret-private-key", "Private key PEM block detected."
		}
	}
	keys := []rt.Tuple4[string, int, string, string]{rt.Tuple4[string, int, string, string]{A: "AKIA", B: 16, C: "secret-aws-key", D: "Hardcoded AWS access key detected."}, rt.Tuple4[string, int, string, string]{A: "ghp_", B: 30, C: "secret-github-token", D: "Hardcoded GitHub PAT detected."}, rt.Tuple4[string, int, string, string]{A: "github_pat_", B: 20, C: "secret-github-token", D: "Hardcoded GitHub PAT detected."}, rt.Tuple4[string, int, string, string]{A: "sk-ant-", B: 20, C: "secret-anthropic-key", D: "Hardcoded Anthropic API key detected."}, rt.Tuple4[string, int, string, string]{A: "sk-proj-", B: 20, C: "secret-openai-key", D: "Hardcoded OpenAI API key detected."}, rt.Tuple4[string, int, string, string]{A: "AIza", B: 35, C: "secret-google-key", D: "Hardcoded Google API key detected."}, rt.Tuple4[string, int, string, string]{A: "sk_live_", B: 16, C: "secret-stripe-key", D: "Hardcoded Stripe live key detected."}}
	for _, key := range keys {
		prefixValue, n, rule, msg := key.A, key.B, key.C, key.D
		v3, ok := rt.Find(line, prefixValue)
		if !ok {
			continue
		}
		start := v3 + len(prefixValue)
		if start+n > len(line) {
			continue
		}
		valid := slopKeyChars(line, prefixValue, start, n)
		if valid {
			return rule, msg
		}
	}
	return "", ""
}

type SlopRule int

const (
	SlopRuleSupplyChainUnpinnedAction SlopRule = iota
	SlopRuleTsUnsafeCast
	SlopRuleRustProdUnwrap
	SlopRuleGoIgnoredErr
	SlopRuleClientEnvSecret
	SlopRuleLlmBrowserKeyExposure
	SlopRuleWorkersLegacyImplementsDo
	SlopRuleWorkersCtxDestructure
	SlopRuleSecurityUnsafeSink
	SlopRuleSupplyChainDependabotCooldown
)

var slopRuleNames = [...]string{"SupplyChainUnpinnedAction", "TsUnsafeCast", "RustProdUnwrap", "GoIgnoredErr", "ClientEnvSecret", "LlmBrowserKeyExposure", "WorkersLegacyImplementsDo", "WorkersCtxDestructure", "SecurityUnsafeSink", "SupplyChainDependabotCooldown"}

func (v SlopRule) String() string      { return "SlopRule." + slopRuleNames[v] }
func (v SlopRule) EnumNames() []string { return slopRuleNames[:] }

func slopRule(rel string, ln int, kind SlopRule) SlopFinding {
	var rule string
	var severity string
	var message string
	var fix string
	switch kind {
	case SlopRuleSupplyChainUnpinnedAction:
		rule, severity, message, fix = "supply-chain-unpinned-action", "P1", "GitHub Action pinned to mutable @main/@master branch.", "Pin to full 40-char commit SHA with version comment."
	case SlopRuleTsUnsafeCast:
		rule, severity, message, fix = "ts-unsafe-cast", "P1", "Unsafe TypeScript cast added.", "Use a type guard or validated schema."
	case SlopRuleRustProdUnwrap:
		rule, severity, message, fix = "rust-prod-unwrap", "P1", "Unwrap call in non-test Rust code.", "Propagate with `?` or handle explicitly."
	case SlopRuleGoIgnoredErr:
		rule, severity, message, fix = "go-ignored-err", "P1", "Swallowed Go error (`_ = err`).", "Check and return or handle `err`."
	case SlopRuleClientEnvSecret:
		rule, severity, message, fix = "client-env-secret", "P0", "Client-exposed env prefix names a secret/private/DB credential.", "Keep secrets in server-only env vars behind a server route or Action."
	case SlopRuleLlmBrowserKeyExposure:
		rule, severity, message, fix = "llm-browser-key-exposure", "P0", "`dangerouslyAllowBrowser: true` exposes provider API keys in client bundles.", "Proxy LLM SDK calls through a server route or Durable Object."
	case SlopRuleWorkersLegacyImplementsDo:
		rule, severity, message, fix = "workers-legacy-implements-do", "P1", "Legacy `implements DurableObject` omits `this.ctx` and `this.env`.", "Import `DurableObject` from `cloudflare:workers` and use `extends DurableObject<Env>`."
	case SlopRuleWorkersCtxDestructure:
		rule, severity, message, fix = "workers-ctx-destructure", "P1", "Destructuring `waitUntil` from `ctx` throws `Illegal invocation` at runtime.", "Call `ctx.waitUntil(...)` directly on `ctx`."
	case SlopRuleSecurityUnsafeSink:
		rule, severity, message, fix = "security-unsafe-sink", "P1", "Unsafe dynamic sink (`eval`/`innerHTML`/`dangerouslySetInnerHTML`).", "Use textContent or sanitized DOM nodes."
	case SlopRuleSupplyChainDependabotCooldown:
		rule, severity, message, fix = "supply-chain-dependabot-cooldown", "P2", "Dependabot config adds ecosystem without `cooldown` window.", "Add `cooldown: { default-days: 7 }` to mitigate freshly published package compromises."
	}
	return SlopFinding{Severity: severity, Rule: rule, File: rel, Line: ln, Message: message, Fix: fix}
}

func slopAddedConfig(rel string, ln int, line string, workflow, dependabot bool, ecosystem *int, out *[]SlopFinding) {
	key, msg := slopKey(line)
	if !(key == "") {
		*out = append(*out, SlopFinding{
			Severity: "P0",
			Rule:     key,
			File:     rel,
			Line:     ln,
			Message:  msg,
			Fix:      "Remove key material and rotate; load from env or secret manager.",
		})
	}
	if workflow && strings.Contains(line, "uses:") && (strings.Contains(line, "@main") || strings.Contains(line, "@master")) {
		*out = append(*out, slopRule(rel, ln, SlopRuleSupplyChainUnpinnedAction))
	}
	if dependabot && *ecosystem == 0 {
		raw := rt.Trim(line)
		i := 0
		for i < len(raw) && raw[i] == 45 {
			i++
		}
		if strings.HasPrefix(rt.Trim(raw[i:len(raw)]), "package-ecosystem:") {
			*ecosystem = ln
		}
	}
}

func slopAddedCode(rel string, ln int, line, ext string, suppressed []int, out *[]SlopFinding) {
	if slices.Contains(suppressed, ln) {
		*out = append(*out, SlopFinding{
			Severity: "P1",
			Rule:     "suppression-comment",
			File:     rel,
			Line:     ln,
			Message:  slopSuppressionMessage(ext),
			Fix:      "Fix root cause instead of suppressing.",
		})
	}
	if (ext == "ts" || ext == "tsx") && (slopUnquoted(line, " as any") || slopUnquoted(line, " as unknown as ")) {
		*out = append(*out, slopRule(rel, ln, SlopRuleTsUnsafeCast))
	}
	if ext == "rs" && slopUnquoted(line, ".unwrap()") {
		*out = append(*out, slopRule(rel, ln, SlopRuleRustProdUnwrap))
	}
	if ext == "go" && slopUnquoted(line, "_ = err") {
		*out = append(*out, slopRule(rel, ln, SlopRuleGoIgnoredErr))
	}
	if slopClientVar(line) {
		*out = append(*out, slopRule(rel, ln, SlopRuleClientEnvSecret))
	}
}

func slopAddedJs(rel string, ln int, line, ext string, out *[]SlopFinding) {
	js := slices.Contains(slopJsExts, ext)
	if js || ext == "svelte" || ext == "vue" {
		code := slopJs(line)
		if slopBrowser(code) {
			*out = append(*out, slopRule(rel, ln, SlopRuleLlmBrowserKeyExposure))
		}
		if ext == "js" || ext == "mjs" || ext == "ts" || ext == "tsx" {
			if slopWorkersClass(code) {
				*out = append(*out, slopRule(rel, ln, SlopRuleWorkersLegacyImplementsDo))
			}
			if slopWorkersCtx(code) {
				*out = append(*out, slopRule(rel, ln, SlopRuleWorkersCtxDestructure))
			}
		}
		if js && (slopUnquoted(line, ".innerHTML =") || slopUnquoted(line, "dangerouslySetInnerHTML") || slopUnquoted(line, "eval(")) {
			*out = append(*out, slopRule(rel, ln, SlopRuleSecurityUnsafeSink))
		}
	}
}

func slopAddedRules(rel string, ext, text string, added []SlopLine, allowSuppressions bool) []SlopFinding {
	var out []SlopFinding
	if len(added) == 0 {
		return out
	}
	testFile := slopTestFile(rel)
	ranges := slopInlineRanges(ext, text)
	var suppressed []int
	if allowSuppressions || testFile {
		suppressed = []int{}
	} else {
		suppressed = slopSuppressions(ext, text, ranges)
	}
	workflow := (ext == "yml" || ext == "yaml") && strings.HasPrefix(rel, ".github/workflows/")
	dependabot := rel == ".github/dependabot.yml" || rel == ".github/dependabot.yaml"
	ecosystem := 0
	for _, item := range added {
		ln := item.Number
		line := item.Text
		slopAddedConfig(rel, ln, line, workflow, dependabot, &ecosystem, &out)
		if testFile {
			continue
		}
		var inTest bool
		inTest = slopInTestRange(ranges, ln, inTest)
		if inTest {
			continue
		}
		slopAddedCode(rel, ln, line, ext, suppressed, &out)
		slopAddedJs(rel, ln, line, ext, &out)
	}
	if dependabot && !strings.Contains(text, "cooldown:") {
		if ecosystem > 0 {
			out = append(out, slopRule(rel, ecosystem, SlopRuleSupplyChainDependabotCooldown))
		} else {
			out = append(out, SlopFinding{
				Severity: "P2",
				Rule:     "supply-chain-dependabot-cooldown",
				File:     rel,
				Line:     1,
				Message:  "`.github/dependabot.yml` has no `cooldown:` window.",
				Fix:      "Add `cooldown: { default-days: 7 }` to reduce zero-day supply-chain exposure.",
			})
		}
	}
	return out
}

func slopInTestRange(ranges []SlopRange, ln int, inTest bool) bool {
	found := false
	for _, rangeValue := range ranges {
		if ln >= rangeValue.Start && ln <= rangeValue.End {
			inTest = true
			found = true
			break
		}
	}
	if !found {
		inTest = false
	}
	return inTest
}

func slopStub(ext, line string) string {
	if ext == "py" && strings.HasPrefix(rt.Trim(line), "raise NotImplementedError") {
		return "NotImplementedError"
	}
	if ext != "rs" {
		return ""
	}
	code := slopJs(line)
	for _, marker := range []string{"todo!", "unimplemented!"} {
		i := 0
		for i < len(code) {
			pos, ok := rt.Find(code[i:len(code)], marker)
			if !ok {
				break
			}
			i += pos + len(marker)
			if strings.HasPrefix(rt.Trim(code[i:len(code)]), "(") {
				return marker
			}
		}
	}
	return ""
}

func slopStubs(rel string, baseline, text string) []SlopFinding {
	v, _ := rt.Extension(rel)
	ext := rt.AsciiLower(v)
	var old rt.Map[string, int]
	for _, line := range rt.Lines(baseline) {
		key := slopStub(ext, line)
		if !(key == "") {
			v2, _ := old.Get(key)
			old.Insert(key, v2+1)
		}
	}
	var out []SlopFinding
	n := 0
	for _, line2 := range rt.Lines(text) {
		n++
		key := slopStub(ext, line2)
		if key == "" {
			continue
		}
		count, _ := old.Get(key)
		if count > 0 {
			old.Insert(key, count-1)
			continue
		}
		out = append(out, SlopFinding{
			Severity: "P1",
			Rule:     "stub-placeholder",
			File:     rel,
			Line:     n,
			Message:  "New `" + key + "` placeholder.",
			Fix:      "Implement the behavior rather than leaving a placeholder.",
		})
	}
	return out
}
