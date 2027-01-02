package main

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func lessonPRGh(h *Host, path string, args []string) byte {
	mode := rt.Or(h.Env.Var("DMB_LESSON_PR_MODE"), "")
	const url = "https://example.invalid/owner/repo/pull/1"
	if len(args) == 0 || args[0] != "pr" {
		return 65
	}
	if len(args) < 2 {
		return 66
	}
	action := args[1]
	switch action {
	case "list":
		if mode != "create" {
			out(h, url+"\n")
		}
		return 0
	case "view":
		if head := h.Env.Var("DMB_LESSON_PR_HEAD"); head != nil {
			out(h, `{"state":"OPEN","baseRefName":"main","headRefOid":`+jsonx.Encode(*head)+`,"statusCheckRollup":[{"conclusion":"SUCCESS"}]}`+"\n")
		} else {
			out(h, "{\"state\":\"OPEN\",\"statusCheckRollup\":[]}\n")
		}
		return 0
	}
	expected := "edit"
	if mode == "create" {
		expected = "create"
	}
	if action != expected || len(args) < 4 || args[len(args)-2] != "--body-file" {
		return 66
	}
	if action == "edit" && args[2] != url {
		return 67
	}
	body, err := h.Fs.Read(args[len(args)-1])
	if err != nil {
		return 68
	}
	if err := h.Fs.WriteAtomic(path, body); err != nil {
		return 69
	}
	if mode == "failure" {
		errOf(h, "the pull request could not be edited\n")
		return 1
	}
	if action == "create" {
		out(h, url+"\n")
	}
	return 0
}

func workflowsGh(h *Host, args []string) byte {
	if rt.Or(h.Env.Var("DMB_WORKFLOWS_FIXTURE"), "") != "1" {
		return 64
	}
	if len(args) == 1 && args[0] == "--fixture-probe" {
		out(h, "offline-workflows-v1\n")
		return 0
	}
	if len(args) != 6 || args[0] != "api" || args[1] != "--hostname" || args[2] != "github.com" || args[3] != "--method" || args[4] != "GET" {
		return 65
	}
	input, err := h.Fs.ReadText("responses.tsv")
	if err != nil {
		return 66
	}
	if found := workflowResponse(input, args[5]); found != nil {
		out(h, *found)
		return 0
	}
	errOf(h, "unexpected offline endpoint: "+args[5]+"\n")
	return 67
}

func workflowResponse(input, endpoint string) *string {
	prefix := endpoint + "\t"
	start := 0
	for _, line := range rt.Split(input, "\n") {
		if strings.HasPrefix(line, prefix) {
			end := start + len(line)
			if end < len(input) {
				return new(input[start+len(prefix) : end+1])
			}
			return new(line[len(prefix):])
		}
		start += len(line) + 1
	}
	return nil
}
