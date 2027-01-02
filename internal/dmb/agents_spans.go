package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Use byte offsets into the original text. Each managed range includes the
// final marker's line ending so CRLF and unrelated bytes survive splicing.
func agentsFenced(line string, fence *string) bool {
	var marker string
	if strings.HasPrefix(line, "```") {
		marker = "```"
	} else if strings.HasPrefix(line, "~~~") {
		marker = "~~~"
	} else {
		marker = ""
	}
	if !(*fence == "") {
		if marker == *fence {
			*fence = ""
		}
		return true
	}
	if !(marker == "") {
		*fence = marker
		return true
	}
	return false
}

func agentsScanManagedSpans(text string) ([]SlopRange, int, error) {
	var spans []SlopRange
	nested := 0
	depth := 0
	start := 0
	offset := 0
	fence := ""
	for offset < len(text) {
		n, ok := rt.Find(text[offset:len(text)], "\n")
		if !ok {
			n = len(text) - offset
		}
		line := rt.Trim(text[offset : offset+n])
		begin := offset
		offset += n
		if offset < len(text) {
			offset++
		}
		if depth == 0 && agentsFenced(line, &fence) {
			continue
		}
		if strings.HasPrefix(line, "<!-- deepmodebot:begin") && strings.HasSuffix(line, "-->") {
			if depth == 0 {
				start = begin
			} else {
				nested++
			}
			depth++
		} else if line == agentsEnd {
			if depth == 0 {
				return nil, 0, UsageError{Message: "found a deepmodebot end marker without a matching begin marker; fix or remove it, then rerun"}
			}
			depth--
			if depth == 0 {
				spans = append(spans, SlopRange{Start: start, End: offset})
			}
		}
	}
	if depth > 0 {
		return nil, 0, UsageError{Message: "found a deepmodebot begin marker without its end marker; fix or remove it, then rerun"}
	}
	return spans, nested, nil
}

func agentsMarkerIssue(name, text string) *string {
	spans, nested, err := agentsScanManagedSpans(text)
	if err != nil {
		failure := err.(UsageError)
		return new(name + ": " + failure.Message)
	}
	if len(spans) > 1 || nested > 0 {
		return new(name + " has duplicate or nested deepmodebot block markers (" + strconv.Itoa(len(spans)) + " block(s), " + strconv.Itoa(nested) + " nested); run `dmb gate agents build`")
	}
	return nil
}

func agentsHasImport(text string) bool {
	for _, line := range rt.Lines(text) {
		if strings.HasPrefix(line, "@AGENTS.md") && rt.Trim(line) == "@AGENTS.md" {
			return true
		}
	}
	return false
}

func agentsSplice(text string, spans []SlopRange, block string) string {
	var result strings.Builder
	cursor := 0
	for _, span := range spans {
		result.WriteString(text[cursor:span.Start])
		if cursor == 0 {
			result.WriteString(block)
		}
		cursor = span.End
	}
	result.WriteString(text[cursor:len(text)])
	return result.String()
}

// The legacy fallback applies only when looking for an external import.
// Upsert always rejects unmatched markers before touching any content.
func agentsLegacySpans(text string) []SlopRange {
	var spans []SlopRange
	i := 0
	for i < len(text) {
		offset, ok := rt.Find(text[i:len(text)], "<!-- deepmodebot:begin")
		if !ok {
			break
		}
		start := i + offset
		n, ok2 := rt.Find(text[start:len(text)], "\n")
		if !ok2 {
			break
		}
		i = start + n + 1
		end := i - 1
		if text[end-1] == 13 {
			end--
		}
		header := text[start:end]
		if !strings.HasSuffix(header, "-->") || strings.Contains(header, "\r") {
			continue
		}
		closeValue, ok3 := rt.Find(text[i:len(text)], agentsEnd)
		if !ok3 {
			break
		}
		i += closeValue + len(agentsEnd)
		if strings.HasPrefix(text[i:len(text)], "\r\n") {
			i += 2
		} else if strings.HasPrefix(text[i:len(text)], "\n") {
			i++
		}
		spans = append(spans, SlopRange{Start: start, End: i})
	}
	return spans
}

func agentsStripManagedSpans(text string) string {
	spans, _, err := agentsScanManagedSpans(text)
	if err != nil {
		spans, _ = agentsLegacySpans(text), 0
	}
	return agentsSplice(text, spans, "")
}

func agentsUpsert(text, block string) (string, error) {
	spans, _, err := agentsScanManagedSpans(text)
	if err != nil {
		return "", err
	}
	if !(len(spans) == 0) {
		return agentsSplice(text, spans, block), nil
	}
	if rt.Trim(text) == "" {
		return block, nil
	}
	end := len(text)
	for end > 0 && text[end-1] == 10 {
		end--
	}
	return text[:end] + "\n\n" + block, nil
}
