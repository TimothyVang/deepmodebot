package main

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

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
