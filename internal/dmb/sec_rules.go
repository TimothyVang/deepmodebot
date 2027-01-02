package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type SecFinding struct {
	File     string `json:"file,required"`
	Line     int    `json:"line,required"`
	Severity string `json:"severity,required"`
	Rule     string `json:"rule,required"`
	Cwe      string `json:"cwe,required"`
	Message  string `json:"message,required"`
}

type SecRule struct {
	Exts     []string
	Pattern  Pattern
	Severity string
	Rule     string
	Cwe      string
	Message  string
	Unless   []string
}

var secExts []string = []string{"py", "js", "ts", "mjs", "cjs", "jsx", "tsx", "svelte", "vue", "go", "rs"}

const secEnvNames string = "(?:NEXT_PUBLIC|VITE|EXPO_PUBLIC|NUXT_PUBLIC)_[A-Z0-9_]*(?:SECRET|PRIVATE_KEY|SERVICE_ROLE|DATABASE_URL|WEBHOOK_SECRET)[A-Z0-9_]*"

func secPythonRules() []SecRule {
	return []SecRule{SecRule{
		Exts:     []string{"py"},
		Pattern:  compileRule(`\bpickle\.loads?\s*\(`),
		Severity: "warning",
		Rule:     "unsafe-pickle-loads",
		Cwe:      "CWE-502",
		Message:  "pickle.load/loads executes arbitrary code on untrusted bytes; verify trust boundary",
	}, SecRule{
		Exts:     []string{"py"},
		Pattern:  compileRule(`(?i)\b(?:cursor|conn|db|session)\.execute\s*\(\s*f['"](?:SELECT|INSERT|UPDATE|DELETE|DROP)\b`),
		Severity: "error",
		Rule:     "sql-fstring-interpolation",
		Cwe:      "CWE-89",
		Message:  "SQL query built via Python f-string inside .execute(); bind parameters instead",
	}, SecRule{
		Exts:     []string{"py"},
		Pattern:  compileRule(`\bsubprocess\.(?:run|Popen|call|check_output|check_call)\s*\(\s*f['"].*shell\s*=\s*True`),
		Severity: "warning",
		Rule:     "subprocess-shell-fstring",
		Cwe:      "CWE-78",
		Message:  "subprocess call combines f-string command interpolation with shell=True; pass an argv list with shell=False",
	}}
}

func secScriptRules() []SecRule {
	return []SecRule{SecRule{
		Exts:     []string{"js", "ts", "mjs", "cjs", "jsx", "tsx"},
		Pattern:  compileRule("(?i)\\b(?:db|pool|client|conn|sql)\\.(?:query|execute)\\s*\\(\\s*`\\s*(?:SELECT|INSERT|UPDATE|DELETE|DROP)\\b[^`]*\\$\\{"),
		Severity: "error",
		Rule:     "sql-template-interpolation",
		Cwe:      "CWE-89",
		Message:  "SQL query built via template literal interpolation; use parameterized placeholders",
	}, SecRule{
		Exts:     []string{"js", "ts", "mjs", "cjs"},
		Pattern:  compileRule("\\b(?:exec|execSync)\\s*\\(\\s*`[^`]*\\$\\{"),
		Severity: "warning",
		Rule:     "command-injection-exec",
		Cwe:      "CWE-78",
		Message:  "Shell command built via template literal interpolation; use execFile/spawn with an argument array",
	}, SecRule{
		Exts:     []string{"js", "ts", "jsx", "tsx", "svelte", "vue"},
		Pattern:  compileRule("(?:dangerouslySetInnerHTML\\s*=\\s*\\{\\s*\\{\\s*__html\\s*:|\\.innerHTML\\s*=\\s*(?:`[^`]*\\$\\{|[^'\"`;\\n]+\\+))"),
		Severity: "warning",
		Rule:     "xss-inner-html",
		Cwe:      "CWE-79",
		Message:  "Unsanitized HTML sink (dangerouslySetInnerHTML / innerHTML); sanitize with DOMPurify or render text nodes",
		Unless:   []string{"DOMPurify", "sanitize"},
	}, SecRule{
		Exts:     []string{"js", "ts", "mjs", "cjs", "jsx", "tsx", "svelte", "vue"},
		Pattern:  compileRule(`\bdangerouslyAllowBrowser\s*:\s*true\b`),
		Severity: "error",
		Rule:     "llm-sdk-browser-key-exposure",
		Cwe:      "CWE-798",
		Message:  "LLM SDK dangerouslyAllowBrowser: true leaks provider API keys to browser clients; proxy via server route",
	}}
}

