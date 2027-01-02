package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type AgentsStatus struct {
	File    string `json:"file,required"`
	Preview string `json:"preview"`
	Status  string `json:"status,required"`
}

type AgentsPlan struct {
	Name    string
	Path    string
	Current string
	Wanted  string
	Exists  bool
}

var agentsFiles []string = []string{"AGENTS.md", "CLAUDE.md", ".omp/RULES.md"}

func agentsSafeTarget(h *Host, root, name string) (string, error) {
	path := root
	for _, part := range rt.Split(rt.Replace(name, "\\", "/"), "/") {
		if part == ".." || part == "" || strings.Contains(part, ":") {
			return "", UsageError{Message: "invalid path: " + name}
		}
		path = nativeJoin(path, part)
		meta, err := h.Fs.Lstat(path)
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
				continue
			}
			if failure2, ok2 := err.(sys.IoError); ok2 {
				return "", UsageError{Message: gateMapError(failure2.Kind)}
			}
		}
		if meta.Kind == sys.KindSymlink {
			return "", UsageError{Message: path + " is a symlink or junction; refusing to write through it"}
		}
	}
	return path, nil
}

func agentsWrite(h *Host, path, text string) error {
	bytesValue := []byte(nil)
	bytesValue = append(bytesValue, text...)
	if err := func() error {
		if result := rt.Try(rt.ParentPathIn(rt.HostFlavor(), path)); result.Err == nil && !(result.Value == "") {
			if err := h.Fs.MakeDirAll(result.Value); err != nil {
				return err
			}
		}
		if err := h.Fs.WriteAtomic(path, bytesValue); err != nil {
			return err
		}
		return nil
	}(); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	return nil
}

func agentsCurrent(h *Host, path string) (*string, error) {
	bytesValue, err := h.Fs.Read(path)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			return nil, nil
		}
		if failure2, ok2 := err.(sys.IoError); ok2 {
			return nil, UsageError{Message: gateMapError(failure2.Kind)}
		}
	}
	text, err := rt.Text(bytesValue)
	if err != nil {
		return nil, UsageError{Message: path + " is not valid UTF-8"}
	}
	return new(text), nil
}

func agentsPlan(h *Host, root string, overwrite bool) ([]AgentsPlan, error) {
	report := agentsAuditRepo(h, root)
	blocks := []string{agentsWrapBlock(agentsRepoBlock(h, report, root)), agentsWrapBlock("@AGENTS.md"), agentsOmpRulesBlock(h, report, root)}
	titles := []string{"# Agent instructions", "# Claude Code", "# Sticky worker rules"}
	var ops []AgentsPlan
	for i := range len(agentsFiles) {
		name := agentsFiles[i]
		path, err := agentsSafeTarget(h, root, name)
		if err != nil {
			return nil, err
		}
		old, err := agentsCurrent(h, path)
		if err != nil {
			return nil, err
		}
		current := rt.Or(old, "")
		var wanted string
		if overwrite {
			wanted = titles[i] + "\n\n" + blocks[i]
		} else if name == "CLAUDE.md" && agentsHasImport(agentsStripManagedSpans(current)) {
			wanted = current
		} else {
			v, err := agentsUpsert(current, blocks[i])
			if err != nil {
				return nil, err
			}
			wanted = v
		}
		ops = append(ops, AgentsPlan{Name: name, Path: path, Current: current, Wanted: wanted, Exists: old != nil})
	}
	return ops, nil
}

func agentsBackup(h *Host, dir string, plan []AgentsPlan, output *string) (*string, error) {
	var backup *string
	now := liveStamp(h)
	stamp := rt.Replace(rt.Replace(now[:19], "-", ""), ":", "")
	folder := ".scratch/agents-md-backup/" + stamp
	for _, op := range plan {
		if !op.Exists {
			continue
		}
		dest, err := agentsSafeTarget(h, dir, folder+"/"+op.Name)
		if err != nil {
			return nil, err
		}
		if fileExists(h, dest) {
			return nil, UsageError{Message: "backup already exists: " + dest}
		}
		if err := agentsWrite(h, dest, op.Current); err != nil {
			return nil, err
		}
		backup = new(folder)
	}
	if backup != nil {
		*output += ("backed up the old files to " + folder + "\n")
	}
	return backup, nil
}

