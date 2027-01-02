package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

var secKeyWords []string = []string{"SECRET", "PRIVATE_KEY", "PASSWORD", "SERVICE_ROLE", "API_KEY", "AUTH_TOKEN", "DATABASE_URL"}

var secKeySuffixes []string = []string{"_HEADER", "_POLICY", "_NAME", "_ENV", "_FORMAT", "_LENGTH", "_TTL", "_ENABLED", "_PREFIX", "_MODE", "_PATH"}

func secWranglerLine(rules SecRules, line string) bool {
	from := 0
	for {
		found := findRule(rules.Wrangler, line, from)
		if found == nil {
			break
		}
		from = found.End
		key := rt.AsciiUpper(found.Groups[1])
		if !perfMatches(key, secKeyWords) {
			continue
		}
		var named bool
		found2 := false
		for _, suffix := range secKeySuffixes {
			if strings.HasSuffix(key, suffix) {
				named = true
				found2 = true
				break
			}
		}
		if !found2 {
			named = false
		}
		value := rt.AsciiUpper(found.Groups[2])
		var sample bool
		found3 := false
		for _, prefixValue := range []string{"<", "${", "YOUR_", "REPLACE_", "CHANGE_ME"} {
			if strings.HasPrefix(value, prefixValue) {
				sample = true
				found3 = true
				break
			}
		}
		if !found3 {
			sample = false
		}
		if !named && !sample {
			return true
		}
	}
	return false
}

func secScanWrangler(rules SecRules, rel, text string) []SecFinding {
	var out []SecFinding
	number := 0
	for _, line := range rt.Lines(text) {
		number++
		trim := rt.Trim(line)
		if strings.HasPrefix(trim, "#") || strings.HasPrefix(trim, "//") {
			continue
		}
		if secWranglerLine(rules, line) {
			out = append(out, SecFinding{
				File:     rel,
				Line:     number,
				Severity: "error",
				Rule:     "wrangler-vars-secret",
				Cwe:      "CWE-798",
				Message:  "Plaintext secret/key configured in Wrangler config; store via `wrangler secret put` instead of `vars`",
			})
		}
	}
	return out
}

func secScanEnv(rules SecRules, rel, text string) []SecFinding {
	var out []SecFinding
	number := 0
	for _, line := range rt.Lines(text) {
		number++
		if findRule(rules.EnvSecret, line, 0) != nil {
			out = append(out, SecFinding{
				File:     rel,
				Line:     number,
				Severity: "error",
				Rule:     "client-bundle-secret-env",
				Cwe:      "CWE-200",
				Message:  "Client-exposed env variable holds a secret/private/DB credential; drop the public prefix",
			})
		}
	}
	return out
}

func secUnpinned(rules SecRules, line string) *string {
	found := findRule(rules.Uses, line, 0)
	if found == nil {
		return nil
	}
	spec := found.Groups[1]
	if strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "docker://") {
		return nil
	}
	at, ok := rt.FindLast(spec, "@")
	if !ok {
		return nil
	}
	v, ok2 := rt.Find(spec, "/")
	if !ok2 {
		v = at
	}
	owner := rt.AsciiLower(spec[:v])
	if owner == "actions" || owner == "github" {
		return nil
	}
	if findRule(rules.Sha, spec[at+1:len(spec)], 0) != nil {
		return nil
	}
	return new(spec)
}

// The mapping starts at the key, after any list dash, so sibling keys end a run block.
func secKeyColumn(line string) int {
	i := 0
	for i < len(line) && (line[i] == 32 || line[i] == 9 || line[i] == 45) {
		i++
	}
	return i
}

func secIndent(line string) int {
	i := 0
	for i < len(line) && (line[i] == 32 || line[i] == 9) {
		i++
	}
	return i
}

func secScanWorkflow(rules SecRules, rel, text string) []SecFinding {
	var out []SecFinding
	trigger := false
	var block *int
	number := 0
	for _, line := range rt.Lines(text) {
		number++
		if findRule(rules.Trigger, line, 0) != nil {
			trigger = true
		}
		if found := secUnpinned(rules, line); found != nil {
			out = append(out, SecFinding{
				File:     rel,
				Line:     number,
				Severity: "warning",
				Rule:     "gha-unpinned-action",
				Cwe:      "CWE-829",
				Message:  "Third-party action '" + *found + "' is not pinned to an immutable 40-char commit SHA",
			})
		}
		injected := findRule(rules.EventText, line, 0) != nil
		if findRule(rules.Run, line, 0) != nil {
			block = new(secKeyColumn(line))
			if injected {
				out = append(out, SecFinding{
					File:     rel,
					Line:     number,
					Severity: "error",
					Rule:     "gha-script-injection",
					Cwe:      "CWE-78",
					Message:  "Untrusted GitHub event field interpolated directly into shell `run:`; pass via `env:` instead",
				})
			}
		} else if block != nil {
			column := *block
			trim := rt.Trim(line)
			if !(trim == "") && !strings.HasPrefix(trim, "#") && secIndent(line) <= column {
				block = nil
			} else if injected {
				out = append(out, SecFinding{
					File:     rel,
					Line:     number,
					Severity: "error",
					Rule:     "gha-script-injection",
					Cwe:      "CWE-78",
					Message:  "Untrusted GitHub event field interpolated inside multi-line `run:` block; pass via `env:` instead",
				})
			}
		}
	}
	if trigger && findRule(rules.HeadRef, text, 0) != nil {
		out = append(out, SecFinding{
			File:     rel,
			Line:     1,
			Severity: "error",
			Rule:     "gha-prt-untrusted-checkout",
			Cwe:      "CWE-829",
			Message:  "Workflow triggers on pull_request_target and checks out untrusted PR head code with base secrets",
		})
	}
	return out
}
