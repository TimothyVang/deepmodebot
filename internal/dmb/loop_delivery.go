package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type LoopDelivery struct {
	Repo     string `json:"repo,required"`
	Head     string `json:"head,required"`
	Base     string `json:"base,required"`
	Workflow string `json:"workflow,required"`
}

func loopDeliveryTarget(fields rt.Map[string, string]) (*LoopDelivery, error) {
	if err := loopDeliveryFields(fields, ""); err != nil {
		failure := err.(DbError)
		v, ok := strings.CutPrefix(failure.Message, ": ")
		if !ok {
			v = failure.Message
		}
		return nil, DbError{Message: v}
	}
	repo, ok := fields.Get("delivery_repo")
	if !ok {
		return nil, nil
	}
	v, _ := fields.Get("delivery_head")
	v2, _ := fields.Get("delivery_base")
	v3, _ := fields.Get("delivery_workflow")
	return new(LoopDelivery{Repo: repo, Head: v, Base: v2, Workflow: v3}), nil
}

func loopDeliveryStatus(fields rt.Map[string, string]) jsonx.Value {
	v, _ := loopDeliveryTarget(fields)
	if v == nil {
		return jsonx.Value{}
	}
	v2, err := jsonx.Parse(jsonx.Encode(*v))
	if err != nil {
		v2 = jsonx.Value{}
	}
	return v2
}

func loopDeliveryGuidance(fields rt.Map[string, string]) string {
	v, _ := loopDeliveryTarget(fields)
	if v == nil {
		return ""
	}
	return "Delivery: push branch " + v.Head + " to " + v.Repo + ", open a pull request into " + v.Base + ", address review and CI, merge through the normal process, and wait for " + v.Workflow + " to pass on the merge commit."
}

func loopDeliveryRemote(remote, repo string) bool {
	path, ok := strings.CutPrefix(remote, "git@github.com:")
	if !ok {
		sep, ok2 := rt.Find(remote, "://")
		if !ok2 {
			return false
		}
		scheme := rt.AsciiLower(remote[:sep])
		if !ciIn([]string{"https", "ssh"}, scheme) || strings.Contains(remote, "?") || strings.Contains(remote, "#") || strings.Contains(remote, "\\") {
			return false
		}
		tail := remote[sep+3 : len(remote)]
		slash, ok3 := rt.Find(tail, "/")
		if !ok3 {
			return false
		}
		authority := rt.Split(tail[:slash], "@")
		host := rt.AsciiLower(authority[len(authority)-1])
		if host != "github.com" && !(scheme == "https" && host == "github.com:443") {
			return false
		}
		start := slash
		for start < len(tail) && tail[start] == 47 {
			start++
		}
		path = tail[start:len(tail)]
	}
	v, ok2 := strings.CutSuffix(path, ".git")
	if !ok2 {
		v = path
	}
	return rt.AsciiLower(v) == rt.AsciiLower(repo)
}

func loopDeliverySha(raw string) bool {
	if len(raw) != 40 {
		return false
	}
	for i := range 40 {
		if rt.HexNibble(raw[i]) == nil {
			return false
		}
	}
	return true
}

func loopDeliveryMatches(tValue LoopDelivery, pull jsonx.Value, local string) bool {
	head, _ := pull.Get("head")
	base, _ := pull.Get("base")
	if boardDisplay(head, "ref", "") != tValue.Head || boardDisplay(base, "ref", "") != tValue.Base || boardDisplay(head, "sha", "") != local {
		return false
	}
	for _, side := range []jsonx.Value{head, base} {
		v, _ := side.Get("repo")
		repo := boardDisplay(v, "full_name", "")
		if rt.AsciiLower(repo) != rt.AsciiLower(tValue.Repo) {
			return false
		}
	}
	return true
}

func loopDeliveryPull(tValue LoopDelivery, response jsonx.Value, local string) (int, error) {
	if !response.IsList() {
		return 0, DbError{Message: "delivery: invalid pull request list"}
	}
	items := response.Items()
	if len(items) >= 100 {
		return 0, DbError{Message: "delivery: pull request list is incomplete or ambiguous"}
	}
	found := false
	number := 0
	for i := range len(items) {
		if !loopDeliveryMatches(tValue, items[i], local) {
			continue
		}
		if found {
			return 0, DbError{Message: "delivery: multiple matching pull requests require resolution"}
		}
		found = true
		v, _ := items[i].Get("number")
		number = rt.Or(v.AsInt(), 0)
	}
	if !found {
		return 0, DbError{Message: "delivery: push the exact head and open a same-repository pull request"}
	}
	if number == 0 {
		return 0, DbError{Message: "delivery: invalid pull request number"}
	}
	return number, nil
}