func agentsBuild(h *Host, root string, overwrite bool, dry, json bool) (string, error) {
	dir, err := realPath(h, root)
	if err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: gateMapError(failure.Kind)}
	}
	plan, err := agentsPlan(h, dir, overwrite)
	if err != nil {
		return "", err
	}
	mirrors, err := agentsPlanSkillMirrors(h, dir)
	if err != nil {
		return "", err
	}
	output := ""
	var backup *string
	if !dry && overwrite {
		v, err := agentsBackup(h, dir, plan, &output)
		if err != nil {
			return "", err
		}
		backup = v
	}
	var files []AgentsStatus
	for _, op := range plan {
		var status string
		if op.Wanted == op.Current {
			status = "up to date"
		} else if dry {
			status = "would change"
		} else {
			if err := agentsWrite(h, op.Path, op.Wanted); err != nil {
				return "", err
			}
			if op.Current == "" {
				status = "created"
			} else {
				status = "written"
			}
		}
		var v2 string
		if dry {
			v2 = op.Wanted
		} else {
			v2 = ""
		}
		files = append(files, AgentsStatus{File: op.Name, Status: status, Preview: v2})
	}
	v2, err := agentsExecuteSkillMirrors(h, mirrors, dry)
	if err != nil {
		return "", err
	}
	for _, item := range v2 {
		files = append(files, item)
	}
	if json {
		return prettyJSON("{\"backup\":" + jsonx.Encode(backup) + ",\"dry_run\":" + strconv.FormatBool(dry) + ",\"files\":" + jsonx.Encode(files) + ",\"ok\":true}"), nil
	}
	for _, f := range files {
		if dry {
			output += ("--- " + f.File + " (" + f.Status + ")\n" + f.Preview + "\n")
		} else {
			output += (f.File + ": " + f.Status + "\n")
		}
	}
	return output, nil
}

func agentsUser(h *Host, home string, write, json bool) (string, error) {
	target := nativeJoin(home, ".claude/CLAUDE.md")
	if result := rt.Try(h.Fs.Lstat(target)); result.Err == nil && result.Value.Kind == sys.KindSymlink {
		return "", UsageError{Message: target + " is a symlink; refusing to write through it"}
	}
	path, err := agentsSafeTarget(h, home, ".claude/CLAUDE.md")
	if err != nil {
		return "", err
	}
	v, err := agentsCurrent(h, path)
	if err != nil {
		return "", err
	}
	current := rt.Or(v, "")
	wanted, err := agentsUpsert(current, agentsWrapBlock(agentsFinishLine))
	if err != nil {
		return "", err
	}
	var status string
	if !write {
		if current == wanted {
			status = "unchanged"
		} else {
			status = "would change"
		}
	} else if current == wanted {
		status = "up to date"
	} else {
		if !(current == "") {
			v2, err := agentsSafeTarget(h, home, ".claude/CLAUDE.md.bak")
			if err != nil {
				return "", err
			}
			if err := agentsWrite(h, v2, current); err != nil {
				return "", err
			}
		}
		if err := agentsWrite(h, path, wanted); err != nil {
			return "", err
		}
		if current == "" {
			status = "created"
		} else {
			status = "written"
		}
	}
	if json {
		return prettyJSON("{\"content\":" + jsonx.Encode(wanted) + `,"ok":true,"path":` + jsonx.Encode(path) + ",\"status\":" + jsonx.Encode(status) + "}"), nil
	}
	if write {
		return path + ": " + status, nil
	}
	return "--- " + path + " (" + status + "; rerun with --write to apply)\n" + wanted, nil
}

