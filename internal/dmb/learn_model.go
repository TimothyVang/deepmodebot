package dmb

import (
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const learnAskSeconds int = 600

type LearnAsk struct {
	Kind   string
	Model  string
	Effort string
	System string
	Prompt string
	Schema string
}

type LearnReply struct {
	Value  jsonx.Value
	Input  int64
	Output int64
}

// The models only read what they are given: no tools, no saved session, no project rules.
func learnArgs(harness string, ask LearnAsk, schema, answer string) []string {
	name := rt.Split(ask.Model, "/")
	short := name[len(name)-1]
	system := rt.Replace(ask.System, "\n", " ")
	switch harness {
	case "omp":
		return []string{"-p", "--mode", "json", "--no-session", "--no-tools", "--no-extensions", "--no-skills", "--no-rules", "--no-context-files", "--no-title", "--system-prompt=" + system, "--thinking=" + ask.Effort, "--output-schema=" + schema, "--model=" + ask.Model}
	case "claude":
		return []string{"-p", "--model", short, "--tools", "", "--no-session-persistence", "--setting-sources", "", "--strict-mcp-config", "--system-prompt", system, "--effort", ask.Effort, "--output-format", "json", "--json-schema", ask.Schema}
	default:
		return []string{"exec", "--json", "--ephemeral", "--ignore-user-config", "--ignore-rules", "--skip-git-repo-check", "--sandbox", "read-only", "--output-schema", schema, "-o", answer, "-m", short, "-c", "model_reasoning_effort=\"" + ask.Effort + "\"", "-"}
	}
}

func learnHarness(h *Host, model string) (string, string, error) {
	var direct string
	if strings.HasPrefix(model, "anthropic/") {
		direct = "claude"
	} else {
		direct = "codex"
	}
	for _, id := range []string{"omp", direct} {
		path := harnessPath(h, id)
		if !(path == "") {
			return id, path, nil
		}
	}
	return "", "", DbError{Message: "neither omp nor " + direct + " is installed"}
}

func learnChildEnv(h *Host) []string {
	vars := []string{learnChildEnvValue + "=1"}
	for _, pair := range childEnv(h) {
		key := rt.AsciiUpper(rt.Split(pair, "=")[0])
		if key == learnChildEnvValue || ciIn([]string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"}, key) {
			continue
		}
		vars = append(vars, pair)
	}
	return vars
}

func learnWait(h *Host, cmd sys.Command, prompt string, out, errValue string) (sys.Exit, error) {
	opts := sys.SpawnOptions{
		Stdin:        sys.StdinPipe,
		Stdout:       sys.ToFile(out),
		Stderr:       sys.ToFile(errValue),
		OwnGroup:     true,
		ResetSigpipe: true,
		Detached:     false,
	}
	child, err := h.Process.Spawn(cmd, opts)
	if err != nil {
		return sys.Exit{}, err
	}
	defer func() {
		child.Abort()
	}()
	_ = child.WriteAll([]byte(prompt))
	child.CloseStdin()
	started := h.Clock.Now()
	for {
		v, err := child.TryWait()
		if err != nil {
			return sys.Exit{}, err
		}
		if v != nil {
			return *v, nil
		}
		if h.Clock.Now() > started+learnAskSeconds*1000000000 {
			return sys.Exit{}, DbError{Message: "the model took too long"}
		}
		h.Clock.Sleep(time.Duration(200) * time.Millisecond)
	}
}

func learnOmpMessage(message jsonx.Value, reply *LearnReply) {
	usage, _ := message.Get("usage")
	for _, key := range []string{"input", "cacheWrite", "cacheRead"} {
		v, _ := usage.Get(key)
		reply.Input += rt.Or(v.AsInt64(), 0)
	}
	v, _ := usage.Get("output")
	reply.Output += rt.Or(v.AsInt64(), 0)
	if boardDisplay(message, "toolName", "") != "yield" {
		return
	}
	v2, _ := message.Get("details")
	data, _ := v2.Get("data")
	if data.IsObject() {
		reply.Value = data
	}
}

func learnAnswerOf(harness string, raw, answer string) (LearnReply, error) {
	reply := LearnReply{Value: jsonx.Value{}, Input: 0, Output: 0}
	if harness == "codex" {
		v, err := jsonx.Parse(answer)
		if err != nil {
			v = jsonx.Value{}
		}
		reply.Value = v
	}
	for _, line := range rt.Lines(raw) {
		if harness == "omp" && !strings.Contains(line, "\"message_end\"") {
			continue
		}
		row, err := jsonx.Parse(line)
		if err != nil {
			continue
		}
		usage, _ := row.Get("usage")
		if harness == "omp" {
			v, _ := row.Get("message")
			learnOmpMessage(v, &reply)
			continue
		}
		for _, key := range []string{"input_tokens", "cache_creation_input_tokens", "cache_read_input_tokens"} {
			v2, _ := usage.Get(key)
			reply.Input += rt.Or(v2.AsInt64(), 0)
		}
		v2, _ := usage.Get("output_tokens")
		reply.Output += rt.Or(v2.AsInt64(), 0)
		if harness == "claude" {
			if found := row.Lookup("structured_output"); found != nil {
				reply.Value = *found
			}
		}
	}
	if !reply.Value.IsObject() {
		return LearnReply{}, DbError{Message: "the model gave no usable answer"}
	}
	return reply, nil
}

func learnAskOnce(h *Host, ask LearnAsk) (LearnReply, error) {
	harness, exe, err := learnHarness(h, ask.Model)
	if err != nil {
		return LearnReply{}, err
	}
	schema := learnFile(h, "ask.schema.json")
	out := learnFile(h, "ask.out")
	errValue := learnFile(h, "ask.err")
	answer := learnFile(h, "ask.answer")
	_ = h.Fs.Remove(answer)
	if err := learnWrite(h, "ask.schema.json", ask.Schema); err != nil {
		return LearnReply{}, err
	}
	cmd, err := ompCommand(h, exe, learnArgs(harness, ask, schema, answer))
	if err != nil {
		failure := err.(UsageError)
		return LearnReply{}, DbError{Message: failure.Message}
	}
	cmd.Cwd = learnDir(h)
	cmd.Env = new(learnChildEnv(h))
	var text string
	if harness == "codex" {
		text = ask.System + "\n\n" + ask.Prompt
	} else {
		text = ask.Prompt
	}
	status, err := learnWait(h, cmd, text, out, errValue)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			return LearnReply{}, DbError{Message: harness + ": " + gateMapError(failure.Kind)}
		case DbError:
			return LearnReply{}, DbError{Message: harness + ": " + failure.Message}
		default:
			panic("unreachable")
		}
	}
	defer func() {
		for _, path := range []string{out, errValue, answer} {
			_ = h.Fs.Remove(path)
		}
	}()
	var good bool
	if status.Exited() {
		good = status.Number == 0
	} else {
		good = false
	}
	if !good {
		v, _ := h.Fs.Read(errValue)
		said := rt.Lossy(v)
		if rt.Trim(said) == "" {
			v2, _ := h.Fs.Read(out)
			said = rt.Lossy(v2)
		}
		return LearnReply{}, DbError{Message: harness + " " + workExitText(status) + ": " + learnTail(rt.Trim(said), 300)}
	}
	v2, _ := h.Fs.Read(out)
	v4 := rt.Lossy(v2)
	v3, _ := h.Fs.Read(answer)
	v5, err := learnAnswerOf(harness, v4, rt.Lossy(v3))
	if err != nil {
		return LearnReply{}, err
	}
	return v5, nil
}

