package dmb

import (
	"encoding/hex"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type HookRequestedPush struct {
	Root       string `json:"root,required"`
	Origin     string `json:"origin,required"`
	Branch     string `json:"branch,required"`
	PromptHash string `json:"prompt_hash,required"`
}

func hookPushID(value string) string {
	var clean strings.Builder
	for i := range len(value) {
		b := value[i]
		if rt.IsASCIIAlnum(b) || b == 95 || b == 45 {
			clean.WriteString(value[i : i+1])
		}
		if len(clean.String()) == 96 {
			break
		}
	}
	return clean.String()
}

func hookOmpSid(h *Host, ev jsonx.Value, ctx, payload jsonx.Value) string {
	manager, _ := ctx.Get("sessionManager")
	id, ok2 := manager.Get("sessionId")
	if !ok2 {
		v, _ := manager.Get("session_id")
		id = v
	}
	for _, raw := range []string{boardDisplay(ctx, "sessionId", ""), boardDisplay(ctx, "session_id", ""), rt.Or(id.AsString(), ""), boardDisplay(ev, "sessionId", ""), boardDisplay(ev, "session_id", ""), boardDisplay(payload, "sessionId", ""), boardDisplay(payload, "session_id", "")} {
		clean := hookPushID(raw)
		if !(clean == "") {
			return clean
		}
	}
	file, ok4 := manager.Get("sessionFile")
	if !ok4 {
		v2, _ := manager.Get("session_file")
		file = v2
	}
	for _, path := range []string{boardDisplay(ctx, "sessionFile", ""), boardDisplay(ctx, "session_file", ""), rt.Or(file.AsString(), ""), boardDisplay(payload, "sessionFile", "")} {
		if !(rt.Trim(path) == "") {
			digest := hex.EncodeToString(rt.SHA256([]byte(rt.Trim(path))))
			short := digest[:16]
			return "omp-" + short
		}
	}
	sid := hookPushID(rt.Or(h.Env.Var("OMP_SESSION_ID"), ""))
	if sid == "" {
		return "omp-default"
	}
	return sid
}

func hookOmpSessionPath(h *Host, sid string) string {
	dir := nativeJoin(homeDir(h), ".omp/agent/deepmodebot-guard")
	for _, key := range []string{"OMP_GUARD_DATA_DIR", "PLUGIN_DATA"} {
		path := rt.Or(h.Env.Var(key), "")
		if !(rt.Trim(path) == "") {
			dir = rt.Trim(path)
			break
		}
	}
	return nativeJoin(dir, "sessions/"+sid+".json")
}

func hookPushOriginID(urls string) *string {
	lines := rt.Lines(rt.Replace(urls, "\r\n", "\n"))
	if len(lines) != 1 {
		return nil
	}
	url := lines[0]
	if url == "" || !rt.IsAbsolute(url) && !strings.Contains(url, ":") {
		return nil
	}
	return new(hex.EncodeToString(rt.SHA256([]byte(url))))
}

func hookPushOrigin(h *Host, root string) *string {
	found := boardGit(h, root, []string{"remote", "get-url", "--push", "--all", "origin"})
	if found == nil {
		return nil
	}
	urls := *found
	return hookPushOriginID(urls)
}

func hookPushDestination(prompt string) *string {
	pattern := compileRule("(?i)^(?:/deep +)?(?:please +)?(?:commit +(?:and|&) +)?(?:push(?: +(?:everything|all(?: +changes)?|it|the changes|my changes|completed assets))?|sync +(?:completed assets|everything|all changes))(?: +to +(?:origin/|origin +)?(main|master|trunk)| +to +(?:github|origin))?(?: +now)?[.!]?$")
	found := findRule(pattern, rt.Trim(prompt), 0)
	if found == nil {
		return nil
	}
	hit := *found
	return new(rt.AsciiLower(hit.Groups[1]))
}

func hookPushFromPrompt(h *Host, root, prompt string) *HookRequestedPush {
	found := hookPushDestination(prompt)
	if found == nil {
		return nil
	}
	branch := *found
	if branch == "" {
		found2 := boardGit(h, root, []string{"rev-parse", "--abbrev-ref", "HEAD"})
		if found2 == nil {
			return nil
		}
		raw := *found2
		branch = rt.Trim(raw)
		if branch == "" || branch == "HEAD" {
			return nil
		}
	}
	found3 := hookPushOrigin(h, root)
	if found3 == nil {
		return nil
	}
	origin := *found3
	path, err := realPath(h, root)
	if err != nil {
		return nil
	}
	return new(HookRequestedPush{Root: path, Origin: origin, Branch: branch, PromptHash: hex.EncodeToString(rt.SHA256([]byte(prompt)))})
}

func hookPushSingleRef(code byte, output string) bool {
	if code == 1 {
		return true
	}
	if code != 0 {
		return false
	}
	for _, line := range rt.Lines(output) {
		pos, ok := rt.Find(line, " ")
		if !ok {
			return false
		}
		if !ciIn([]string{"false", "no", "off", "0"}, rt.Trim(line[pos+1:len(line)])) {
			return false
		}
	}
	return true
}

func hookPushConfig(h *Host, root string) bool {
	cmd := sys.NewCommand("git")
	cmd.Args = []string{"-C", root, "config", "--get-regexp", `^(remote\.origin\.mirror|push\.followtags|push\.recursesubmodules)$`}
	result, err := h.Process.Run(cmd)
	if err != nil {
		switch failure := err.(type) {
		case sys.Nonzero:
			result = failure.Output
		case sys.IoError:
			return false
		}
	}
	if !result.Status.Exited() {
		return false
	}
	return hookPushSingleRef(result.Status.Number, result.Stdout)
}

func hookPushArgs(command string) *rt.Tuple3[string, string, string] {
	pattern := compileRule("^ *(?:cd +([a-zA-Z0-9_./:-]+) +&& +git|git(?: +-C +([a-zA-Z0-9_./:-]+))?) +push +origin +(HEAD|[0-9a-fA-F]{7,64}):refs/heads/([a-zA-Z0-9_./-]+) *$")
	found := findRule(pattern, command, 0)
	if found == nil {
		return nil
	}
	hit := *found
	var path string
	if hit.Groups[1] == "" {
		path = hit.Groups[2]
	} else {
		path = hit.Groups[1]
	}
	return new(rt.Tuple3[string, string, string]{A: path, B: hit.Groups[3], C: hit.Groups[4]})
}

// Only read local Git metadata. The proposed shell command is parsed as data.
func hookPushCheckout(h *Host, request HookRequestedPush, cwd, command string) (*string, error) {
	found := hookPushArgs(command)
	if found == nil {
		return nil, nil
	}
	path, source, dest := (*found).A, (*found).B, (*found).C
	var candidate string
	if path == "" {
		candidate = cwd
	} else {
		candidate = nativeJoin(cwd, path)
	}
	root, err := boardReal(h, candidate)
	if err != nil {
		return nil, err
	}
	branch := request.Branch
	ok := dest != branch
	if !ok {
		v, _ := inside(h, root, request.Root)
		ok = !v
	}
	ok2 := ok
	if !ok2 {
		v2, _ := h.Fs.Exists(nativeJoin(root, ".git"))
		ok2 = !v2
	}
	if ok2 || !rt.Equal(hookPushOrigin(h, root), new(request.Origin)) {
		return nil, DbError{Message: "Push must use a checkout of the requested origin and destination refs/heads/" + branch + "."}
	}
	found2 := boardGit(h, root, []string{"rev-parse", "HEAD"})
	if found2 == nil {
		return nil, DbError{Message: "Push requires a committed HEAD."}
	}
	head := *found2
	if source != "HEAD" {
		resolved := rt.Or(boardGit(h, root, []string{"rev-parse", "--verify", source}), "")
		if rt.Trim(resolved) != rt.Trim(head) {
			return nil, DbError{Message: "Push source must resolve to the verified checkout's HEAD."}
		}
	}
	if !hookPushConfig(h, root) {
		return nil, DbError{Message: "Cannot guarantee a single branch push with this Git configuration."}
	}
	return new(root), nil
}

// A malformed session cannot supply authority, even if its requestedPush member parses.
type HookThrashState struct {
	LastEditTarget     string `json:"lastEditTarget"`
	SameFileEditStreak int    `json:"sameFileEditStreak"`
	LastShellCmd       string `json:"lastShellCmd"`
	SameShellStreak    int    `json:"sameShellStreak"`
}

type HookTargetGates struct {
	Roots            []string                `json:"roots"`
	Failure          string                  `json:"failure"`
	DeferredRecovery rt.Map[string, *string] `json:"deferred_recovery,omitempty"`
}

type HookOmpState struct {
	SpecTurnArmed  bool               `json:"specTurnArmed"`
	HasEditedRepo  bool               `json:"hasEditedRepo"`
	SpecInjected   bool               `json:"specInjected"`
	ResumeInjected bool               `json:"resumeInjected"`
	InspectionTurn bool               `json:"inspectionTurn"`
	InlineOnly     bool               `json:"inlineOnly"`
	Thrash         HookThrashState    `json:"thrash"`
	Gates          HookTargetGates    `json:"gates"`
	RequestedPush  *HookRequestedPush `json:"requestedPush"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *HookOmpState) SetDefaults() {
	v.Thrash = HookThrashState{}
	v.Gates = HookTargetGates{}
}

func hookSavedPush(h *Host, payload jsonx.Value) *HookRequestedPush {
	ctx, ok := payload.Get("ompContext")
	if !ok {
		return nil
	}
	v, _ := ctx.Get("promptHash")
	found := v.AsString()
	if found == nil {
		return nil
	}
	hash := *found
	ok4 := boardDisplay(ctx, "toolName", "") != "bash"
	if !ok4 {
		v2, _ := ctx.Get("agent")
		ok4 = boardDisplay(v2, "kind", "") == "sub"
	}
	if ok4 {
		return nil
	}
	sid := hookOmpSid(h, ctx, ctx, payload)
	raw, err := h.Fs.ReadText(hookOmpSessionPath(h, sid))
	if err != nil {
		return nil
	}
	state, err := jsonx.Decode[HookOmpState](raw)
	if err != nil {
		return nil
	}
	if state.RequestedPush == nil {
		return nil
	}
	request := *state.RequestedPush
	if hash != request.PromptHash {
		return nil
	}
	return new(request)
}

func hookRequestedGitPush(h *Host, payload jsonx.Value, cwd, command string) bool {
	found := hookSavedPush(h, payload)
	if found == nil {
		return false
	}
	request := *found
	v, _ := hookPushCheckout(h, request, cwd, command)
	return v != nil
}

func hookPushDirective(request HookRequestedPush, sid string) string {
	branch := request.Branch
	return "Push the requested work to origin/" + branch + " this turn. Review scope and secrets; never stage unrelated files. If other edits remain, use a clean detached worktree under .scratch at the intended commit. Verify the shipping checkout with `dmb start --root <checkout> --session " + sid + " --slug <slug> --spec ...` and `dmb prove --root <checkout> --slug <slug> --id <spec-id>` for each spec. Fetch and check fast-forward separately. Run `git -C <checkout> push origin <full-HEAD-sha>:refs/heads/" + branch + "` alone, then verify with git ls-remote. Never force or use --all."
}
