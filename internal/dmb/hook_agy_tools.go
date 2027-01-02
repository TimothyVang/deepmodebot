package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type AgyKind int

const (
	AgyKindWrite AgyKind = iota
	AgyKindOmpEdit
	AgyKindShell
	AgyKindEval
	AgyKindRead
	AgyKindSpawn
	AgyKindWorkflow
	AgyKindSwarm
	AgyKindOther
)

var agyKindNames = [...]string{"Write", "OmpEdit", "Shell", "Eval", "Read", "Spawn", "Workflow", "Swarm", "Other"}

func (v AgyKind) String() string      { return "AgyKind." + agyKindNames[v] }
func (v AgyKind) EnumNames() []string { return agyKindNames[:] }

type AgyCall struct {
	Name     string
	Kind     AgyKind
	Args     jsonx.Value
	Cwd      string
	Command  string
	Script   string
	Targets  []string
	RawCount int
}

func agyFirst(args jsonx.Value, keys []string, fallback string) string {
	for _, key := range keys {
		v, v2 := args.Get(key)
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			return rt.Or(result.Value.AsString(), fallback)
		}
	}
	return fallback
}

func agyKind(name string, mcp bool) AgyKind {
	switch name {
	case "write_file", "edit_file", "write_to_file", "replace_file_content", "multi_replace_file_content":
		return AgyKindWrite
	case "run_command", "execute_command", "bash":
		return AgyKindShell
	case "read_file", "view_file", "grep_search", "find_by_name", "list_dir":
		return AgyKindRead
	case "invoke_subagent":
		return AgyKindSpawn
	case "run_workflow":
		return AgyKindWorkflow
	case "swarm":
		return AgyKindSwarm
	default:
	}
	if !mcp {
		return AgyKindOther
	}
	low := rt.AsciiLower(name)
	if low == "edit" || strings.HasSuffix(low, "_edit") && !strings.HasSuffix(low, "_ast_edit") {
		return AgyKindOmpEdit
	}
	if low == "write" || low == "ast_edit" || strings.HasSuffix(low, "_write") || strings.HasSuffix(low, "_ast_edit") || strings.HasSuffix(low, "_write_file") || strings.HasSuffix(low, "_edit_file") {
		return AgyKindWrite
	}
	if ciIn([]string{"sh", "exec", "command"}, low) || strings.HasSuffix(low, "_sh") || strings.HasSuffix(low, "_bash") || strings.HasSuffix(low, "_exec") || strings.HasSuffix(low, "_command") {
		return AgyKindShell
	}
	if low == "eval" || strings.HasSuffix(low, "_eval") {
		return AgyKindEval
	}
	if ciIn([]string{"read", "grep", "glob"}, low) || strings.HasSuffix(low, "_read") || strings.HasSuffix(low, "_grep") || strings.HasSuffix(low, "_glob") {
		return AgyKindRead
	}
	return AgyKindOther
}

func agyTargets(args jsonx.Value, edit, mcp bool) ([]string, int) {
	var raw []string
	for _, key := range []string{"Path", "TargetFile", "path", "targetFile", "file_path"} {
		if found := hookString(args, key); found != nil {
			raw = append(raw, rt.Trim(*found))
		}
	}
	for _, path := range visualStrings(args, "paths") {
		raw = append(raw, rt.Trim(path))
	}
	if edit {
		for _, path2 := range hookExtractOmpEditTargets(boardDisplay(args, "input", ""), true) {
			raw = append(raw, path2)
		}
	}
	var seen rt.Set[string]
	var targets []string
	for _, item := range raw {
		var path2 string
		if edit || mcp {
			path2 = hookStripOmpTargetWrappers(item)
		} else {
			path2 = item
		}
		if path2 == "" || seen.Has(path2) {
			continue
		}
		seen.Insert(path2)
		if !(edit || mcp) || !hookIsSessionURL(path2) {
			targets = append(targets, path2)
		}
	}
	return targets, seen.Len()
}

