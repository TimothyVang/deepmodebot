package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type ClarifyQuestion struct {
	Options  []string `json:"options,required"`
	Question string   `json:"question,required"`
}

type ClarifyTools struct {
	Agy    string `json:"agy"`
	Claude string `json:"claude"`
	Codex  string `json:"codex"`
	Omp    string `json:"omp"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *ClarifyTools) SetDefaults() {
	v.Agy = "ask_question"
	v.Claude = "AskUserQuestion"
	v.Codex = "request_user_input"
	v.Omp = "ask"
}

type ClarifyReport struct {
	HarnessQuestionTools   ClarifyTools      `json:"harness_question_tools,required"`
	HeadlessFallback       string            `json:"headless_fallback"`
	MaxRounds              int               `json:"max_rounds,required"`
	NeedsClarification     bool              `json:"needs_clarification,required"`
	NeverAskRepoOrDocFacts bool              `json:"never_ask_repo_or_doc_facts"`
	Questions              []ClarifyQuestion `json:"questions,required"`
	Signals                []string          `json:"signals,required"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *ClarifyReport) SetDefaults() {
	v.HeadlessFallback = "select_recommended_and_log"
	v.NeverAskRepoOrDocFacts = true
}

func clarifyMatch(text, pattern string) bool {
	return findRule(compileRule(pattern), text, 0) != nil
}

func clarifyScope(text string) bool {
	if clarifyMatch(text, "(?i)(?:[A-Za-z0-9_./\\\\-]+\\.(?:py|ts|tsx|js|jsx|mjs|cjs|rs|go|luau|lean|tla|md|json|yml|yaml|toml|sql|sh)\\b|https?://\\S+|\\borgs/[A-Za-z0-9_.-]+|#\\d+\\b|\\bPR\\s*#?\\d+\\b|`[^`]+`|\\b(?:postgres|sqlite|redis|stripe|oauth|jwt|cloudflare|vercel|workers|nextjs|react|tailwind|rust|golang|dmb-gate|dmb-net|gap_audit|slop_gate)\\b)") {
		return false
	}
	words := compileRule("[A-Za-z0-9_]+")
	cursor := 0
	for range 5 {
		found := findRule(words, text, cursor)
		if found == nil {
			return true
		}
		cursor = found.End
	}
	return clarifyMatch(text, `(?i)^(?:please\s+|plz\s+|can\s+you\s+)?(?:improve|fix|upgrade|clean(?:\s+up)?|refactor|build|make|update|check|help(?:\s+with)?)(?:\s+(?:it|this|things|stuff|everything|something|the\s+(?:app|repo|code|project|system)|an?\s+(?:app|tool|website|saas)))?(?:\s+(?:better|faster|cleaner|good|now|please|plz))*[?!.]*$`)
}

func analyzeAmbiguity(raw string) jsonx.Value {
	prefixValue := compileRule(`(?i)^\s*(?:/(?:deepmodebot:)?deep\b|\$deepmodebot:(?:deepmodebot|deep)\b)\s*`)
	var start int
	if found := findRule(prefixValue, raw, 0); found != nil {
		start = found.End
	} else {
		start = 0
	}
	cleaned := strings.Join(rt.Fields(raw[start:]), " ")
	var signals []string
	var questions []ClarifyQuestion
	if !(cleaned == "") && !clarifyMatch(cleaned, `(?i)\b(?:don'?t\s+ask|no\s+questions|just\s+do\s+it|do\s+everything\s+on\s+your\s+own|autonomous(?:ly)?|decide\s+yourself)\b`) {
		if clarifyScope(cleaned) {
			signals = append(signals, "underspecified_scope")
			questions = append(questions, ClarifyQuestion{
				Question: "What outcome should /deep prioritize in this run?",
				Options:  []string{"(Recommended) Full repo gap, drift & bug audit followed by Hardcore Mode fixes and verification", "Build a new end-to-end feature or subsystem (specify target workflow)", "Optimize performance, reliability, and test coverage across core modules"},
			})
		}
		if clarifyMatch(cleaned, `(?i)\b(?:not\s+sure\s+(?:whether|if)|should\s+(?:i|we)\b[^?!.]{1,80}\bor\b|either\b[^?!.]{1,60}\bor\b.*\bwhich\b)\b`) {
			signals = append(signals, "explicit_human_choice_fork")
			questions = append(questions, ClarifyQuestion{
				Question: "Which direction should /deep lock in before full-scope execution?",
				Options:  []string{"(Recommended) Prototype/benchmark the leading first-principles architecture and ship the winner", "Keep the smallest backwards-compatible change in the existing module layout"},
			})
		}
		if clarifyMatch(cleaned, `(?i)\b(?:deploy\s+to\s+prod(?:uction)?|publish\s+(?:to\s+)?(?:npm|pypi|crates)|drop\s+table|delete\s+prod(?:uction)?|force[- ]push)\b`) {
			signals = append(signals, "irreversible_or_external_action")
			questions = append(questions, ClarifyQuestion{
				Question: "This prompt touches an external/irreversible boundary; how far should /deep proceed?",
				Options:  []string{"(Recommended) Build, test, and prove everything locally/on a branch, pausing right before external publish/deploy", "Execute the external publish/deploy step in this run as well"},
			})
		}
	}
	needs := !(len(signals) == 0)
	v2 := ClarifyTools{Agy: "ask_question", Claude: "AskUserQuestion", Codex: "request_user_input", Omp: "ask"}
	var v int
	if needs {
		v = 1
	} else {
		v = 0
	}
	report := ClarifyReport{
		HarnessQuestionTools:   v2,
		MaxRounds:              v,
		NeedsClarification:     needs,
		Questions:              questions,
		Signals:                signals,
		HeadlessFallback:       "select_recommended_and_log",
		NeverAskRepoOrDocFacts: true,
	}
	v3, err := jsonx.Parse(jsonx.Encode(report))
	if err != nil {
		if !false {
			panic("assert failed: !false")
		}
		return jsonx.Value{}
	}
	return v3
}