// Every call is counted, so the daily limit also holds for calls that failed.
func learnAsk(h *Host, db int, ask LearnAsk) (jsonx.Value, error) {
	at := learnNow(h)
	subject := rt.Try(learnAskOnce(h, ask))
	if subject.Err == nil {
		if err := learnLogRun(db, ask, at, subject.Value.Input, subject.Value.Output, ""); err != nil {
			return jsonx.Value{}, err
		}
		return subject.Value.Value, nil
	}
	errorValue := subject.Err.(DbError)
	if err := learnLogRun(db, ask, at, 0, 0, errorValue.Message); err != nil {
		return jsonx.Value{}, err
	}
	return jsonx.Value{}, errorValue
}

func learnLogRun(db int, ask LearnAsk, at string, input, output int64, note string) error {
	v5 := "INSERT INTO runs(kind,model,at,ok,input,output,note) VALUES(?1,?2,?3,?4,?5,?6,?7)"
	v2 := ParamText{ask.Kind}
	v3 := ParamText{ask.Model}
	v4 := ParamText{at}
	var v int64
	if note == "" {
		v = 1
	} else {
		v = 0
	}
	if err := executeBound(db, v5, []Param{v2, v3, v4, ParamInteger{v}, ParamInteger{input}, ParamInteger{output}, ParamText{note}}); err != nil {
		return err
	}
	return nil
}

// Two failures in a row mean a usage limit or a broken tool, so the next try waits an hour.
func learnResting(h *Host, db int) (bool, error) {
	v, err := learnCount(db, "SELECT count(*) FROM (SELECT ok,at FROM runs ORDER BY id DESC LIMIT 2) WHERE ok=0 AND at>=?1", []Param{ParamText{learnAgo(h, 1)}})
	if err != nil {
		return false, err
	}
	return v == 2, nil
}

func learnCallsLeft(h *Host, db, limit int) (bool, error) {
	v, err := learnResting(h, db)
	if err != nil {
		return false, err
	}
	if v {
		return false, nil
	}
	v2, err := learnCount(db, "SELECT count(*) FROM runs WHERE at>=?1", []Param{ParamText{learnAgo(h, 24)}})
	if err != nil {
		return false, err
	}
	return v2 < int64(limit), nil
}