func loopDeliveryMerge(tValue LoopDelivery, detail jsonx.Value, number int, local string) (string, error) {
	v, _ := detail.Get("number")
	if !rt.Equal(v.AsInt(), new(number)) || !loopDeliveryMatches(tValue, detail, local) {
		return "", DbError{Message: "delivery: pull request head or repository changed; refresh delivery"}
	}
	v2, _ := detail.Get("merged")
	if !rt.Equal(v2.AsBool(), new(true)) || boardDisplay(detail, "state", "") != "closed" || boardDisplay(detail, "merged_at", "") == "" {
		return "", DbError{Message: "delivery: pull request is not merged; address review and CI and merge normally"}
	}
	sha := boardDisplay(detail, "merge_commit_sha", "")
	if !loopDeliverySha(sha) {
		return "", DbError{Message: "delivery: merged pull request has no valid merge commit"}
	}
	return sha, nil
}

func loopDeliveryRuns(tValue LoopDelivery, response jsonx.Value, sha string) (int, error) {
	v, _ := response.Get("workflow_runs")
	if !v.IsList() {
		return 0, DbError{Message: "delivery: invalid workflow response"}
	}
	items := v.Items()
	if len(items) >= 100 {
		return 0, DbError{Message: "delivery: workflow run list is incomplete or ambiguous"}
	}
	var seen rt.Set[int]
	latest := 0
	status := ""
	conclusion := ""
	for i := range len(items) {
		var run jsonx.Value = items[i]
		if boardDisplay(run, "event", "") != "push" || boardDisplay(run, "head_branch", "") != tValue.Base || boardDisplay(run, "head_sha", "") != sha || boardDisplay(run, "path", "") != ".github/workflows/"+tValue.Workflow {
			continue
		}
		v2, _ := run.Get("id")
		id := rt.Or(v2.AsInt(), 0)
		if id == 0 {
			return 0, DbError{Message: "delivery: invalid workflow run identity"}
		}
		if !seen.Insert(id) {
			return 0, DbError{Message: "delivery: duplicate workflow run identity"}
		}
		if id > latest {
			latest = id
			status = boardDisplay(run, "status", "")
			conclusion = boardDisplay(run, "conclusion", "")
		}
	}
	if latest == 0 {
		return 0, DbError{Message: "delivery: wait for the post-merge push workflow"}
	}
	if status != "completed" {
		return 0, DbError{Message: "delivery: post-merge workflow run " + strconv.Itoa(latest) + " is pending"}
	}
	if conclusion != "success" {
		return 0, DbError{Message: "delivery: post-merge workflow run " + strconv.Itoa(latest) + " did not succeed"}
	}
	return latest, nil
}

// Capture stdout alone. Diagnostics from Git and gh must never become evidence.
func loopDeliveryRead(h *Host, child *sys.Child) (string, error) {
	deadline := h.Clock.Now() + 30000000000
	data := []byte(nil)
	for {
		now := h.Clock.Now()
		if now >= deadline {
			return "", sys.IoError{Kind: sys.TimedOut, Path: ""}
		}
		v, err := child.ReadStdoutWithin(&data, deadline-now)
		if err != nil {
			return "", err
		}
		if v == 0 {
			break
		}
	}
	after := h.Clock.Now()
	ok := after >= deadline
	if !ok {
		v, err := child.WaitWithin(deadline - after)
		if err != nil {
			return "", err
		}
		ok = v == nil
	}
	if ok {
		return "", sys.IoError{Kind: sys.TimedOut, Path: ""}
	}
	return rt.Lossy(data), nil
}

func loopDeliveryCommand(h *Host, root, program string, args []string) (string, error) {
	cmd := sys.NewCommand(program)
	cmd.Cwd = root
	cmd.Args = slices.Clone(args)
	opts := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Capture, Stderr: sys.Discard, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, opts)
	if err != nil {
		return "", DbError{Message: "delivery: command unavailable"}
	}
	reason := "delivery: command failed or timed out"
	output, err := loopDeliveryRead(h, child)
	if err != nil {
		child.Abort()
		return "", DbError{Message: reason}
	}
	status, err := child.CloseExit()
	if err != nil {
		return "", DbError{Message: reason}
	}
	if status != sys.ExitCode(0) {
		return "", DbError{Message: reason}
	}
	return output, nil
}

func loopDeliveryAPI(h *Host, root, endpoint string, filter []string) (jsonx.Value, error) {
	args := []string{"api", "--hostname", "github.com", "--method", "GET", endpoint}
	for _, field := range filter {
		args = append(args, "-f")
		args = append(args, field)
	}
	raw, err := loopDeliveryCommand(h, root, "gh", args)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := jsonx.Parse(raw)
	if err != nil {
		return jsonx.Value{}, DbError{Message: "delivery: invalid GitHub response"}
	}
	return v, nil
}

