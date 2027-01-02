package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func ompControl(value string) bool {
	for c := range rt.Chars(value) {
		if c == 0 || c == 13 || c == 10 {
			return true
		}
	}
	return false
}

func ompCheckName(name, label string, model bool) error {
	if strings.HasPrefix(name, "-") {
		return UsageError{Message: label + ": must not start with `-`."}
	}
	for i := range len(name) {
		c := name[i]
		if rt.IsASCIIAlnum(c) || c == 95 || c == 45 || c == 46 || c == 58 || c == 47 {
			continue
		}
		if model && (c == 64 || c == 43) {
			continue
		}
		return UsageError{Message: label + ": contains disallowed shell or control characters."}
	}
	return nil
}

func ompModel(args jsonx.Value) (string, error) {
	v, _ := args.Get("model")
	if v.IsNull() {
		return "", nil
	}
	label := "Invalid `model` " + orderedJSON(v)
	found := v.AsString()
	if found == nil {
		return "", UsageError{Message: label + ": must be a string."}
	}
	raw := *found
	if ompControl(raw) {
		return "", UsageError{Message: "Invalid `model`: control characters are not allowed."}
	}
	model := rt.Trim(raw)
	if err := ompCheckName(model, label, true); err != nil {
		return "", err
	}
	return model, nil
}

func ompThinking(args jsonx.Value) (string, error) {
	v, _ := args.Get("thinking")
	if v.IsNull() {
		return "", nil
	}
	raw := rt.Or(v.AsString(), "")
	value := rt.Trim(raw)
	if ompControl(raw) || !slices.Contains(ompValidThinking, value) {
		return "", UsageError{Message: "Invalid `thinking` " + orderedJSON(v) + "."}
	}
	return value, nil
}