func agyCall(h *Host, tool jsonx.Value, cwd string) AgyCall {
	raw := boardDisplay(tool, "name", "")
	name := raw
	args, _ := tool.Get("args")
	if !args.IsObject() {
		args = cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
	if raw == "call_mcp_tool" {
		name = agyFirst(args, []string{"ToolName", "toolName", "tool_name"}, raw)
		inner, ok2 := args.Get("Arguments")
		if !ok2 {
			v, _ := args.Get("arguments")
			inner = v
		}
		if inner.IsObject() {
			args = inner
		}
	}
	mcp := raw == "call_mcp_tool" || strings.HasPrefix(name, "mcp_") || strings.HasPrefix(name, "omp_")
	kind := agyKind(name, mcp)
	call := AgyCall{Name: name, Kind: kind, Args: args, Cwd: cwd}
	if kind == AgyKindShell || kind == AgyKindEval || kind == AgyKindWorkflow {
		overrideDir := rt.Trim(agyFirst(call.Args, []string{"Cwd", "cwd"}, ""))
		if !(overrideDir == "") {
			call.Cwd = hookAbsolute(h, overrideDir, cwd)
		}
		if kind == AgyKindShell {
			call.Command = agyFirst(call.Args, []string{"CommandLine", "command", "cmd"}, "")
		}
		if kind == AgyKindEval {
			call.Command = agyFirst(call.Args, []string{"code", "Code"}, "")
		}
		if kind == AgyKindWorkflow {
			call.Command = agyFirst(call.Args, []string{"Script", "script"}, "")
			call.Script = rt.Trim(agyFirst(call.Args, []string{"ScriptPath", "scriptPath", "script_path"}, ""))
		}
	} else if kind == AgyKindWrite || kind == AgyKindOmpEdit {
		targets, count := agyTargets(call.Args, kind == AgyKindOmpEdit, mcp)
		call.Targets = targets
		call.RawCount = count
	}
	return call
}

func agyLines(text string) int {
	if text == "" {
		return 0
	}
	return len(rt.Split(text, "\n"))
}

func agyWritten(args jsonx.Value, edit bool) (int, string) {
	if edit {
		text := boardDisplay(args, "input", "")
		added := 0
		for _, line := range rt.Lines(text) {
			if strings.HasPrefix(line, "+") {
				added++
			}
		}
		return added, text
	}
	keys := []string{"Content", "CodeContent", "Replacement", "ReplacementContent", "content", "rewrite"}
	count := agyLines(agyFirst(args, keys, ""))
	var parts []string
	for _, key := range keys {
		if found := hookString(args, key); found != nil {
			parts = append(parts, *found)
		}
	}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "Edits", B: "Replacement"}, rt.Tuple2[string, string]{A: "ReplacementChunks", B: "ReplacementContent"}} {
		for _, row := range rulesRows(args, item.A) {
			if found := hookString(row, item.B); found != nil {
				count += agyLines(*found)
				parts = append(parts, *found)
			}
		}
	}
	return count, strings.Join(parts, "\n")
}

func agyRoots(h *Host, session AgySession, event jsonx.Value) []string {
	roots := slices.Clone(session.Roots)
	if !(hookCwd(event, "", "cwd") == "") {
		return roots
	}
	var seen rt.Set[string]
	for _, root := range roots {
		seen.Insert(loopNormcaseKey(root))
	}
	items := rulesRows(event, "workspacePaths")
	end := len(items)
	for i := 1; i < end; i++ {
		path := rt.Trim(rt.Or(items[i].AsString(), ""))
		if path == "" {
			continue
		}
		for _, root2 := range hookResolveProjectRoots(h, hookExpandUserPath(h, path)) {
			key := loopNormcaseKey(root2)
			if !seen.Has(key) {
				seen.Insert(key)
				roots = append(roots, root2)
			}
		}
	}
	return roots
}

func agyAllowed(h *Host, roots []string, event jsonx.Value) []string {
	var allowed []string
	for _, root := range roots {
		allowed = append(allowed, wsReal(h, root))
	}
	for _, surface := range []string{"antigravity", "antigravity-cli", "antigravity-ide"} {
		allowed = append(allowed, wsReal(h, nativeJoin(homeDir(h), ".gemini/"+surface+"/brain")))
	}
	art := rt.Trim(boardDisplay(event, "artifactDirectoryPath", ""))
	if !(art == "") {
		allowed = append(allowed, wsReal(h, hookExpandUserPath(h, art)))
	}
	for _, dir := range hookExtraWriteRootsFor(h, roots) {
		allowed = append(allowed, wsReal(h, dir))
	}
	return allowed
}

func agyPrefix(h *Host, path string) (string, error) {
	meta, err := h.Fs.StatFollow(path)
	if err != nil {
		return "", err
	}
	if meta.Kind != sys.KindFile {
		return "", DbError{Message: "not a regular file"}
	}
	fd, err := h.Fs.Open(path, sys.OpenRead)
	if err != nil {
		return "", err
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	bytesValue := []byte(nil)
	for len(bytesValue) < 65536 {
		n, err := h.Fs.ReadSomeMax(fd, &bytesValue, 65536-len(bytesValue))
		if err != nil {
			return "", err
		}
		if n == 0 {
			break
		}
	}
	return rt.Lossy(bytesValue), nil
}

func agyWorkflow(h *Host, call *AgyCall, allowed []string) *string {
	if call.Script == "" {
		return nil
	}
	path := wsReal(h, hookAbsolute(h, call.Script, call.Cwd))
	label := "deepmodebot: run_workflow ScriptPath `" + call.Script + "`"
	if !hookPathInsideAny(h, path, allowed) {
		return new(label + " resolves outside allowed roots; blocking fail-closed.")
	}
	body, err := agyPrefix(h, path)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			return new(label + " could not be read for safety inspection (" + gateMapError(failure.Kind) + "); blocking fail-closed.")
		case DbError:
			return new(label + " could not be read for safety inspection (" + failure.Message + "); blocking fail-closed.")
		default:
			panic("unreachable")
		}
	}
	if call.Command == "" {
		call.Command = body
	} else {
		call.Command = call.Command + "\n" + body
	}
	return nil
}