func agentsCheckFile(name, text string, issues *[]string) {
	if name == "CLAUDE.md" {
		var found bool
		found2 := false
		for _, line := range rt.Lines(text) {
			if rt.Trim(line) == "@AGENTS.md" {
				found = true
				found2 = true
				break
			}
		}
		if !found2 {
			found = false
		}
		if !found {
			*issues = append(*issues, "CLAUDE.md does not import @AGENTS.md")
		}
	} else {
		lines := len(rt.Lines(text))
		var budget int
		if name == "AGENTS.md" {
			budget = 200
		} else {
			budget = 120
		}
		if lines > budget {
			*issues = append(*issues, name+" has "+strconv.Itoa(lines)+" lines (> "+strconv.Itoa(budget)+" budget)")
		}
		if !strings.Contains(text, "<!-- deepmodebot:begin") || !strings.Contains(text, agentsEnd) {
			*issues = append(*issues, name+" missing managed deepmodebot block markers")
		}
	}
	if found := agentsMarkerIssue(name, text); found != nil {
		*issues = append(*issues, *found)
	}
}

func agentsCheck(h *Host, root string) []string {
	var issues []string
	scripts, _ := ompReadJSON(h, nativeJoin(root, "package.json")).Get("scripts")
	for _, name := range agentsFiles {
		v, _ := agentsCurrent(h, nativeJoin(root, name))
		if v == nil {
			issues = append(issues, name+" is missing")
			continue
		}
		agentsCheckFile(name, *v, &issues)
		agentsScriptIssues(name, *v, scripts, &issues)
	}
	for _, issue := range agentsMirrorIssues(h, root) {
		issues = append(issues, issue)
	}
	return issues
}

func agentsCLI(h *Host, args []string) (byte, error) {
	usage := "[build|check|user] [PATH] [--root DIR] [--overwrite] [--dry-run] [--write] [--json]"
	first, _ := rt.At(args, 0)
	sub := first == "check" || first == "build" || first == "user"
	var opts []string
	if sub {
		opts = slices.Clone(args[1:len(args)])
	} else {
		opts = slices.Clone(args)
	}
	v, err := gateUsage(h, "agents", opts, usage, []string{"--overwrite", "--dry-run", "--write", "--json"}, []string{"--root"})
	if err != nil {
		return 0, err
	}
	if v != nil {
		return *v, nil
	}
	root := "."
	i := 0
	for i < len(opts) {
		if opts[i] == "--root" {
			i++
		}
		if !strings.HasPrefix(opts[i], "-") {
			root = opts[i]
		}
		i++
	}
	json := slices.Contains(opts, "--json")
	if first == "build" || first == "user" {
		result, err := func() (string, error) {
			if first == "build" {
				v2, err := agentsBuild(h, root, slices.Contains(opts, "--overwrite"), slices.Contains(opts, "--dry-run"), json)
				if err != nil {
					return "", err
				}
				return v2, nil
			}
			v3, err := agentsUser(h, homeDir(h), slices.Contains(opts, "--write"), json)
			if err != nil {
				return "", err
			}
			return v3, nil
		}()
		if err != nil {
			failure := err.(UsageError)
			h.Stdio.Eprintln("dmb-gate agents " + first + " error: " + failure.Message)
			return 1, nil
		}
		if json || first == "user" {
			result += "\n"
		}
		if err := h.Stdio.Write([]byte(result)); err != nil {
			return 0, err
		}
		return 0, nil
	}
	issues := agentsCheck(h, root)
	ok2 := len(issues) == 0
	if json {
		if err := h.Stdio.Write([]byte(`{"engine":"` + runtimeName + `","ok":` + strconv.FormatBool(ok2) + ",\"issues\":" + jsonx.Encode(issues) + "}\n")); err != nil {
			return 0, err
		}
	} else if ok2 {
		if err := h.Stdio.Write([]byte("dmb-gate agents [OK]: AGENTS.md, CLAUDE.md and .omp/RULES.md in sync\n")); err != nil {
			return 0, err
		}
	} else {
		if err := h.Stdio.Write([]byte("dmb-gate agents [FAIL]:\n")); err != nil {
			return 0, err
		}
		for _, issue := range issues {
			if err := h.Stdio.Write([]byte("  - " + issue + "\n")); err != nil {
				return 0, err
			}
		}
	}
	if ok2 {
		return 0, nil
	}
	return 1, nil
}
