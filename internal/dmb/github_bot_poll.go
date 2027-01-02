package dmb

import (
	"slices"
	"strconv"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type GhbPoll struct {
	Repos   []string
	Item    string
	DryRun  bool
	Tracked int
}

func ghbPollArgs(repo, item string) []string {
	if item == "" {
		return []string{"pr", "list", "-R", repo, "--state", "open", "--json", "number,title,headRefOid,isDraft"}
	}
	parts := rt.Split(item, ":")
	var fields string
	if parts[0] == "issue" {
		fields = "number,title,state,labels"
	} else {
		fields = "number,title,headRefOid,isDraft,state"
	}
	return []string{parts[0], "view", parts[1], "-R", repo, "--json", fields}
}

func ghbPollSummary(repo string, poll GhbPoll, raw string) string {
	payload, err := jsonx.Parse(raw)
	if err != nil {
		payload = jsonx.Value{}
	}
	suffix := "dry_run=" + strconv.FormatBool(poll.DryRun) + ", tracked=" + strconv.Itoa(poll.Tracked) + ")"
	if poll.Item == "" {
		var count int
		if payload.IsList() {
			count = payload.Len()
		} else {
			count = 0
		}
		return "bot: polled " + repo + " (" + strconv.Itoa(count) + " open PRs, " + suffix
	}
	title := simDebug(boardDisplay(payload, "title", ""))
	state := boardDisplay(payload, "state", "")
	return "bot: polled " + repo + "#" + poll.Item + " (state=" + state + ", title=" + title + ", " + suffix
}

func ghbPollCycle(h *Host, poll GhbPoll) (bool, error) {
	ok := true
	for _, repo := range poll.Repos {
		found := doctorTool(h, "gh")
		if found == nil {
			h.Stdio.Eprintln("bot: `gh` CLI not found on PATH")
			return false, nil
		}
		cmd := sys.NewCommand(*found)
		cmd.Args = ghbPollArgs(repo, poll.Item)
		var action string
		if poll.Item == "" {
			action = "listing PRs for " + repo
		} else {
			action = "viewing " + poll.Item + " in " + repo
		}
		result, err := h.Process.Run(cmd)
		if err != nil {
			switch failure := err.(type) {
			case sys.Nonzero:
				h.Stdio.Eprintln("bot: failed " + action + ": " + rt.Trim(failure.Output.Stderr))
				ok = false
				continue
			case sys.IoError:
				h.Stdio.Eprintln("bot: failed " + action + ": " + gateMapError(failure.Kind))
				ok = false
				continue
			default:
				panic("unreachable")
			}
		}
		if err := h.Stdio.Write([]byte(cqIso(h) + " " + ghbPollSummary(repo, poll, result.Stdout) + "\n")); err != nil {
			return false, err
		}
	}
	return ok, nil
}

func ghbPoll(h *Host, brand jsonx.Value, cmd string, args []string, dir string) (byte, error) {
	repo := rt.Or(boardOption(args, "--repo"), "")
	item := rt.Or(boardOption(args, "--item"), "")
	if !(item == "") {
		if !(findRule(compileRule("^(?:pr|issue):\\d+$"), item, 0) != nil) {
			h.Stdio.Eprintln("bot " + cmd + ": --item must be pr:N or issue:N")
			return 2, nil
		}
		if repo == "" {
			h.Stdio.Eprintln("bot " + cmd + ": --item needs --repo owner/name")
			return 2, nil
		}
	}
	var repos []string
	if !(repo == "") {
		if !ghbValidRepo(repo) {
			h.Stdio.Eprintln("bot " + cmd + ": --repo must be owner/name")
			return 2, nil
		}
		repos = append(repos, repo)
	} else {
		if rt.Try(ghbLoadConfig(h, brand)).Err != nil {
			h.Stdio.Eprintln("bot " + cmd + ": no GitHub App configured; pass --repo owner/name")
			return 1, nil
		}
		repos = ghbDiscover(h, brand)
	}
	tracked := ghbItems(h, nativeJoin(dir, "bot-state.json")).Len()
	poll := GhbPoll{Repos: repos, Item: item, DryRun: slices.Contains(args, "--dry-run"), Tracked: tracked}
	interval, err := rt.ParseCount(rt.Or(boardOption(args, "--interval"), "120"))
	if err != nil {
		interval = 120
	}
	for {
		ok, err := ghbPollCycle(h, poll)
		if err != nil {
			return 0, err
		}
		if cmd == "once" {
			if ok {
				return 0, nil
			}
			return 1, nil
		}
		left := interval
		for left > 0 {
			chunk := min(left, 86400)
			h.Clock.Sleep(time.Duration(int64(chunk)) * time.Second)
			left -= chunk
		}
	}
}
