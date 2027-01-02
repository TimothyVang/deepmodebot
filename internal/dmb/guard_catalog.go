package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type GuardRule struct {
	ID            string   `json:"id,required"`
	Slug          string   `json:"slug,required"`
	Category      string   `json:"category,required"`
	Surface       string   `json:"surface,required"`
	Severity      string   `json:"severity,required"`
	Aliases       []string `json:"aliases"`
	Wrong         string   `json:"wrong,required"`
	MustDo        string   `json:"must_do,required"`
	NeverDo       string   `json:"never_do,required"`
	Verify        string   `json:"verify,required"`
	Globs         []string `json:"globs,omitempty"`
	Pattern       string   `json:"pattern,omitempty"`
	AbsentPattern string   `json:"absent_pattern,omitempty"`
	CustomPrompt  string   `json:"custom_prompt,omitempty"`
	SourceFile    string   `json:"source_file,omitempty"`
}

type GuardCatalogFile struct {
	Rules []GuardRule `json:"rules,required"`
}

func guardBuiltinRules(h *Host) ([]GuardRule, error) {
	raw, err := packageAsset(h, "native/data/guardrails-catalog.json")
	if err != nil {
		return nil, UsageError{Message: "cannot locate guardrails catalog"}
	}
	file, err := jsonx.Decode[GuardCatalogFile](raw)
	if err != nil {
		return nil, UsageError{Message: "invalid guardrails catalog"}
	}
	return file.Rules, nil
}

func guardField(fields rt.Map[string, string], key, fallback string) string {
	value, _ := fields.Get(key)
	if value == "" {
		return fallback
	}
	return value
}

func guardUnquote(value string) string {
	start := 0
	end := len(value)
	for start < end && (value[start] == 34 || value[start] == 39) {
		start++
	}
	for end > start && (value[end-1] == 34 || value[end-1] == 39) {
		end--
	}
	return value[start:end]
}

func guardReserved(id string, builtins rt.Set[string]) bool {
	key := rt.AsciiUpper(rt.Trim(id))
	if builtins.Has(key) {
		return true
	}
	if !strings.HasPrefix(key, "AI") || len(key) != 5 {
		return false
	}
	for i := 2; i < 5; i++ {
		if key[i] < 48 || key[i] > 57 {
			return false
		}
	}
	n, _ := rt.ParseCount(key[2:5])
	return n >= 1 && n <= 100
}

func guardFrontmatter(text string) *rt.Tuple2[rt.Map[string, string], string] {
	normalized := rt.Replace(text, "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return nil
	}
	rest := normalized[4:len(normalized)]
	end, ok := rt.Find(rest, "\n---")
	if !ok {
		return nil
	}
	body := rt.Trim(rest[end+4 : len(rest)])
	var fields rt.Map[string, string]
	for _, line := range rt.Lines(rest[:end]) {
		if strings.HasPrefix(rt.Trim(line), "#") {
			continue
		}
		i, ok2 := rt.Find(line, ":")
		if !ok2 {
			continue
		}
		fields.Insert(rt.AsciiLower(rt.Trim(line[:i])), guardUnquote(rt.Trim(line[i+1:len(line)])))
	}
	return new(rt.Tuple2[rt.Map[string, string], string]{A: fields, B: body})
}

func guardCustomRule(filename, text string, builtins rt.Set[string]) *GuardRule {
	found := guardFrontmatter(text)
	if found == nil {
		return nil
	}
	if found.B == "" {
		return nil
	}
	stem := filename[:len(filename)-3]
	id := guardField(found.A, "id", "CUSTOM-"+rt.AsciiUpper(stem))
	if guardReserved(id, builtins) {
		return nil
	}
	slug := guardField(found.A, "slug", rt.Replace(rt.AsciiLower(stem), "_", "-"))
	v, _ := found.A.Get("severity")
	severity := rt.AsciiUpper(v)
	if severity != "P0" && severity != "P2" {
		severity = "P1"
	}
	var aliases []string
	v2, _ := found.A.Get("linter")
	for _, item := range rt.Split(v2, ",") {
		if !(rt.Trim(item) == "") {
			aliases = append(aliases, rt.Trim(item))
		}
	}
	var globs []string
	v3, _ := found.A.Get("globs")
	for _, glob := range rt.Fields(rt.Replace(v3, ",", " ")) {
		globs = append(globs, glob)
	}
	if len(globs) == 0 {
		globs = append(globs, "**/*")
	}
	v5 := guardField(found.A, "surface", "custom")
	v6 := guardField(found.A, "wrong", "Custom repo guardrail `"+id+"` triggered.")
	v7 := guardField(found.A, "must_do", found.B)
	v8 := guardField(found.A, "never_do", "Bypass or weaken the custom repo guardrail.")
	v9 := guardField(found.A, "verify", "Re-run `deepmodebot gate guardrails` and confirm zero findings.")
	v4, _ := found.A.Get("pattern")
	v10, _ := found.A.Get("absent_pattern")
	return new(GuardRule{
		ID:            id,
		Slug:          slug,
		Severity:      severity,
		Aliases:       aliases,
		Globs:         globs,
		Category:      "custom",
		Surface:       v5,
		Wrong:         v6,
		MustDo:        v7,
		NeverDo:       v8,
		Verify:        v9,
		Pattern:       v4,
		AbsentPattern: v10,
		CustomPrompt:  found.B,
		SourceFile:    ".deepmodebot/guardrails/" + filename,
	})
}

func guardAppendCustom(h *Host, root string, rules *[]GuardRule) {
	if root == "" {
		return
	}
	v, err := realPath(h, root)
	if err != nil {
		v = root
	}
	dir := nativeJoin(v, ".deepmodebot/guardrails")
	meta, err := h.Fs.Lstat(dir)
	if err != nil {
		return
	}
	if meta.Kind != sys.KindDir {
		return
	}
	var reserved rt.Set[string]
	for _, rule := range *rules {
		reserved.Insert(rt.AsciiUpper(rule.ID))
	}
	var names []string
	v2, _ := h.Fs.List(dir)
	for _, entry := range v2 {
		if entry.Kind == sys.KindFile {
			v3, _ := rt.Extension(entry.Name)
			if v3 == "md" {
				names = append(names, entry.Name)
			}
		}
	}
	rt.Sort(names)
	for _, filename := range names {
		path := nativeJoin(dir, filename)
		file, err := h.Fs.Lstat(path)
		if err != nil {
			continue
		}
		if file.Kind != sys.KindFile {
			continue
		}
		text, err := h.Fs.ReadText(path)
		if err != nil {
			continue
		}
		if found := guardCustomRule(filename, text, reserved); found != nil {
			*rules = append(*rules, rt.Clone(*found))
		}
	}
}

func guardCatalog(h *Host, root string) ([]GuardRule, error) {
	rules, err := guardBuiltinRules(h)
	if err != nil {
		return nil, err
	}
	guardAppendCustom(h, root, &rules)
	return rules, nil
}