func secSharedRules() []SecRule {
	return []SecRule{SecRule{
		Exts:     []string{"py", "js", "ts", "mjs", "cjs"},
		Pattern:  compileRule(`\b(?:hmac_digest|expected_sig|expected_hmac|webhook_sig|signature_hex)\s*(?:===|!==|==|!=)\s*\w+`),
		Severity: "error",
		Rule:     "non-constant-time-secret-eq",
		Cwe:      "CWE-208",
		Message:  "Comparing cryptographic MAC/signature digests with == leaks timing; use hmac.compare_digest / crypto.timingSafeEqual",
	}, SecRule{
		Exts:     []string{"py", "js", "ts", "mjs", "cjs"},
		Pattern:  compileRule("(?:requests\\.(?:get|post|put|delete|request)\\s*\\(\\s*f['\"]https?://|fetch\\s*\\(\\s*`https?://[^`]*\\$\\{(?:req\\.|request\\.|url|target))"),
		Severity: "warning",
		Rule:     "ssrf-unvalidated-fetch",
		Cwe:      "CWE-918",
		Message:  "Outbound HTTP request interpolates dynamic URL; validate host against an allowlist and block private IPs",
	}, SecRule{
		Exts:     slices.Clone(secExts),
		Pattern:  compileRule(`(?:verify\s*=\s*False\b|rejectUnauthorized\s*:\s*false\b|NODE_TLS_REJECT_UNAUTHORIZED\s*=\s*['"]0['"]|InsecureSkipVerify\s*:\s*true\b|danger_accept_invalid_certs\s*\(\s*true\s*\))`),
		Severity: "error",
		Rule:     "tls-verify-disabled",
		Cwe:      "CWE-295",
		Message:  "TLS certificate verification is disabled; remove bypass and configure trusted CA roots",
	}, SecRule{
		Exts:     []string{"py", "js", "ts", "mjs", "cjs", "jsx", "tsx", "svelte", "vue"},
		Pattern:  compileRule("\\b" + secEnvNames + "\\b"),
		Severity: "error",
		Rule:     "client-bundle-secret-env",
		Cwe:      "CWE-200",
		Message:  "Client-bundled public env prefix exposes server secret/key/DB credential to browser bundles; keep server-only",
	}}
}

type SecRules struct {
	Code      []SecRule
	YamlLoad  Pattern
	EnvSecret Pattern
	Literal   Pattern
	Wrangler  Pattern
	Trigger   Pattern
	HeadRef   Pattern
	Uses      Pattern
	Sha       Pattern
	EventText Pattern
	Run       Pattern
}

func secRules() SecRules {
	code := secPythonRules()
	for _, rule := range secScriptRules() {
		code = append(code, rt.Clone(rule))
	}
	for _, rule2 := range secSharedRules() {
		code = append(code, rt.Clone(rule2))
	}
	pem := []string{"-----BEGIN ", "(?:RSA |EC |OPENSSH )?", "PRIVATE", " KEY-----"}
	fields := `issue\.title|issue\.body|pull_request\.title|pull_request\.body|pull_request\.head\.ref|pull_request\.head\.label|comment\.body|review\.body|commits\[[^\]]*\]\.message|head_commit\.message|discussion\.title|discussion\.body`
	return SecRules{
		Code:      code,
		YamlLoad:  compileRule(`\byaml\.load\s*\(([^)]*)\)`),
		EnvSecret: compileRule("^\\s*(?:export\\s+)?" + secEnvNames + "\\s*="),
		Literal:   compileRule(`\bAKIA[0-9A-Z]{16}\b|\bghp_[A-Za-z0-9]{36}\b|\bsk_live_[A-Za-z0-9]{16,}\b|` + strings.Join(pem, "")),
		Wrangler:  compileRule(`(?i)['"]?([A-Za-z0-9_]+)['"]?\s*[:=]\s*['"]([^'"]{6,})['"]`),
		Trigger:   compileRule("^\\s*pull_request_target\\s*:"),
		HeadRef:   compileRule(`github\.event\.pull_request\.head\.(?:sha|ref)`),
		Uses:      compileRule(`^\s*-?\s*uses:\s*['"]?([^#'"\s]+)['"]?`),
		Sha:       compileRule("(?i)^[0-9a-f]{40}$"),
		EventText: compileRule(`(?i)\$\{\{\s*github\.event\.(?:` + fields + `)\s*\}\}`),
		Run:       compileRule(`^\s*-?\s*run\s*:`),
	}
}

