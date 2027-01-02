package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type ChildRequest struct {
	Harness         string
	Prompt          string
	WorkDir         string
	Model           string
	SystemPrompt    string
	NativeSessionID string
	ExtraArgs       []string
	TimeoutMs       int
	Stream          bool
	Sse             bool
	DB              int
	Thread          string
	RunID           string
}

type ChildResult struct {
	Harness          string
	Sse              bool
	Provider         string
	Model            string
	FinalText        string
	NativeSessionID  string
	ExitCode         int32
	FailureKind      string
	Events           []StreamEvent
	PromptTokens     int64
	CompletionTokens int64
	TotalTokens      int64
	DurationMs       int64
}

func childArgs(h *Host, req ChildRequest) ([]string, error) {
	var args []string
	switch req.Harness {
	case "agy":
		args = []string{"-p", "--output-format", "stream-json", "--dangerously-skip-permissions"}
	case "claude":
		args = []string{"-p", "--output-format", "stream-json", "--verbose", "--permission-mode", "acceptEdits"}
	case "codex":
		args = []string{"exec", "--json", "--sandbox", "workspace-write"}
	case "omp":
		args = []string{"-p", "--mode", "json", "--no-title"}
	default:
		return nil, DbError{Message: "unsupported CLI harness \"" + req.Harness + "\""}
	}
	if !(req.NativeSessionID == "") && (req.Harness == "agy" || req.Harness == "claude") {
		var v string
		if req.Harness == "agy" {
			v = "--conversation"
		} else {
			v = "--resume"
		}
		args = append(args, v)
		args = append(args, req.NativeSessionID)
	}
	if !(req.Model == "") {
		args = append(args, "--model")
		args = append(args, req.Model)
	}
	effort := ""
	tag := "--dmb-routed-effort="
	for _, arg := range req.ExtraArgs {
		if strings.HasPrefix(arg, tag) {
			effort = arg[len(tag):len(arg)]
			break
		}
	}
	for _, arg2 := range reasoningArgs(h, req.Harness, req.ExtraArgs, effort) {
		args = append(args, arg2)
	}
	if req.Harness == "codex" {
		args = append(args, "-")
	}
	return args, nil
}

func childScrub(key string, subscription bool) bool {
	subject := rt.AsciiLower(key)
	switch subject {
	case "dmb_studio_token", "dmb_webhook_secret", "github_token", "gh_token":
		return true
	case "anthropic_api_key", "anthropic_auth_token", "openai_api_key", "codex_api_key", "gemini_api_key", "google_api_key", "claude_code_use_bedrock", "claude_code_use_vertex", "claude_code_use_foundry":
		return subscription
	default:
		return false
	}
}

func childCa(h *Host) string {
	for _, key := range []string{"DMB_CA_BUNDLE", "SSL_CERT_FILE", "NODE_EXTRA_CA_CERTS", ""} {
		var path string
		if key == "" {
			path = nativeJoin(homeDir(h), ".omp/certs/dod-pke-ca-chain.pem")
		} else {
			path = rt.Or(h.Env.Var(key), "")
		}
		if rt.Trim(path) == "" {
			continue
		}
		info, err := h.Fs.Stat(path)
		if err != nil {
			continue
		}
		if info.Kind == sys.KindFile {
			return path
		}
	}
	return ""
}

