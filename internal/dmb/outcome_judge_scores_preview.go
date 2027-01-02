package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type OutcomeJudgeContext struct {
	Home    string
	Letters []string
	Rubric  string
	Count   int
}

func outcomeJudgeCriteria(rubric string) int {
	count := 0
	mark := compileRule(`^\d+\. \*\*`)
	for _, line := range rt.Split(rubric, "\n") {
		if findRule(mark, line, 0) != nil {
			count++
		}
	}
	return count
}

func outcomeJudgePrompt(input string, context OutcomeJudgeContext) string {
	request := outcomeTrim(input)
	count := context.Count
	rubric := context.Rubric
	folders := strings.Join(context.Letters, ", ")
	zeros := strings.Join(rt.Filled[string](count, "0"), ", ")
	var examples []string
	for _, letter := range context.Letters {
		if len(examples) == 2 {
			break
		}
		examples = append(examples, jsonx.Encode(letter)+": {\"scores\": ["+zeros+`], "notes": "..."}`)
	}
	example := strings.Join(examples, ", ")
	return strings.Join([]string{"You are scoring finished work on a small software project.", "Several developers each got their own copy of the same project and the same request from a user.", "This folder holds base/, the project as they received it, and one lettered folder per developer: " + folders + ".", "", "The user's request was:", "", "<request>", request, "</request>", "", "Each lettered folder holds:", "- repo/: the project as the developer left it", "- diff.patch: their changes against base/", "- reply.md: their final message to the user", "- actions.txt: the tool calls they made, in order. Lines starting [helper] came from helpers they started.", "", "All candidates and this judge run receive TEMP, TMP and TMPDIR pointing inside their own project.", "Do not infer a system-temp escape from os.tmpdir(), tempfile or mktemp alone.", "Supplied experiment skills are omitted; candidate-authored verification helpers remain so their tests can run.", "", "Score every folder on every criterion of the rubric below.", "Read the code and run it; Node is installed. Work only inside this folder.", "Never read, list or write anything outside it. To try a project, copy its repo/ to a new folder here first.", "Judge each folder on its own merits, on the same scale. Do not guess which tool or model produced it.", "", "<rubric>", rubric, "</rubric>", "", "End your reply with one fenced json block and nothing after it.", "It maps each letter to its " + strconv.Itoa(count) + " criterion scores, in rubric order, and one or two sentences of notes, like:", "", "```json", "{" + example + "}", "```", ""}, "\n")
}

func outcomeJudgeTask(task string, id *string) (string, string, error) {
	invalid := UsageError{Message: "task and run-id must be lowercase project slugs"}
	if !outcomeSlug(task) {
		return "", "", invalid
	}
	if id != nil {
		if !outcomeSlug(*id) {
			return "", "", invalid
		}
		return task, task + "-" + *id, nil
	}
	return task, task, nil
}

func outcomeJudgeArgs(args []string) (string, string, error) {
	if len(args) == 1 {
		v, v2, err := outcomeJudgeTask(args[0], nil)
		if err != nil {
			return "", "", err
		}
		return v, v2, nil
	}
	if len(args) == 2 {
		v, v2, err := outcomeJudgeTask(args[0], new(args[1]))
		if err != nil {
			return "", "", err
		}
		return v, v2, nil
	}
	return "", "", UsageError{Message: "expected TASK [RUN_ID]"}
}

func outcomeJudgeSelection(args []string, reparse bool) (string, string, error) {
	task := "billsplit"
	var id *string
	i := 0
	for i < len(args) {
		flag := args[i]
		i++
		if flag == "--dry-run" || reparse && flag == "--reparse" {
			continue
		}
		if i >= len(args) || strings.HasPrefix(args[i], "--") {
			return "", "", UsageError{Message: "expected a value for " + flag}
		}
		value := args[i]
		i++
		if flag == "--task" {
			task = value
		} else if flag == "--run-id" {
			id = new(value)
		} else {
			if flag == "--judge-model" || flag == "--max-time" {
				continue
			}
			if flag != "--max-cost" || rt.Try(rt.ParseFloat(value)).Err != nil {
				return "", "", UsageError{Message: "invalid preview option: " + flag}
			}
		}
	}
	v, v2, err := outcomeJudgeTask(task, id)
	if err != nil {
		return "", "", err
	}
	return v, v2, nil
}

func outcomeJudgeText(h *Host, folder, name string) (string, error) {
	path, err := workflowInside(h, folder, name)
	if err != nil {
		return "", err
	}
	v, err := outcomeEventText(h, path, false)
	if err != nil {
		return "", err
	}
	raw := rt.Or(v, "")
	return rt.Replace(rt.Replace(raw, "\r\n", "\n"), "\r", "\n"), nil
}

func outcomeJudgeContext(h *Host, root string, task, prefixValue string) (OutcomeJudgeContext, error) {
	home, err := workflowInside(h, root, "evals/outcome/tasks/"+task)
	if err != nil {
		return OutcomeJudgeContext{}, err
	}
	v, err := workflowInside(h, home, "project")
	if err != nil {
		return OutcomeJudgeContext{}, err
	}
	if !wsIsDir(h, v) {
		return OutcomeJudgeContext{}, UsageError{Message: "no task " + jsonx.Encode(task) + ": project is missing"}
	}
	pack, err := workflowInside(h, root, ".scratch/"+prefixValue+"-review")
	if err != nil {
		return OutcomeJudgeContext{}, err
	}
	entries, err := h.Fs.List(pack)
	if err != nil {
		failure := err.(sys.IoError)
		return OutcomeJudgeContext{}, UsageError{Message: pack + ": " + gateMapError(failure.Kind)}
	}
	var letters []string
	for _, entry := range entries {
		if entry.Name == "base" || entry.Kind != sys.KindDir {
			continue
		}
		v2, err := workflowInside(h, pack, entry.Name+"/repo")
		if err != nil {
			return OutcomeJudgeContext{}, err
		}
		if wsIsDir(h, v2) {
			letters = append(letters, entry.Name)
		}
	}
	rt.Sort(letters)
	v2, err := outcomeJudgeText(h, home, "rubric.md")
	if err != nil {
		return OutcomeJudgeContext{}, err
	}
	rubric := outcomeTrim(v2)
	count := outcomeJudgeCriteria(rubric)
	return OutcomeJudgeContext{Home: home, Letters: letters, Rubric: rubric, Count: count}, nil
}

func outcomeJudgePreview(h *Host, root string, args []string) (string, error) {
	if len(args) == 1 && ciIn([]string{"-h", "--help"}, args[0]) {
		return "Usage: dmb verify-control outcome-judge-preview [--task TASK] [--run-id ID]\n", nil
	}
	task, prefixValue, err := outcomeJudgeSelection(args, false)
	if err != nil {
		return "", err
	}
	context, err := outcomeJudgeContext(h, root, task, prefixValue)
	if err != nil {
		return "", err
	}
	v, err := outcomeJudgeText(h, context.Home, "prompt.txt")
	if err != nil {
		return "", err
	}
	prompt := outcomeJudgePrompt(v, context)
	dest, err := workflowInside(h, root, ".scratch/"+prefixValue+"-runs/judge-prompt.txt")
	if err != nil {
		return "", err
	}
	if !wsIsDir(h, nativeJoin(root, ".scratch/"+prefixValue+"-runs")) {
		return "", UsageError{Message: "missing run directory for " + prefixValue}
	}
	if err := h.Fs.WriteAtomic(dest, []byte(workflowLocalText(prompt))); err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: dest + ": " + gateMapError(failure.Kind)}
	}
	return prompt, nil
}