func secHashesAfter(line string, from, limit int) int {
	count := 0
	for count < limit && from+count < len(line) && line[from+count] == 35 {
		count++
	}
	return count
}

func secRustLiteralEnd(line string, quote int) int {
	hashes := 0
	for hashes < quote && line[quote-1-hashes] == 35 {
		hashes++
	}
	raw := hashes < quote && line[quote-1-hashes] == 114
	var needed int
	if raw {
		needed = hashes
	} else {
		needed = 0
	}
	end := quote + 1
	for end < len(line) {
		if !raw && line[end] == 92 {
			end += 2
			continue
		}
		if line[end] == 34 && secHashesAfter(line, end+1, needed) == needed {
			return end + 1
		}
		end++
	}
	return len(line)
}

func secQuoteChar(line string, at int) bool {
	return at+2 < len(line) && line[at] == 39 && line[at+1] == 34 && line[at+2] == 39
}

// Rust scanners name these APIs in strings, so blank literals before matching calls.
func secRustLine(line string) string {
	out := []byte(nil)
	i := 0
	for i < len(line) {
		b := line[i]
		var end int
		if secQuoteChar(line, i) {
			end = i + 3
		} else if b == 34 {
			end = secRustLiteralEnd(line, i)
		} else {
			end = i
		}
		if end == i {
			out = append(out, b)
			i++
			continue
		}
		for i < end {
			out = append(out, 32)
			i++
		}
	}
	v, _ := rt.Text(out)
	return v
}

func secYamlLine(rules SecRules, rel, line string, number int, out *[]SecFinding) {
	from := 0
	for {
		found := findRule(rules.YamlLoad, line, from)
		if found == nil {
			break
		}
		if !strings.Contains(found.Groups[1], "SafeLoader") {
			*out = append(*out, SecFinding{
				File:     rel,
				Line:     number,
				Severity: "error",
				Rule:     "unsafe-yaml-load",
				Cwe:      "CWE-502",
				Message:  "yaml.load() without SafeLoader executes arbitrary Python objects; use yaml.safe_load()",
			})
		}
		from = found.End
	}
}

func secLiteralLine(rules SecRules, raw string) bool {
	trim := rt.Trim(raw)
	return !strings.HasPrefix(trim, "#") && !strings.HasPrefix(trim, "//") && !strings.Contains(raw, "Regex::new") && !strings.Contains(raw, "re.compile") && findRule(rules.Literal, raw, 0) != nil
}

func secInRanges(ranges []SlopRange, line int) bool {
	for _, rangeValue := range ranges {
		if line >= rangeValue.Start && line <= rangeValue.End {
			return true
		}
	}
	return false
}

func secCodeLine(rules SecRules, rel string, ext, source string, number int, out *[]SecFinding) {
	var line string
	if ext == "rs" {
		line = secRustLine(source)
	} else {
		line = source
	}
	if ext == "py" {
		secYamlLine(rules, rel, line, number, out)
	}
	for _, rule := range rules.Code {
		if !slices.Contains(rule.Exts, ext) || perfMatches(line, rule.Unless) {
			continue
		}
		if findRule(rule.Pattern, line, 0) != nil {
			*out = append(*out, SecFinding{File: rel, Line: number, Severity: rule.Severity, Rule: rule.Rule, Cwe: rule.Cwe, Message: rule.Message})
		}
	}
}

func secScanCode(rules SecRules, rel string, ext, text string) []SecFinding {
	var out []SecFinding
	var clean string
	if ext == "py" {
		clean = pyStrip(text, true)
	} else {
		clean = gateCSource(text, true, false)
	}
	var ranges []SlopRange
	if ext == "rs" {
		ranges = slopRustRanges(text)
	} else {
		ranges = []SlopRange{}
	}
	raw := rt.Lines(text)
	number := 0
	for _, line := range rt.Lines(clean) {
		number++
		if rt.Trim(line) == "" || secInRanges(ranges, number) {
			continue
		}
		secCodeLine(rules, rel, ext, line, number, &out)
		if number <= len(raw) && secLiteralLine(rules, raw[number-1]) {
			out = append(out, SecFinding{
				File:     rel,
				Line:     number,
				Severity: "error",
				Rule:     "hardcoded-secret-literal",
				Cwe:      "CWE-798",
				Message:  "Hardcoded secret or private key material detected; load from secret manager or environment",
			})
		}
	}
	return out
}
