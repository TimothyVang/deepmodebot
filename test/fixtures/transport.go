package main

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Only the local verifier sees the generated test token, through its stdin.
func verify(h *Host, input string) bool {
	found := sys.Which(h.Env, h.Fs, "node", sys.BinaryOnly)
	if found == nil {
		return false
	}
	node := *found
	cmd := sys.NewCommand(node)
	cmd.Args = []string{"verify.mjs", "--verify"}
	opts := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Discard, Stderr: sys.Discard, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, opts)
	if err != nil {
		return false
	}
	sent := rt.TryUnit(child.WriteAll([]byte(input))).Err == nil
	child.CloseStdin()
	status, err := child.Wait()
	if err != nil {
		return false
	}
	if !status.Exited() {
		return false
	}
	return sent && status.Number == 0
}

func transport(h *Host, args []string) byte {
	if rt.Or(h.Env.Var("DMB_AUTH_FIXTURE"), "") != "offline" {
		return 64
	}
	if len(args) == 1 && args[0] == "--fixture-probe" {
		out(h, "offline-app-curl-v1\n")
		return 0
	}
	if len(args) < 5 || args[0] != "-q" {
		return 65
	}
	format := `
%{http_code}
%header{x-ratelimit-remaining}
%header{x-ratelimit-reset}
%header{retry-after}`
	config := 0
	output := 0
	post := false
	end := len(args)
	for i := 1; i < end; i++ {
		arg := args[i]
		if strings.Contains(arg, "Bearer") || strings.Contains(arg, "Authorization") || strings.Contains(arg, "https://") || strings.Contains(arg, "eyJ") {
			return 66
		}
		if arg == "--config" && i+1 < len(args) && args[i+1] == "-" {
			config++
		}
		if arg == "--write-out" && i+1 < len(args) && args[i+1] == format {
			output++
		}
		if arg == "POST" {
			post = true
		}
	}
	if config != 1 || output != 1 {
		return 67
	}
	prefix := "header = \"Authorization: Bearer "
	verified := false
	route := ""
	body := ""
	for _, raw := range rt.Split(stdinText(h), "\n") {
		line := rt.TrimEnd(raw)
		if strings.HasPrefix(line, "url = ") {
			if !(route == "") {
				return 68
			}
			switch line {
			case "url = \"https://api.github.com/app/installations?per_page=100&page=1\"":
				route = "list"
				body = `[{"id":72,"account":{"login":"local"},"repository_selection":"selected"}]`
			case "url = \"https://api.github.com/repos/local/notes/installation\"":
				route = "lookup"
				body = "{\"id\":72}"
			case "url = \"https://api.github.com/app/installations/72/access_tokens\"":
				route = "issue"
				body = `{"token":"fixture-installation-only","expires_at":"2099-01-01T00:00:00Z"}`
			default:
				return 69
			}
		} else if strings.HasPrefix(line, prefix) {
			if verified || len(line) <= len(prefix)+1 || !strings.HasSuffix(line, "\"") {
				return 70
			}
			if !verify(h, line[len(prefix):len(line)-1]) {
				return 71
			}
			verified = true
		} else if line == "request = \"POST\"" {
			post = true
		}
	}
	if route == "" || !verified || post != (route == "issue") {
		return 72
	}
	journal, err := h.Fs.Open("routes.txt", sys.OpenAppend)
	if err != nil {
		return 73
	}
	written := rt.TryUnit(h.Fs.WriteAll(journal, []byte(route+"\n"))).Err == nil
	if err := h.Fs.Close(journal); err != nil {
		return 74
	}
	if !written {
		return 74
	}
	var status string
	if post {
		status = "201"
	} else {
		status = "200"
	}
	out(h, body+"\n"+status+"\n4999\n4070908800\n")
	return 0
}
