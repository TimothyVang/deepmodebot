package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func ciUnquote(raw string) string {
	s := rt.Trim(raw)
	if len(s) < 2 {
		return s
	}
	quote := s[0]
	if quote != 34 && quote != 39 || s[len(s)-1] != quote {
		return s
	}
	inner := s[1 : len(s)-1]
	if quote == 34 {
		return rt.Replace(rt.Replace(inner, "\\\"", "\""), "\\\\", "\\")
	}
	return inner
}

func ciNoComment(raw string) string {
	var quote byte
	i := 0
	for i < len(raw) {
		c := raw[i]
		if quote != 0 {
			if c == 92 && quote == 34 && i+1 < len(raw) {
				i += 2
				continue
			}
			if c == quote {
				quote = 0
			}
		} else if c == 34 || c == 39 {
			quote = c
		} else if c == 35 {
			if i == 0 {
				return ""
			}
			prev := raw[i-1]
			if prev == 32 || prev == 9 || prev == 10 || prev == 12 || prev == 13 {
				return rt.TrimEnd(raw[:i])
			}
		}
		i++
	}
	return rt.TrimEnd(raw)
}

func ciBool(line, key string) *bool {
	pos, ok := rt.Find(line, ":")
	if !ok {
		return nil
	}
	if ciUnquote(line[:pos]) != key {
		return nil
	}
	val := rt.Trim(ciNoComment(line[pos+1 : len(line)]))
	return new(rt.AsciiLower(val) == "true")
}

func ciIndent(line string) int {
	n := 0
	for n < len(line) && (line[n] == 32 || line[n] == 9) {
		n++
	}
	return n
}

// Consume just the scalar body. The first nonblank line establishes its
// content indentation. A later dedent belongs to the surrounding mapping.
func ciFoldLines(body []string) string {
	var out strings.Builder
	blank := false
	for _, line := range body {
		if line == "" {
			if !(out.String() == "") {
				out.WriteString("\n")
				blank = true
			}
		} else {
			if !(out.String() == "") && !blank {
				out.WriteString(" ")
			}
			out.WriteString(rt.Trim(line))
			blank = false
		}
	}
	return out.String()
}

func ciBlock(lines []string, i *int, indent int, folded bool) string {
	var body []string
	content := 0
	for *i < len(lines) {
		line := lines[*i]
		if rt.Trim(line) == "" {
			if content > 0 {
				body = append(body, "")
			}
			*i++
			continue
		}
		depth := ciIndent(line)
		if depth <= indent {
			break
		}
		if content == 0 {
			content = depth
		}
		var strip int
		if content < depth {
			strip = content
		} else {
			strip = depth
		}
		body = append(body, line[strip:len(line)])
		*i++
	}
	for !(len(body) == 0) && body[len(body)-1] == "" {
		_, _ = rt.Pop(&body)
	}
	if !folded {
		return strings.Join(body, "\n")
	}
	return ciFoldLines(body)
}

func ciField(step *CiStep, field string, indent int, lines []string, i *int) {
	if strings.HasPrefix(field, "name:") {
		step.Name = ciUnquote(ciNoComment(field[5:len(field)]))
	} else if strings.HasPrefix(field, "run:") {
		raw := field[4:len(field)]
		marker := rt.Trim(ciNoComment(raw))
		switch marker {
		case "|", "|-", "|+":
			step.Run = ciBlock(lines, i, indent, false)
		case ">", ">-", ">+":
			step.Run = ciBlock(lines, i, indent, true)
		// Preserve shell comments and fragments in inline commands.
		default:
			step.Run = ciUnquote(raw)
		}
	} else if found := ciBool(field, "continue-on-error"); found != nil {
		step.ContinueOnError = *found
	} else if found2 := ciBool(field, "allow_zero_tests"); found2 != nil {
		step.AllowZeroTests = *found2
	} else if found3 := ciBool(field, "allow-zero-tests"); found3 != nil {
		step.AllowZeroTests = *found3
	}
}

