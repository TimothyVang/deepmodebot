package main

import (
	"math"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func ghOut(h *Host, text string) {
	_ = h.Stdio.Write([]byte(text))
}

func ghErr(h *Host, text string) {
	_ = h.Stdio.WriteErr([]byte(text))
}

func ghStdinText(h *Host) string {
	input, err := h.Stdio.ReadAll(math.MaxInt)
	if err != nil {
		return ""
	}
	return rt.Lossy(input)
}

func repoGh(h *Host, args []string) byte {
	if len(args) == 1 && args[0] == "--fixture-probe" {
		ghOut(h, "offline-repo-ops-v1\n")
		return 0
	}
	found := h.Env.Var("DMB_REPO_OPS_FIXTURE")
	if found == nil {
		return 72
	}
	mode := *found
	if mode == "error" {
		ghErr(h, "local fixture unavailable\n")
		return 3
	}
	if len(args) >= 2 && args[0] == "pr" && args[1] == "list" {
		page, err := h.Fs.ReadText("pr-list.json")
		if err != nil {
			return 71
		}
		ghOut(h, page)
		return 0
	}
	if len(args) == 5 && args[0] == "api" && args[1] == "--paginate" {
		endpoint := args[4]
		var file string
		if endpoint == "repos/acme/notes/issues?state=open&labels=help%20wanted&per_page=100" {
			file = "issues.json"
		} else if endpoint == "repos/acme/notes/pulls?state=open&per_page=100" {
			file = "pulls.json"
		} else if endpoint == "repos/acme/notes/issues/2/comments?per_page=100" {
			file = "claims.json"
		} else if endpoint == "repos/acme/notes/issues/42/comments?per_page=100" {
			file = "existing.json"
		} else {
			if endpoint == "repos/acme/notes/issues/1/comments?per_page=100" || endpoint == "repos/acme/notes/issues/3/comments?per_page=100" || endpoint == "repos/acme/notes/issues/43/comments?per_page=100" || endpoint == "repos/acme/notes/issues/44/comments?per_page=100" {
				ghOut(h, "[]\n")
				return 0
			}
			file = ""
		}
		if file == "" {
			ghErr(h, "unexpected offline gh request\n")
			return 74
		}
		page2, err := h.Fs.ReadText(file)
		if err != nil {
			return 71
		}
		ghOut(h, page2)
		return 0
	}
	if len(args) == 6 && args[0] == "api" && args[1] == "--method" && args[4] == "--input" && args[5] == "-" {
		body := args[2] + " " + args[3] + "\n" + ghStdinText(h)
		if err := h.Fs.WriteText("comment.txt", body); err != nil {
			return 73
		}
		return 0
	}
	ghErr(h, "unexpected offline gh request\n")
	return 74
}

func appGh(h *Host, args []string) byte {
	if rt.Or(h.Env.Var("DMB_APP_FIXTURE"), "") != "1" {
		return 64
	}
	if len(args) == 1 && args[0] == "--fixture-probe" {
		ghOut(h, "offline-github-app-v1\n")
		return 0
	}
	if len(args) == 4 && args[0] == "api" && args[1] == "user" && args[2] == "-q" && args[3] == ".login" {
		if h.Env.Var("DMB_APP_NO_USER") != nil {
			return 1
		}
		ghOut(h, "synthetic-owner\n")
		return 0
	}
	if len(args) == 8 && args[0] == "pr" && args[1] == "list" && args[2] == "-R" && args[4] == "--state" && args[5] == "open" && args[6] == "--json" && args[7] == "number,title,headRefOid,isDraft" {
		if args[3] == "local/notes" {
			ghOut(h, "[{\"number\":7,\"title\":\"Fix summation\",\"isDraft\":false},{\"number\":8,\"title\":\"Improve label\",\"isDraft\":true}]\n")
			return 0
		}
		ghErr(h, "fixture repository absent\n")
		return 1
	}
	if len(args) == 7 && args[1] == "view" && args[3] == "-R" && args[4] == "local/notes" && args[5] == "--json" {
		if args[0] == "pr" && args[6] == "number,title,headRefOid,isDraft,state" && args[2] == "7" {
			ghOut(h, "{\"number\":7,\"title\":\"Fix \\\"sum\\\" output\",\"isDraft\":false,\"state\":\"OPEN\"}\n")
			return 0
		}
		if args[0] == "issue" && args[6] == "number,title,state,labels" && args[2] == "3" {
			ghOut(h, "{\"number\":3,\"title\":\"Incorrect total\",\"labels\":[],\"state\":\"CLOSED\"}\n")
			return 0
		}
		ghErr(h, "fixture item absent\n")
		return 1
	}
	ghErr(h, "unexpected fixture command\n")
	return 65
}
