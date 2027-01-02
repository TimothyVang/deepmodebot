package dmb

import (
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const watchOrcaPrefix string = "⚠ deepmodebot rules:"

func watchAppend(h *Host, path, row string) {
	dir, _ := rt.ParentPath(path)
	if !(dir == "") {
		if err := h.Fs.MakeDirAll(dir); err != nil {
			return
		}
	}
	fd, err := h.Fs.OpenMode(path, sys.OpenAppend, 384)
	if err != nil {
		return
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	_ = h.Fs.WriteAll(fd, []byte(row+"\n"))
}

func watchLocal(h *Host, name string) string {
	return rt.JoinPath(rt.JoinPath(rulesHome(h), ".deepmodebot"), name)
}

func watchLog(h *Host, event, fields string) {
	watchAppend(h, watchLocal(h, "rules-watch.log"), `{"at":"`+cqIso(h)+`","event":"`+event+"\","+fields+"}")
}

func watchSink(h *Host, channel, fields string) bool {
	path := rt.Or(h.Env.Var("DEEPMODEBOT_NOTIFY_SINK"), "")
	if rt.Trim(path) == "" {
		return false
	}
	watchAppend(h, path, `{"channel":"`+channel+"\","+fields+"}")
	return true
}

func watchWindowsToast(h *Host, exe string, title, body string) bool {
	script := `
$ErrorActionPreference = 'Stop'
[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] > $null
[Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime] > $null
$t = [Security.SecurityElement]::Escape($env:DMB_TOAST_TITLE)
$b = [Security.SecurityElement]::Escape($env:DMB_TOAST_BODY)
$x = New-Object Windows.Data.Xml.Dom.XmlDocument
$x.LoadXml("<toast><visual><binding template='ToastGeneric'><text>$t</text><text>$b</text></binding></visual></toast>")
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier($env:DMB_TOAST_APP).Show([Windows.UI.Notifications.ToastNotification]::new($x))
`
	cmd := sys.NewCommand(exe)
	cmd.Args = []string{"-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script}
	env := []string{"DMB_TOAST_TITLE=" + title, "DMB_TOAST_BODY=" + body, `DMB_TOAST_APP={1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe`}
	for _, pair := range h.Env.Entries() {
		key, err := rt.Text(pair.Key)
		if err != nil {
			continue
		}
		if strings.HasPrefix(rt.AsciiUpper(key), "DMB_TOAST_") {
			continue
		}
		value, err := rt.Text(pair.Value)
		if err != nil {
			continue
		}
		env = append(env, key+"="+value)
	}
	cmd.Env = new(env)
	options := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Discard, Stderr: sys.Discard, OwnGroup: false, ResetSigpipe: true, Detached: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		return false
	}
	subject := child.Detach()
	if subject.Err == nil {
		return true
	}
	errorValue := subject.Err.(sys.IoDetachError)
	errorValue.Child.Abort()
	return false
}

func watchToast(h *Host, title, body string) bool {
	if watchSink(h, "toast", "\"title\":"+jsonx.Encode(title)+",\"body\":"+jsonx.Encode(body)) {
		return true
	}
	capped := firstChars(body, 400)
	if sys.Target() == sys.Windows {
		found2 := sys.Which(h.Env, h.Fs, "powershell.exe", sys.AllowScripts)
		if found2 == nil {
			found := sys.Which(h.Env, h.Fs, "powershell", sys.AllowScripts)
			if found == nil {
				return false
			}
			found2 = new(*found)
		}
		exe := *found2
		return watchWindowsToast(h, exe, title, capped)
	}
	mac := sys.Target() == sys.MacOS
	var v string
	if mac {
		v = "osascript"
	} else {
		v = "notify-send"
	}
	found := sys.Which(h.Env, h.Fs, v, sys.AllowScripts)
	if found == nil {
		return false
	}
	exe2 := *found
	cmd := sys.NewCommand(exe2)
	if mac {
		cmd.Args = []string{"-e", "on run argv\ndisplay notification (item 2 of argv) with title (item 1 of argv)\nend run", title, capped}
	} else {
		cmd.Args = []string{title, capped}
	}
	out, err := h.Process.Run(cmd)
	if err != nil {
		return false
	}
	return out.Status == sys.ExitCode(0)
}

func watchTargets(h *Host, entries []WatchEntry, rows []jsonx.Value, cwd string) rt.Set[string] {
	var targets rt.Set[string]
	for _, e := range entries {
		if len(e.Changes) == 0 && e.Problem == "" && e.Initialized {
			continue
		}
		if e.Scope == "repo" {
			watchRepoTargets(h, rows, e.Root, &targets)
		} else {
			watchUserTargets(h, rows, cwd, e.Scope == "user", &targets)
		}
	}
	return targets
}

func watchRepoTargets(h *Host, rows []jsonx.Value, root string, targets *rt.Set[string]) {
	root = watchPathKey(h, root)
	for _, row := range rows {
		if watchPathKey(h, watchString(row, "path")) == root {
			targets.Insert(watchString(row, "id"))
		}
	}
}

func watchPathKey(h *Host, path string) string {
	key, err := normCompareKey(h, path)
	if err != nil {
		return path
	}
	return key
}

func watchUserTargets(h *Host, rows []jsonx.Value, cwd string, fallback bool, targets *rt.Set[string]) {
	here := false
	recent := ""
	var latest int64
	for _, row := range rows {
		id := watchString(row, "id")
		if cwd != "" {
			matched, _ := inside(h, cwd, watchString(row, "path"))
			if matched {
				here = true
				targets.Insert(id)
				continue
			}
		}
		activityValue, _ := row.Get("lastActivityAt")
		activity := rt.Or(activityValue.AsInt64(), 0)
		if recent == "" || activity >= latest {
			recent = id
			latest = activity
		}
	}
	if fallback && !here && recent != "" {
		targets.Insert(recent)
	}
}

func watchOrcaArgs(id string, current, comment string, targeted, fresh bool) []string {
	ours := strings.HasPrefix(current, watchOrcaPrefix)
	args := []string{"worktree", "set", "--worktree", "id:" + id}
	if targeted {
		if fresh {
			args = append(args, "--unread")
		}
		if (current == "" || ours) && current != comment {
			args = append(args, "--comment")
			args = append(args, comment)
		}
	} else if ours {
		args = append(args, "--comment")
		args = append(args, "")
	}
	if len(args) == 4 {
		return []string{}
	}
	args = append(args, "--json")
	return args
}

func watchOrca(h *Host, n WatchNotice, cwd string, fresh bool) []string {
	v, ok := strings.CutPrefix(n.Status, "⚠")
	if !ok {
		v = n.Status
	}
	short := rt.Trim(v)
	var comment string
	if n.Message == "" {
		comment = ""
	} else {
		comment = watchOrcaPrefix + " " + short + ". Run `deepmodebot rules review --user` (or in the repo) to decide."
	}
	if watchSink(h, "orca", "\"comment\":"+jsonx.Encode(comment)+",\"cwd\":"+jsonx.Encode(cwd)+",\"unread\":"+strconv.FormatBool(fresh && !(comment == ""))) {
		return []string{}
	}
	found := sys.Which(h.Env, h.Fs, "orca", sys.AllowScripts)
	if found == nil {
		return []string{}
	}
	exe := *found
	cmd := sys.NewCommand(exe)
	cmd.Args = []string{"worktree", "list", "--json"}
	out, err := h.Process.Run(cmd)
	if err != nil {
		return []string{}
	}
	data, err := jsonx.Parse(out.Stdout)
	if err != nil {
		return []string{}
	}
	result, ok2 := data.Get("result")
	if !ok2 {
		result = data
	}
	trees, ok3 := result.Get("worktrees")
	if !ok3 {
		trees = result
	}
	var rows []jsonx.Value
	for i := range trees.Len() {
		found2 := trees.LookupAt(i)
		if found2 == nil {
			continue
		}
		ok5 := watchString(*found2, "path") == ""
		if !ok5 {
			v2, _ := found2.Get("isArchived")
			ok5 = rt.Or(v2.AsBool(), false)
		}
		if ok5 {
			continue
		}
		rows = append(rows, *found2)
	}
	targets := watchTargets(h, n.Entries, rows, cwd)
	var marked []string
	for _, row := range rows {
		v2, _ := row.Get("id")
		found2 := v2.AsString()
		if found2 == nil {
			continue
		}
		targeted := targets.Has(*found2)
		if targeted {
			marked = append(marked, watchString(row, "path"))
		}
		cmd.Args = watchOrcaArgs(*found2, watchString(row, "comment"), comment, targeted, fresh)
		if !(len(cmd.Args) == 0) {
			if _, err := h.Process.Run(cmd); err != nil {
				continue
			}
		}
	}
	return marked
}

func rulesWatchCheck(h *Host, cwd string, channels []string) WatchNotice {
	n := rulesWatchSummary(watchCollect(h, cwd))
	if len(channels) == 0 {
		return n
	}
	path := watchLocal(h, "rules-watch-state.json")
	state := watchObject(h, path)
	fp := n.Fingerprint
	if slices.Contains(channels, "toast") {
		v, _ := state.Get("fingerprint")
		prev := rt.Or(v.AsString(), "")
		v2, _ := state.Get("toasted_at")
		timeValue := rt.Or(v2.AsFloat(), 0.0)
		if fp == "" {
			found := state.Remove("fingerprint")
			if found == nil {
				found = new(jsonx.Value{})
			}
			found2 := state.Remove("toasted_at")
			if found2 == nil {
				found2 = new(jsonx.Value{})
			}
		} else if prev != fp || boardNow(h)-timeValue > 86400.0 {
			body, ok3 := strings.CutPrefix(n.Message, "deepmodebot: ")
			if !ok3 {
				body = n.Message
			}
			if watchToast(h, "deepmodebot: agent rules need your review", body) {
				state.Insert("fingerprint", jsonx.String(fp))
				v3, err := jsonx.Parse(jsonx.Encode(boardNow(h)))
				if err != nil {
					v3 = jsonx.Value{}
				}
				state.Insert("toasted_at", v3)
				n.Toasted = new(true)
			}
		}
	}
	if slices.Contains(channels, "orca") {
		v3, _ := state.Get("orca_fingerprint")
		prev2 := rt.Or(v3.AsString(), "")
		marked := watchOrca(h, n, cwd, prev2 != fp)
		n.Orca = new(marked)
		state.Insert("orca_fingerprint", jsonx.String(fp))
	}
	watchSave(h, path, state)
	if !(n.Message == "") {
		watchLog(h, "notice", "\"pending\":"+strconv.Itoa(n.Pending)+`,"fingerprint":"`+fp+`","channels":`+jsonx.Encode(channels))
	}
	return n
}

func rulesNotifyBlocked(h *Host, reason, cwd string) {
	watchLog(h, "blocked", "\"reason\":"+jsonx.Encode(reason)+",\"cwd\":"+jsonx.Encode(cwd))
	path := watchLocal(h, "rules-watch-state.json")
	state := watchObject(h, path)
	hash := hex.EncodeToString(rt.SHA256([]byte(reason)))
	key := hash[:16]
	now := boardNow(h)
	v, _ := state.Get("blocked")
	last := decisionFields(v)
	v2, _ := last.Get(key)
	if found := v2.AsFloat(); found != nil && now-*found < 60.0 {
		return
	}
	parts := rt.SplitN(reason, ". ", 2)
	head, ok3 := strings.CutPrefix(parts[0], "deepmodebot rule approval: ")
	if !ok3 {
		head = reason
	}
	watchToast(h, "deepmodebot blocked an agent rule change", head)
	for _, id := range slices.Clone(last.Keys()) {
		v3, _ := last.Get(id)
		prev := rt.Or(v3.AsFloat(), now-60.0)
		if now-prev >= 60.0 {
			found2 := last.Remove(id)
			if found2 == nil {
				found2 = new(jsonx.Value{})
			}
		}
	}
	v3, err := jsonx.Parse(jsonx.Encode(now))
	if err != nil {
		v3 = jsonx.Value{}
	}
	last.Insert(key, v3)
	v4, err := jsonx.Parse(jsonx.Encode(last))
	if err != nil {
		v4 = jsonx.Value{}
	}
	state.Insert("blocked", v4)
	watchSave(h, path, state)
}