func ciSection(job *CiJob, line string) string {
	if strings.HasPrefix(line, "proof-command:") {
		job.ProofCommand = ciUnquote(ciNoComment(line[14:len(line)]))
		return ""
	}
	if strings.HasPrefix(line, "needs:") {
		text := rt.Trim(ciNoComment(line[6:len(line)]))
		if strings.HasPrefix(text, "[") && strings.HasSuffix(text, "]") {
			inner := text[1 : len(text)-1]
			for _, item := range rt.Split(inner, ",") {
				value := ciUnquote(item)
				if !(value == "") {
					job.Needs = append(job.Needs, value)
				}
			}
		} else if !(text == "") {
			job.Needs = append(job.Needs, ciUnquote(text))
		}
		return "needs"
	}
	if strings.HasPrefix(line, "timeout-minutes:") {
		value := ciUnquote(ciNoComment(line[16:len(line)]))
		v, _ := rt.ParseCount(value)
		job.TimeoutMinutes = new(v)
		return ""
	}
	if line == "inputs:" {
		return "inputs"
	}
	if line == "steps:" {
		return "steps"
	}
	if found := ciBool(line, "allow-soft-fail"); found != nil {
		job.AllowSoftFail = *found
	}
	return ""
}

func ciWorkflowField(line string, wf *CiWorkflow, inJobs *bool) {
	if strings.HasPrefix(line, "name:") {
		wf.Name = ciUnquote(ciNoComment(line[5:len(line)]))
	} else if line == "jobs:" {
		*inJobs = true
	} else {
		*inJobs = false
		if found := ciBool(line, "allow-soft-fail"); found != nil {
			wf.AllowSoftFail = *found
		}
	}
}

func ciJobKey(line string) string {
	name := ciNoComment(line)
	end := len(name)
	for end > 0 && name[end-1] == 58 {
		end--
	}
	return rt.Trim(name[:end])
}

func ciStepBoundary(indent int, inJobs bool, jobKey, newStep bool) bool {
	return indent == 0 || inJobs && (jobKey || indent == 4 || newStep)
}

func ciListItem(section, line string, job *CiJob) {
	value := ciUnquote(ciNoComment(line[2:len(line)]))
	if section == "needs" {
		job.Needs = append(job.Needs, value)
	} else if section == "inputs" {
		job.Inputs = append(job.Inputs, value)
	}
}

func ciStepField(line string, indent int, lines []string, i *int, active *bool, step *CiStep) {
	if strings.HasPrefix(line, "- ") {
		*active = true
		ciField(step, line[2:len(line)], indent+2, lines, i)
	} else if *active {
		ciField(step, line, indent, lines, i)
	}
}

func ciStoreJob(wf *CiWorkflow, id *string, job CiJob) {
	if id != nil {
		wf.Jobs.Insert(*id, job)
	}
}

