package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type MemoryEntry struct {
	Key       string   `json:"key,required"`
	Kind      string   `json:"kind,required"`
	Priority  int64    `json:"priority"`
	Content   string   `json:"content,required"`
	Tags      []string `json:"tags"`
	Source    string   `json:"source"`
	TokensEst int64    `json:"tokens_est"`
	Score     float64  `json:"score"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *MemoryEntry) SetDefaults() {
	v.Priority = 2
}

type MemoryPayload struct {
	Repo           string        `json:"repo,required"`
	BudgetTokens   int64         `json:"budget_tokens"`
	UsedTokens     int64         `json:"used_tokens"`
	PendingRules   int           `json:"pending_rules"`
	FlaggedDropped *int          `json:"flagged_dropped,omitempty"`
	Items          []MemoryEntry `json:"items,required"`
	DB             string        `json:"db"`
}

func xmlEscape(value string) string {
	return rt.Replace(rt.Replace(rt.Replace(rt.Replace(value, "&", "&amp;"), "<", "&lt;"), ">", "&gt;"), "\"", "&quot;")
}

func formatXML(payload MemoryPayload) string {
	repo := xmlEscape(payload.Repo)
	var lines []string
	header := "<deepmode-memory repo=\"" + repo + "\" count=\"" + strconv.Itoa(len(payload.Items)) + "\" tokens=\"" + strconv.FormatInt(payload.UsedTokens, 10) + "/" + strconv.FormatInt(payload.BudgetTokens, 10) + "\""
	if payload.PendingRules > 0 {
		header += (" unapproved-conventions-hidden=\"" + strconv.Itoa(payload.PendingRules) + "\"")
	}
	dropped := rt.Or(payload.FlaggedDropped, 0)
	if dropped > 0 {
		header += (" flagged-notes-dropped=\"" + strconv.Itoa(dropped) + "\"")
	}
	header += ">"
	lines = append(lines, header)
	for _, item := range payload.Items {
		row := "  <m k=\"" + xmlEscape(item.Key) + "\" kind=\"" + xmlEscape(item.Kind) + "\" p=\"" + strconv.FormatInt(item.Priority, 10) + "\""
		if !(item.Source == "") {
			row += (" src=\"" + xmlEscape(item.Source) + "\"")
		}
		tags := strings.Join(item.Tags, ",")
		if !(tags == "") {
			row += (" tags=\"" + xmlEscape(tags) + "\"")
		}
		row += (">" + xmlEscape(item.Content) + "</m>")
		lines = append(lines, row)
	}
	lines = append(lines, "</deepmode-memory>")
	return strings.Join(lines, "\n")
}

func formatYaml(payload MemoryPayload) string {
	lines := []string{"repo: " + jsonx.Encode(payload.Repo), "budget_tokens: " + strconv.FormatInt(payload.BudgetTokens, 10), "used_tokens: " + strconv.FormatInt(payload.UsedTokens, 10), "pending_rules: " + strconv.Itoa(payload.PendingRules)}
	dropped := rt.Or(payload.FlaggedDropped, 0)
	if dropped > 0 {
		lines = append(lines, "flagged_dropped: "+strconv.Itoa(dropped))
	}
	lines = append(lines, "items:")
	for _, item := range payload.Items {
		lines = append(lines, "  - key: "+jsonx.Encode(item.Key))
		lines = append(lines, "    kind: "+item.Kind)
		lines = append(lines, "    priority: "+strconv.FormatInt(item.Priority, 10))
		if !(item.Source == "") {
			lines = append(lines, "    source: "+jsonx.Encode(item.Source))
		}
		if !(len(item.Tags) == 0) {
			var quoted []string
			for _, tag := range item.Tags {
				quoted = append(quoted, jsonx.Encode(tag))
			}
			tags := strings.Join(quoted, ", ")
			lines = append(lines, "    tags: ["+tags+"]")
		}
		lines = append(lines, "    content: "+jsonx.Encode(item.Content))
	}
	return strings.Join(lines, "\n")
}