type ChildConfig struct {
	UseSubscription bool        `json:"use_subscription"`
	CaBundle        string      `json:"ca_bundle"`
	ExtraEnv        jsonx.Value `json:"extra_env"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *ChildConfig) SetDefaults() {
	v.UseSubscription = true
	v.ExtraEnv = jsonx.Value{}
}

func childKey(key string) string {
	if sys.Target() == sys.Windows {
		return rt.AsciiLower(key)
	}
	return key
}

// Only global runtime settings may override the inherited environment.
func childEnv(h *Host) []string {
	raw, err := h.Fs.ReadText(nativeJoin(deepmodebotHome(h), "runtime.json"))
	if err != nil {
		raw = "{}"
	}
	config, err := jsonx.Decode[ChildConfig](raw)
	if err != nil {
		config = ChildConfig{UseSubscription: true, ExtraEnv: jsonx.Value{}}
	}
	var ca string
	if config.CaBundle == "" {
		ca = childCa(h)
	} else {
		ca = config.CaBundle
	}
	var vars []string
	var replaced rt.Set[string]
	if config.ExtraEnv.IsObject() {
		keys := config.ExtraEnv.Keys()
		values := config.ExtraEnv.Items()
		for i := range len(keys) {
			key := keys[i]
			if key == "" || strings.Contains(key, "=") || childScrub(key, config.UseSubscription) {
				continue
			}
			if found := values[i].AsString(); found != nil {
				vars = append(vars, key+"="+*found)
				replaced.Insert(childKey(key))
			}
		}
	}
	if !(ca == "") {
		for _, key := range []string{"SSL_CERT_FILE", "NODE_EXTRA_CA_CERTS"} {
			if replaced.Insert(childKey(key)) {
				vars = append(vars, key+"="+ca)
			}
		}
	}
	for _, entry := range h.Env.Entries() {
		key, err := rt.Text(entry.Key)
		if err != nil {
			continue
		}
		if childScrub(key, config.UseSubscription) || replaced.Has(childKey(key)) {
			continue
		}
		value, err := rt.Text(entry.Value)
		if err != nil {
			continue
		}
		vars = append(vars, key+"="+value)
	}
	return vars
}

func childLine(h *Host, result *ChildResult, raw string, stream bool) {
	line := rt.Trim(raw)
	if line == "" {
		return
	}
	for _, ev := range parseStreamLine(h, result.Harness, line) {
		if result.Sse {
			httpEvent(h, "updates", httpUpdateData(ev))
		} else if stream {
			showUpdate(h, ev)
		}
		if !(ev.SessionID == "") {
			result.NativeSessionID = ev.SessionID
		}
		if ev.TokensIn > 0 {
			result.PromptTokens += ev.TokensIn
		}
		if ev.TokensOut > 0 {
			result.CompletionTokens += ev.TokensOut
		}
		result.Events = append(result.Events, ev)
	}
}

// A pipe read can split a JSON record or even a single UTF-8 scalar.
func childChunk(h *Host, result *ChildResult, pending *[]byte, data []byte, stream bool) {
	start := 0
	for i := range len(data) {
		if data[i] == 10 {
			*pending = append(*pending, data[start:i]...)
			childLine(h, result, rt.Lossy(*pending), stream)
			*pending = (*pending)[:0]
			start = i + 1
		}
	}
	*pending = append(*pending, data[start:len(data)]...)
}

func childFinish(result *ChildResult, stderr string) {
	var parts []string
	for _, ev := range result.Events {
		if ev.Kind == "text" && !(ev.Text == "") {
			parts = append(parts, ev.Text)
		}
	}
	result.TotalTokens = result.PromptTokens + result.CompletionTokens
	result.FinalText = rt.Trim(strings.Join(parts, "\n"))
	if result.FinalText == "" {
		result.FinalText = rt.Trim(stderr)
	}
	if result.ExitCode != 0 && result.FailureKind == "" {
		result.FailureKind = classifyFailure(stderr + "\n" + result.FinalText)
	}
}

func childPollOutput(h *Host, child *sys.Child, chunk, pending *[]byte, result *ChildResult, req ChildRequest, wait int) (bool, error) {
	*chunk = (*chunk)[:0]
	// The stdout reader drains stderr into a sibling buffer. Poll it even on timeout.
	read := rt.Try(child.ReadStdoutWithin(chunk, wait))
	if read.Err == nil && read.Value == 0 {
		childLine(h, result, rt.Lossy(*pending), req.Stream)
		return true, nil
	}
	if read.Err == nil {
		childChunk(h, result, pending, *chunk, req.Stream)
	} else {
		errValue := read.Err.(sys.IoError)
		if errValue.Kind != sys.TimedOut {
			return false, errValue
		}
	}
	return false, nil
}

func childPollBudget(h *Host, req ChildRequest, watches []*sys.Watcher, deadline int, nextCheck *int) (int, error) {
	now := h.Clock.Now()
	if now >= deadline {
		return 0, sys.IoError{Kind: sys.TimedOut, Path: req.Harness}
	}
	if now >= *nextCheck {
		if err := runInterrupted(h, watches, req.RunID); err != nil {
			return 0, err
		}
		if req.DB != 0 {
			v, err := activeRuns(req.DB, req.Thread)
			if err != nil {
				return 0, err
			}
			if !slices.Contains(v, req.RunID) {
				return 0, DbError{Message: "run cancelled"}
			}
		}
		*nextCheck = now + 200000000
	}
	if deadline < *nextCheck {
		return deadline - now, nil
	}
	return *nextCheck - now, nil
}

func childPollErrors(child *sys.Child, chunk, errorsValue *[]byte, wait int) (bool, error) {
	*chunk = (*chunk)[:0]
	n, err := child.ReadStderrWithin(chunk, wait)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.TimedOut {
			return false, nil
		}
		return false, err
	}
	if n == 0 {
		return true, nil
	}
	left := 1048576 - len(*errorsValue)
	var v int
	if n < left {
		v = n
	} else {
		v = left
	}
	*errorsValue = append(*errorsValue, (*chunk)[:v]...)
	return false, nil
}

func childPump(h *Host, child *sys.Child, req ChildRequest, prompt string, deadline int, result *ChildResult, errorsValue *[]byte, watches []*sys.Watcher) error {
	// A harness may reject its arguments and close stdin before consuming the prompt.
	if result2 := rt.TryUnit(child.WriteAll([]byte(prompt))); result2.Err != nil {
		errValue := result2.Err.(sys.IoError)
		if errValue.Kind != sys.BrokenPipe {
			return errValue
		}
	}
	child.CloseStdin()
	pending := []byte(nil)
	chunk := []byte(nil)
	nextCheck := 0
	stdoutDone := false
	stderrDone := false
	for {
		wait, err := childPollBudget(h, req, watches, deadline, &nextCheck)
		if err != nil {
			return err
		}
		if stdoutDone && stderrDone {
			v, err := child.WaitWithin(wait)
			if err != nil {
				return err
			}
			if v != nil {
				return nil
			}
			continue
		}
		if !stdoutDone {
			v2, err := childPollOutput(h, child, &chunk, &pending, result, req, wait)
			if err != nil {
				return err
			}
			stdoutDone = v2
		}
		if !stderrDone {
			var v3 int
			if stdoutDone {
				v3 = wait
			} else {
				v3 = 0
			}
			v4, err := childPollErrors(child, &chunk, errorsValue, v3)
			if err != nil {
				return err
			}
			stderrDone = v4
		}
	}
}

func childExecute(h *Host, cmd sys.Command, req ChildRequest, prompt string, deadline int, result *ChildResult, errorsValue *[]byte, watches []*sys.Watcher) error {
	options := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		return err
	}
	if err := childPump(h, child, req, prompt, deadline, result, errorsValue, watches); err != nil {
		switch failure := err.(type) {
		case DbError:
			child.Abort()
			return DbError{Message: failure.Message}
		case sys.IoError:
			child.Abort()
			return sys.IoError{Kind: failure.Kind, Path: failure.Path}
		default:
			panic("unreachable")
		}
	}
	v, err := child.CloseExit()
	if err != nil {
		return err
	}
	if v.Exited() {
		result.ExitCode = int32(v.Number)
	} else {
		result.ExitCode = 1
	}
	return nil
}

func runChild(h *Host, req ChildRequest) (ChildResult, error) {
	{
		h := h.Clone()
		h.Signals = sys.LiveSignals()
		var watches []*sys.Watcher
		defer func() {
			rt.Each(watches, func(watch *sys.Watcher) { studioSignalClose(h, watch) })
		}()
		v, err := runWatchedChild(h, req, watches)
		if err != nil {
			return ChildResult{}, err
		}
		return v, nil
	}
}

func runWatchedChild(h *Host, req ChildRequest, watches []*sys.Watcher) (ChildResult, error) {
	args, err := childArgs(h, req)
	if err != nil {
		return ChildResult{}, err
	}
	path := harnessPath(h, req.Harness)
	if path == "" {
		return ChildResult{}, DbError{Message: "start " + req.Harness + ": executable not found"}
	}
	cmd := sys.NewCommand(path)
	cmd.Args = args
	cmd.Cwd = req.WorkDir
	cmd.Env = new(childEnv(h))
	var ms int
	if req.TimeoutMs == 0 || req.TimeoutMs > 1200000 {
		ms = 1200000
	} else {
		ms = req.TimeoutMs
	}
	cmd.TimeoutNs = ms * 1000000
	var prompt string
	if req.SystemPrompt == "" {
		prompt = req.Prompt
	} else {
		prompt = req.SystemPrompt + "\n\n" + req.Prompt
	}
	start := h.Clock.Now()
	result := ChildResult{Harness: req.Harness, Model: req.Model, Sse: req.Sse}
	errorsValue := []byte(nil)
	if err := childExecute(h, cmd, req, prompt, start+cmd.TimeoutNs, &result, &errorsValue, watches); err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.TimedOut {
			result.ExitCode = 124
			result.FailureKind = "timeout"
		} else {
			if _, ok := err.(sys.IoError); ok {
				return ChildResult{}, DbError{Message: "start " + req.Harness + ": child process I/O failed"}
			}
			return ChildResult{}, err
		}
	}
	result.DurationMs = int64((h.Clock.Now() - start) / 1000000)
	childFinish(&result, rt.Lossy(errorsValue))
	return result, nil
}