func ciParse(text string) CiWorkflow {
	wf := CiWorkflow{Name: "local-ci", Jobs: rt.Map[string, CiJob]{}, AllowSoftFail: false}
	inJobs := false
	var id *string
	job := CiJob{}
	section := ""
	step := CiStep{}
	active := false
	lines := rt.Lines(text)
	i := 0
	for i < len(lines) {
		raw := lines[i]
		i++
		line := rt.Trim(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		indent := ciIndent(raw)
		jobKey := indent == 2 && strings.HasSuffix(ciNoComment(line), ":")
		newStep := section == "steps" && strings.HasPrefix(line, "- ")
		if active && ciStepBoundary(indent, inJobs, jobKey, newStep) {
			job.Steps = append(job.Steps, step)
			step = CiStep{}
			active = false
		}
		if indent == 0 {
			ciWorkflowField(line, &wf, &inJobs)
			continue
		}
		if !inJobs {
			continue
		}
		if jobKey {
			ciStoreJob(&wf, id, job)
			id = new(ciJobKey(line))
			job = CiJob{}
			section = ""
			continue
		}
		if id == nil {
			continue
		}
		if indent == 4 {
			section = ciSection(&job, line)
			continue
		}
		if section == "steps" {
			ciStepField(line, indent, lines, &i, &active, &step)
		} else if strings.HasPrefix(line, "- ") {
			ciListItem(section, line, &job)
		}
	}
	if active {
		job.Steps = append(job.Steps, step)
	}
	ciStoreJob(&wf, id, job)
	return wf
}

func ciValidateSteps(id string, steps []CiStep, allowSoftFail bool) error {
	missing := len(steps) == 0
	var soft *int
	for i := range len(steps) {
		if steps[i].Run == "" {
			missing = true
			break
		}
		if soft == nil && steps[i].ContinueOnError {
			soft = new(i)
		}
	}
	if missing {
		return UsageError{Message: "job `" + id + "` has no steps or is missing a `run` command"}
	}
	if !allowSoftFail && soft != nil {
		index := *soft
		return UsageError{Message: "job `" + id + "` step[" + strconv.Itoa(index) + "] uses `continue-on-error: true` without `allow-soft-fail: true`"}
	}
	return nil
}

func ciValidate(wf CiWorkflow) error {
	ids := slices.Clone(wf.Jobs.Keys())
	if len(ids) == 0 {
		return UsageError{Message: "missing non-empty `jobs` mapping"}
	}
	rt.Sort(ids)
	for _, id := range ids {
		found := wf.Jobs.Lookup(id)
		if found == nil {
			continue
		}
		job := *found
		if job.TimeoutMinutes != nil && (*job.TimeoutMinutes == 0 || *job.TimeoutMinutes > math.MaxInt/ciMinuteNs) {
			return UsageError{Message: "job `" + id + "` needs a positive integer `timeout-minutes` within clock range"}
		}
		if err := ciValidateSteps(id, job.Steps, wf.AllowSoftFail || job.AllowSoftFail); err != nil {
			return err
		}
	}
	return nil
}

func ciWaves(jobs rt.Map[string, CiJob]) ([][]string, error) {
	ids := slices.Clone(jobs.Keys())
	rt.Sort(ids)
	var remaining rt.Map[string, int]
	var children rt.Map[string, []string]
	var ready []string
	for _, id := range ids {
		found := jobs.Lookup(id)
		if found == nil {
			continue
		}
		job := *found
		remaining.Insert(id, len(job.Needs))
		if len(job.Needs) == 0 {
			ready = append(ready, id)
		}
		for _, dep := range job.Needs {
			if jobs.Lookup(dep) == nil {
				return nil, UsageError{Message: "job `" + id + "` needs unknown job `" + dep + "`"}
			}
			found2 := children.Remove(dep)
			if found2 == nil {
				found2 = new([]string{})
			}
			dependents := *found2
			dependents = append(dependents, id)
			children.Insert(dep, dependents)
		}
	}
	return ciWaveOrder(ids, remaining, children, ready)
}

func ciWaveOrder(ids []string, remaining rt.Map[string, int], children rt.Map[string, []string], ready []string) ([][]string, error) {
	var waves [][]string
	scheduled := 0
	for !(len(ready) == 0) {
		rt.Sort(ready)
		var next []string
		for _, parent := range ready {
			scheduled++
			v, _ := children.GetClone(parent)
			for _, child := range v {
				count, ok2 := remaining.Get(child)
				if !ok2 {
					continue
				}
				if count == 1 {
					next = append(next, child)
				}
				if count > 0 {
					remaining.Insert(child, count-1)
				}
			}
		}
		waves = append(waves, ready)
		ready = next
	}
	if scheduled != len(ids) {
		return nil, UsageError{Message: "cyclic job dependency in ci.yml"}
	}
	return waves, nil
}