func loopDeliveryCheckout(h *Host, tValue LoopDelivery, root string) (string, error) {
	for _, push := range []bool{false, true} {
		args := []string{"remote", "get-url"}
		if push {
			args = append(args, "--push")
		}
		args = append(args, "--all")
		args = append(args, "origin")
		remotes, err := loopDeliveryCommand(h, root, "git", args)
		if err != nil {
			return "", DbError{Message: "delivery: cannot resolve origin"}
		}
		mismatch := "delivery: origin does not match the delivery repository"
		if remotes == "" {
			return "", DbError{Message: mismatch}
		}
		for _, remote := range rt.Lines(remotes) {
			if !loopDeliveryRemote(rt.Trim(remote), tValue.Repo) {
				return "", DbError{Message: mismatch}
			}
		}
	}
	branch := "refs/heads/" + tValue.Head + "^{commit}"
	raw, err := loopDeliveryCommand(h, root, "git", []string{"rev-parse", "--verify", branch})
	if err != nil {
		return "", DbError{Message: "delivery: local head branch is missing"}
	}
	local := rt.Trim(raw)
	if !loopDeliverySha(local) {
		return "", DbError{Message: "delivery: invalid local head commit"}
	}
	head, err := loopDeliveryCommand(h, root, "git", []string{"rev-parse", "--verify", "HEAD^{commit}"})
	if err != nil {
		return "", DbError{Message: "delivery: cannot resolve checkout HEAD"}
	}
	if rt.Trim(head) != local {
		return "", DbError{Message: "delivery: checkout HEAD does not match the delivery head"}
	}
	status, err := loopDeliveryCommand(h, root, "git", []string{"status", "--porcelain", "--untracked-files=normal"})
	if err != nil {
		return "", DbError{Message: "delivery: cannot inspect working tree"}
	}
	if !(status == "") {
		return "", DbError{Message: "delivery: working tree is not clean"}
	}
	return local, nil
}

func loopDeliveryCheck(h *Host, tValue LoopDelivery, root string) (string, error) {
	local, err := loopDeliveryCheckout(h, tValue, root)
	if err != nil {
		return "", err
	}
	owner := rt.Split(tValue.Repo, "/")[0]
	endpoint := "repos/" + tValue.Repo
	pulls, err := loopDeliveryAPI(h, root, endpoint+"/pulls", []string{"state=all", "head=" + owner + ":" + tValue.Head, "base=" + tValue.Base, "per_page=100"})
	if err != nil {
		return "", err
	}
	number, err := loopDeliveryPull(tValue, pulls, local)
	if err != nil {
		return "", err
	}
	detail, err := loopDeliveryAPI(h, root, endpoint+"/pulls/"+strconv.Itoa(number), []string{})
	if err != nil {
		return "", err
	}
	sha, err := loopDeliveryMerge(tValue, detail, number, local)
	if err != nil {
		return "", err
	}
	workflow := endpoint + "/actions/workflows/" + tValue.Workflow
	definition, err := loopDeliveryAPI(h, root, workflow, []string{})
	if err != nil {
		return "", err
	}
	if boardDisplay(definition, "path", "") != ".github/workflows/"+tValue.Workflow {
		return "", DbError{Message: "delivery: configured workflow path does not match"}
	}
	runs, err := loopDeliveryAPI(h, root, workflow+"/runs", []string{"event=push", "branch=" + tValue.Base, "head_sha=" + sha, "per_page=100"})
	if err != nil {
		return "", err
	}
	id, err := loopDeliveryRuns(tValue, runs, sha)
	if err != nil {
		return "", err
	}
	return "delivery: merged pull request #" + strconv.Itoa(number) + "; post-merge workflow run " + strconv.Itoa(id) + " succeeded at " + sha, nil
}

func loopVerifyDelivery(h *Host, gate LoopGate, root string, fields rt.Map[string, string]) LoopGate {
	target, err := loopDeliveryTarget(fields)
	if err != nil {
		failure := err.(DbError)
		return LoopGate{ExitCode: new(int32(4)), Stage: "invalid_feedback", Output: failure.Message, ManifestSummary: gate.ManifestSummary}
	}
	if target == nil {
		return gate
	}
	result := gate
	proof, err := loopDeliveryCheck(h, *target, root)
	if err != nil {
		failure := err.(DbError)
		result.ExitCode = new(int32(1))
		result.Stage = "delivery"
		result.Output += ("\n[PR delivery incomplete] " + failure.Message + "\n")
		return result
	}
	result.Output += ("\n" + proof + "\n")
	return result
}

func loopStopReason(stage string) *rt.Tuple2[string, byte] {
	switch stage {
	case "invalid_feedback", "tampered_holdout":
		return new(rt.Tuple2[string, byte]{A: stage, B: 4})
	case "sme_gate":
		return new(rt.Tuple2[string, byte]{A: "sme_gate_required", B: 6})
	case "inventory_gate", "sprint_checkpoint":
		return new(rt.Tuple2[string, byte]{A: stage, B: 6})
	default:
		return nil
	}
}

func loopFirstStopReason(gate LoopGate, iteration int) *rt.Tuple2[string, byte] {
	reason := loopStopReason(gate.Stage)
	if reason == nil && gate.ExitCode == nil && iteration == 0 {
		return new(rt.Tuple2[string, byte]{A: "check_timeout", B: 5})
	}
	return reason
}