func ompToolArgs(cli *[]string, v jsonx.Value) error {
	if v.IsNull() {
		return nil
	}
	if !v.IsList() {
		return UsageError{Message: "Invalid `tools` " + orderedJSON(v) + ": must be an array of tool names."}
	}
	items := v.Items()
	var names []string
	for i := range len(items) {
		found := items[i].AsString()
		if found == nil {
			return UsageError{Message: "Invalid `tools`: every entry must be a string."}
		}
		raw := *found
		if ompControl(raw) {
			return UsageError{Message: "Invalid `tools`: control characters are not allowed."}
		}
		name := rt.Trim(raw)
		if name == "" {
			return UsageError{Message: "Invalid `tools`: tool names must not be empty."}
		}
		if err := ompCheckName(name, "Invalid `tools` entry "+jsonx.Encode(name), false); err != nil {
			return err
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		*cli = append(*cli, "--no-tools")
	} else {
		*cli = append(*cli, "--tools")
		*cli = append(*cli, strings.Join(names, ","))
	}
	return nil
}

type OmpCall struct {
	CLI     []string
	Prompt  string
	Cwd     string
	Agent   string
	Timeout float64
}

func ompRoleOptions(args jsonx.Value, model, thinking *string) error {
	v, _ := args.Get("role")
	role := rt.Or(v.AsString(), "")
	if !v.IsNull() && !slices.Contains(ompValidRoles, role) {
		return UsageError{Message: "Invalid `role` " + orderedJSON(v) + "."}
	}
	v2, err := ompThinking(args)
	if err != nil {
		return err
	}
	*thinking = v2
	v3, err := ompModel(args)
	if err != nil {
		return err
	}
	*model = v3
	if *model == "" && (role == "smol" || role == "slow" || role == "plan") {
		*model = "@" + role
	}
	return nil
}

func ompCall(args jsonx.Value, task bool) (OmpCall, error) {
	cli := []string{"-p", "--mode", "json", "--no-session"}
	cwd := streamString(args, []string{"cwd"})
	agent := ""
	prompt := streamString(args, []string{"prompt"})
	model := ""
	thinking := ""
	timeout := ompDefaultTimeoutSeconds
	if task {
		agent = rt.Trim(streamString(args, []string{"agent"}))
		found := ompPreset(agent)
		if found == nil {
			return OmpCall{}, UsageError{Message: "Unsupported agent " + jsonx.Encode(agent) + "."}
		}
		preset := *found
		prompt = rt.Trim(streamString(args, []string{"task"}))
		cwd = rt.Trim(cwd)
		if prompt == "" || cwd == "" {
			return OmpCall{}, UsageError{Message: "`task` and `cwd` are required."}
		}
		v, _ := args.Get("timeoutSeconds")
		v2, err := parseTimeoutSeconds(new(v))
		if err != nil {
			return OmpCall{}, err
		}
		timeout = v2
		v3, err := ompModel(args)
		if err != nil {
			return OmpCall{}, err
		}
		model = v3
		v4, err := ompThinking(args)
		if err != nil {
			return OmpCall{}, err
		}
		thinking = v4
		cli = append(cli, "--append-system-prompt")
		cli = append(cli, preset.Prompt)
		if preset.Tools != nil {
			cli = append(cli, "--tools")
			cli = append(cli, strings.Join(*preset.Tools, ","))
		}
		if model == "" {
			model = rt.Or(preset.Model, "")
		}
		if thinking == "" {
			thinking = rt.Or(preset.Thinking, "")
		}
		context := rt.Trim(streamString(args, []string{"context"}))
		if !(context == "") {
			prompt = "# Context\n" + context + "\n\n# Task\n" + prompt
		}
	} else {
		if rt.Trim(prompt) == "" {
			return OmpCall{}, UsageError{Message: "`prompt` is required."}
		}
		if rt.Trim(cwd) == "" {
			return OmpCall{}, UsageError{Message: "`cwd` is required."}
		}
		v, _ := args.Get("timeoutSeconds")
		v2, err := parseTimeoutSeconds(new(v))
		if err != nil {
			return OmpCall{}, err
		}
		timeout = v2
		if err := ompRoleOptions(args, &model, &thinking); err != nil {
			return OmpCall{}, err
		}
	}
	if !(model == "") {
		cli = append(cli, "--model")
		cli = append(cli, model)
	}
	if !(thinking == "") {
		cli = append(cli, "--thinking")
		cli = append(cli, thinking)
	}
	if !task {
		v3, _ := args.Get("tools")
		if err := ompToolArgs(&cli, v3); err != nil {
			return OmpCall{}, err
		}
		if mcpBool(args, "noSkills") {
			cli = append(cli, "--no-skills")
		}
	}
	return OmpCall{CLI: cli, Prompt: prompt, Cwd: cwd, Agent: agent, Timeout: timeout}, nil
}

func ompText(body string, errorValue bool) string {
	return `{"content":[{"text":` + jsonx.Encode(body) + `,"type":"text"}],"isError":` + strconv.FormatBool(errorValue) + "}"
}

func ompSummaryField(fields *[]string, key, value string) {
	if !(value == "") {
		*fields = append(*fields, "\""+key+"\":"+jsonx.Encode(value))
	}
}

func ompRunTool(h *Host, args jsonx.Value, task bool) string {
	call, err := ompCall(args, task)
	if err != nil {
		failure := err.(UsageError)
		return ompText(failure.Message, true)
	}
	allow := rt.AsciiLower(rt.Trim(rt.Or(h.Env.Var("DMB_MCP_ALLOW_API_KEYS"), "")))
	v, _ := args.Get("useSubscription")
	optedOut := rt.Equal(v.AsBool(), new(false))
	subscription := !(optedOut && (allow == "1" || allow == "true"))
	r := executeOmp(h, call.CLI, ompResolvePath(h, call.Cwd), subscription, call.Prompt, call.Timeout)
	var fields []string
	ompSummaryField(&fields, "agent", call.Agent)
	ompSummaryField(&fields, "errorMessage", rt.Or(r.ErrorMessage, ""))
	fields = append(fields, "\"exitCode\":"+strconv.Itoa(int(r.ExitCode)))
	if task {
		fields = append(fields, "\"findings\":"+jsonx.Encode(r.Response))
	}
	ompSummaryField(&fields, "model", rt.Or(r.Model, ""))
	if !task {
		ompSummaryField(&fields, "provider", rt.Or(r.Provider, ""))
		fields = append(fields, "\"response\":"+jsonx.Encode(r.Response))
	}
	if !r.OK {
		ompSummaryField(&fields, "stderr", r.Stderr)
	}
	if !task {
		ompSummaryField(&fields, "stopReason", rt.Or(r.StopReason, ""))
	}
	if r.TimedOut {
		fields = append(fields, "\"timedOut\":true")
	}
	return ompText(prettyJSON("{"+strings.Join(fields, ",")+"}"), !r.OK)
}
