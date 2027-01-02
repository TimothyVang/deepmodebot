package dmb

import (
	"encoding/hex"
	"slices"
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type InvestigationAttempt struct {
	Stalls      int    `json:"stalls"`
	Observation string `json:"observation"`
	Hypothesis  string `json:"hypothesis"`
	Alternative bool   `json:"alternative"`
	Target      string `json:"target"`
}

type Investigation struct {
	Objective        string                               `json:"objective"`
	LastPrompt       string                               `json:"last_prompt"`
	ReportedAccounts []string                             `json:"reported_accounts"`
	AmbiguousAccount bool                                 `json:"ambiguous_account"`
	UserVisible      bool                                 `json:"user_visible"`
	ExpectedAccount  string                               `json:"expected_account"`
	ConfirmedAccount bool                                 `json:"confirmed_account"`
	Capabilities     bool                                 `json:"capabilities"`
	Contradiction    bool                                 `json:"contradiction"`
	Integration      bool                                 `json:"integration"`
	OutcomeRequired  bool                                 `json:"outcome_required"`
	Nudged           bool                                 `json:"nudged"`
	Revision         int                                  `json:"revision"`
	Attempts         rt.Map[string, InvestigationAttempt] `json:"attempts"`
	Questions        rt.Map[string, int]                  `json:"questions"`
	Results          []string                             `json:"results"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *Investigation) SetDefaults() {
	v.Revision = 1
}

type InvestigationCall struct {
	Mark   string
	Root   string
	Sid    string
	Mode   string
	Event  jsonx.Value
	Tool   string
	Input  jsonx.Value
	Prompt string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *InvestigationCall) SetDefaults() {
	v.Input = jsonx.Value{}
}

type InvestigationReply struct {
	Active bool
	Reason string
	Note   string
}

type InvestigationFiles struct {
	State string
	Key   string
}

type InvestigationStrategy struct {
	Key       string
	Target    string
	Browser   bool
	Discovery bool
}

func investigationHas(text string, needles []string) bool {
	for _, needle := range needles {
		if strings.Contains(text, needle) {
			return true
		}
	}
	return false
}

func investigationPrint(key, text string) string {
	full := hex.EncodeToString(rt.HMAC([]byte(key), []byte(text)))
	return full[:24]
}

func investigationMailByte(b byte) bool {
	return b == 46 || b == 43 || b == 45 || b == 95 || b == 64
}

func investigationAccount(key, text string) string {
	start := 0
	for i := range len(text) + 1 {
		keep := i < len(text) && (rt.IsASCIIAlnum(text[i]) || investigationMailByte(text[i]))
		if keep {
			continue
		}
		if start == i {
			start = i + 1
			continue
		}
		part := text[start:i]
		start = i + 1
		at, ok := rt.Find(part, "@")
		if !ok {
			continue
		}
		if at == 0 || !strings.Contains(part[at+1:len(part)], ".") {
			continue
		}
		for strings.HasSuffix(part, ".") {
			part = part[:len(part)-1]
		}
		return investigationPrint(key, part)
	}
	return ""
}

func investigationObserved(key, output string) string {
	found := output
	if strings.HasPrefix(output, "{") {
		v, err := jsonx.Parse(output)
		if err != nil {
			return ""
		}
		found = boardDisplay(v, "account", "")
	} else {
		v, v2 := rt.Find(output, "signed in as ")
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			v3, _ := rt.At(rt.Fields(output[result.Value+13:len(output)]), 0)
			found = v3
		}
	}
	found = rt.Trim(found)
	if found == "" || len(rt.Fields(found)) != 1 || investigationHas(found, []string{"[", "]", "<", ">", ":"}) {
		return ""
	}
	return investigationAccount(key, found)
}

func investigationFirst(args jsonx.Value, keys []string) string {
	for _, key := range keys {
		value := boardDisplay(args, key, "")
		if !(value == "") {
			return value
		}
	}
	return ""
}

func investigationQuestion(secret, text string) string {
	if investigationHas(text, []string{"sign in", "signed in", "log in", "login", "logged in", "authenticate"}) {
		return "authentication"
	}
	if investigationHas(text, []string{"which account", "what account", "which mailbox", "email address"}) {
		return "identity"
	}
	if investigationHas(text, []string{"which tab", "open the tab", "open the browser", "what browser", "which browser"}) {
		return "visibility"
	}
	return investigationPrint(secret, strings.Join(rt.Fields(text), " "))
}

func investigationStrategy(secret, tool string, args jsonx.Value) InvestigationStrategy {
	name := rt.Lower(tool)
	command := investigationFirst(args, []string{"command", "CommandLine", "code", "cmd"})
	lower := rt.Lower(command)
	browser := strings.Contains(name, "browser") || investigationHas(lower, []string{"browser.", "browser ", "playwright ", "chrome-devtools"})
	discovery := investigationHas(name, []string{"list_tabs", "list_pages", "targets", "capabilities", "list_tools", "list_resources"}) || investigationHas(lower, []string{"browser.targets", "browser.tabs", "list-tabs", "list_tabs", "list-pages", "list-targets", "list tools"})
	words := rt.Fields(command)
	path := investigationFirst(args, []string{"path", "file_path", "AbsolutePath", "target", "url"})
	if path == "" {
		end := len(words)
		for i := 1; i < end; i++ {
			if strings.HasPrefix(words[i], "-") {
				continue
			}
			path = rt.Replace(rt.Replace(words[i], "\"", ""), "'", "")
			break
		}
	}
	v, ok := strings.CutPrefix(path, "./")
	if !ok {
		v = path
	}
	path = v
	var target string
	if path == "" {
		target = ""
	} else {
		target = investigationPrint(secret, path)
	}
	if ciIn([]string{"ask", "askuserquestion", "request_user_input", "ask_user"}, name) {
		return InvestigationStrategy{
			Key:       "ask:" + investigationQuestion(secret, rt.Lower(args.Encode())),
			Target:    target,
			Browser:   browser,
			Discovery: discovery,
		}
	}
	if browser && discovery {
		app := rt.Lower(boardDisplay(args, "app", "")) + " " + lower
		var kind string
		if investigationHas(app, []string{"tern", "auto"}) {
			kind = "tern"
		} else if strings.Contains(app, "cdp") {
			kind = "cdp"
		} else {
			kind = "relay"
		}
		return InvestigationStrategy{Key: "browser:" + kind, Target: target, Browser: browser, Discovery: discovery}
	}
	ok3 := ciIn([]string{"read", "read_file", "view_file"}, name)
	if !ok3 {
		v3 := []string{"cat", "type", "Get-Content"}
		v2, _ := rt.At(words, 0)
		ok3 = ciIn(v3, v2)
	}
	reads := ok3
	var detail string
	if reads {
		detail = "read:" + path
	} else if !(len(words) == 0) {
		detail = strings.Join(words, " ")
	} else {
		var v4 string
		if path == "" {
			v4 = args.Encode()
		} else {
			v4 = path
		}
		detail = name + ":" + v4
	}
	return InvestigationStrategy{Key: investigationPrint(secret, detail), Target: target, Browser: browser, Discovery: discovery}
}

func investigationFailed(event jsonx.Value) bool {
	if boardDisplay(event, "hook_event_name", "") == "PostToolUseFailure" {
		return true
	}
	v, _ := event.Get("tool_response")
	v2, _ := event.Get("details")
	v3, _ := event.Get("toolResult")
	for _, part := range []jsonx.Value{event, v, v2, v3} {
		if mcpBool(part, "isError") || mcpBool(part, "is_error") {
			return true
		}
		v4, _ := part.Get("success")
		if rt.Equal(v4.AsBool(), new(false)) {
			return true
		}
		errorValue, _ := part.Get("error")
		if !errorValue.IsNull() && !rt.Equal(errorValue.AsBool(), new(false)) && !rt.Equal(errorValue.AsString(), new("")) {
			return true
		}
		for _, key := range []string{"exitCode", "exit_code"} {
			v5, _ := part.Get(key)
			if rt.Or(v5.AsInt64(), 0) != 0 {
				return true
			}
		}
	}
	return false
}

func investigationOutput(event jsonx.Value) string {
	for _, key := range []string{"tool_response", "content", "output", "toolResult"} {
		value, ok := event.Get(key)
		if !ok {
			continue
		}
		if found := value.AsString(); found != nil {
			return rt.Lower(rt.Trim(*found))
		}
		var parts []string
		for _, item := range rulesRows(event, key) {
			if boardDisplay(item, "type", "") == "text" {
				parts = append(parts, boardDisplay(item, "text", ""))
			}
		}
		if len(parts) == 0 {
			return rt.Lower(value.Encode())
		}
		return rt.Lower(rt.Trim(strings.Join(parts, "\n")))
	}
	return ""
}

func investigationConflict(state Investigation) string {
	if state.AmbiguousAccount {
		return "Conflicting account reports. Keep both; treat neither as the intended one until the user says 'use account <address>'. "
	}
	if state.Contradiction {
		return "Tool visibility conflicts with the reported view or account. Trust the user's observation; do not infer absence. "
	}
	return ""
}

func investigationExplored(state Investigation) bool {
	if !state.Capabilities {
		return false
	}
	for _, item := range rt.Pairs(state.Attempts) {
		if item.B.Alternative {
			return true
		}
	}
	return false
}

func investigationAccounts(state *Investigation, secret, text string) {
	for _, label := range []string{"account ", "mailbox ", "inbox for ", "signed in as "} {
		at := 0
		for {
			v, v2 := rt.Find(text[at:len(text)], label)
			result := rt.TryOK(v, v2, rt.NotFound{})
			if result.Err != nil {
				break
			}
			begin := at + result.Value
			at = begin + len(label)
			v3, _ := rt.At(rt.Fields(text[at:len(text)]), 0)
			account := investigationAccount(secret, v3)
			if account == "" {
				continue
			}
			if !slices.Contains(state.ReportedAccounts, account) {
				state.ReportedAccounts = append(state.ReportedAccounts, account)
			}
			if state.ExpectedAccount != account {
				state.AmbiguousAccount = !(state.ExpectedAccount == "")
				state.ConfirmedAccount = false
				state.ExpectedAccount = account
			}
			before := rt.Fields(text[:begin])
			if !(len(before) == 0) && before[len(before)-1] == "use" {
				state.AmbiguousAccount = false
			}
		}
	}
}

func investigationWanted(text string) bool {
	return investigationHas(text, []string{"mailbox", "inbox", "signed-in tab", "signed in tab", "browser session", "signed in as "})
}

func investigationPrompt(state *Investigation, secret, text string) {
	seen := investigationPrint(secret, text)
	if text == "" || state.LastPrompt == seen {
		return
	}
	state.LastPrompt = seen
	if state.Objective == "" {
		state.Objective = seen
	}
	state.Revision++
	state.UserVisible = state.UserVisible || investigationHas(text, []string{"i see ", "i can see", "it's open", "it is open", "signed in", "logged in"})
	investigationAccounts(state, secret, text)
	if !investigationWanted(text) {
		return
	}
	state.Integration = true
	if investigationHas(text, []string{"draft ", "forward ", "retrieve ", "extract ", "deliver ", "create ", "send "}) {
		state.OutcomeRequired = true
		state.Nudged = false
	}
}

func investigationBefore(state *Investigation, key string) string {
	if !strings.HasPrefix(key, "ask:") {
		return ""
	}
	v, _ := state.Questions.Get(key)
	if v == state.Revision {
		return "Already asked, and nothing has changed since. Use the user's earlier answer and keep working."
	}
	if state.Integration && state.OutcomeRequired && !investigationExplored(*state) && ciIn([]string{"ask:identity", "ask:visibility", "ask:authentication"}, key) {
		return "Before asking, check the available capabilities and try another authorized interface. Never request credentials or bypass consent."
	}
	state.Questions.Insert(key, state.Revision)
	return ""
}

func investigationReplay(state *Investigation, secret string, event jsonx.Value) bool {
	id := investigationFirst(event, []string{"toolCallId", "tool_use_id", "tool_call_id"})
	if id == "" {
		v, _ := event.Get("toolCall")
		id = boardDisplay(v, "id", "")
	}
	if id == "" {
		return false
	}
	mark := investigationPrint(secret, id)
	if slices.Contains(state.Results, mark) {
		return true
	}
	state.Results = append(state.Results, mark)
	if len(state.Results) > 64 {
		state.Results = slices.Clone(state.Results[(len(state.Results) - 64):len(state.Results)])
	}
	return false
}

func investigationClassify(state *Investigation, secret string, plan InvestigationStrategy, errorValue bool, output string) string {
	if errorValue {
		return "execution_failure"
	}
	if plan.Discovery && ciIn([]string{"[]", "null", "{}", "no targets", "no tabs"}, output) {
		return "interface_cannot_see_target"
	}
	if !plan.Browser {
		return ""
	}
	if investigationHas(output, []string{"login required", "sign in to", "not signed in", "logged out"}) {
		state.ConfirmedAccount = false
		return "authentication_required"
	}
	observed := investigationObserved(secret, output)
	if state.ExpectedAccount == "" || observed == "" {
		return ""
	}
	state.ConfirmedAccount = observed == state.ExpectedAccount
	state.Contradiction = !state.ConfirmedAccount
	if state.ConfirmedAccount {
		return ""
	}
	return "wrong_account"
}

func investigationAlternative(state *Investigation, plan InvestigationStrategy) {
	if plan.Discovery {
		state.Capabilities = true
	}
	var keys []string
	for _, item := range rt.Pairs(state.Attempts) {
		var same bool
		if plan.Browser {
			same = plan.Discovery && strings.HasPrefix(item.A, "browser:")
		} else {
			same = !(plan.Target == "") && plan.Target == item.B.Target
		}
		if item.A != plan.Key && same {
			keys = append(keys, item.A)
		}
	}
	for _, key := range keys {
		attempt, ok := state.Attempts.Get(key)
		if !ok {
			continue
		}
		attempt.Alternative = true
		state.Attempts.Insert(key, attempt)
	}
}

func investigationRelated(state Investigation, plan InvestigationStrategy) bool {
	if state.Attempts.Has(plan.Key) {
		return true
	}
	if plan.Target == "" {
		return false
	}
	for _, item := range rt.Pairs(state.Attempts) {
		if item.B.Target == plan.Target {
			return true
		}
	}
	return false
}

func investigationResult(state *Investigation, secret string, plan InvestigationStrategy, event jsonx.Value) string {
	if investigationReplay(state, secret, event) || strings.HasPrefix(plan.Key, "ask:") {
		return ""
	}
	errorValue := investigationFailed(event)
	output := investigationOutput(event)
	if !errorValue && (output == "" || !plan.Browser && !plan.Discovery && !investigationRelated(*state, plan)) {
		return ""
	}
	kind := investigationClassify(state, secret, plan, errorValue, output)
	if plan.Browser {
		state.Integration = true
		state.Contradiction = state.Contradiction || state.UserVisible && !(kind == "")
	}
	if kind == "" {
		investigationAlternative(state, plan)
	}
	return investigationRecord(state, plan, kind, investigationPrint(secret, output))
}

func investigationRecord(state *Investigation, plan InvestigationStrategy, kind, seen string) string {
	attempt, ok := state.Attempts.Get(plan.Key)
	if !ok {
		attempt = InvestigationAttempt{}
	}
	attempt.Target = plan.Target
	repeated := kind == "" && plan.Discovery && attempt.Observation == seen && (attempt.Hypothesis == "" || attempt.Hypothesis == "unchanged_readback")
	note := ""
	if repeated || !(kind == "") {
		if repeated {
			attempt.Hypothesis = "unchanged_readback"
		} else {
			attempt.Hypothesis = kind
		}
		attempt.Stalls++
		if attempt.Stalls == 2 && !attempt.Alternative {
			note = "This approach has now stalled twice. " + investigationConflict(*state) + "Try a different authorized interface or tool instead of repeating it."
		}
		if attempt.Stalls >= 2 && plan.Browser {
			state.OutcomeRequired = true
		}
	} else if attempt.Observation != seen || !(attempt.Hypothesis == "") {
		attempt.Stalls = 0
		attempt.Hypothesis = ""
		state.Revision++
	}
	attempt.Observation = seen
	state.Attempts.Insert(plan.Key, attempt)
	return note
}

func investigationVerified(h *Host, state Investigation, root string, sid, spec string) bool {
	if state.AmbiguousAccount || !(state.ExpectedAccount == "") && !state.ConfirmedAccount {
		return false
	}
	found := boardResolve(h, root, nil, new(sid))
	if found == nil {
		return false
	}
	slug := *found
	board, err := boardEvaluate(h, root, slug, false)
	if err != nil {
		return false
	}
	if board.SessionID != sid || !board.Passed || board.Paused {
		return false
	}
	for _, row := range board.Specs {
		if row.ID == spec && row.ProofKind == "test" {
			return true
		}
	}
	return false
}

func investigationStop(h *Host, state *Investigation, root, sid string) string {
	if !state.OutcomeRequired {
		stalled := false
		for _, item := range rt.Pairs(state.Attempts) {
			stalled = stalled || item.B.Stalls > 0
		}
		if !stalled {
			*state = Investigation{Revision: 1}
		}
		return ""
	}
	spec := "I" + state.Objective[:12]
	if investigationVerified(h, *state, root, sid, spec) {
		*state = Investigation{Revision: 1}
		return ""
	}
	if state.Nudged {
		return ""
	}
	state.Nudged = true
	var next string
	if investigationExplored(*state) {
		next = ""
	} else {
		next = "Inspect capabilities and try an authorized alternative. "
	}
	return investigationConflict(*state) + next + "The requested result has not been verified yet. Keep working: bind test: spec " + spec + " to session " + sid + " and run dmb prove against the result itself, not just access or file existence. Never claim success without it."
}

func investigationFiles(call InvestigationCall) *InvestigationFiles {
	if call.Sid == "" || call.Sid == "omp-default" || call.Mark == "" {
		return nil
	}
	dir, err := rt.ParentPathIn(rt.HostFlavor(), call.Mark)
	if err != nil {
		return nil
	}
	id := hex.EncodeToString(rt.SHA256([]byte(call.Root + "\x00" + call.Sid)))
	stem := "investigation-" + id[:24]
	return new(InvestigationFiles{
		State: nativeJoin(nativeJoin(dir, "investigations"), stem+".json"),
		Key:   nativeJoin(nativeJoin(dir, "investigation-keys"), stem+".key"),
	})
}

func investigationLock(h *Host, path string) **sys.File {
	fd, err := h.Fs.Open(path+".lock", sys.OpenReadWriteCreateNoFollow)
	if err != nil {
		return nil
	}
	for range 40 {
		if rt.TryUnit(h.Fs.Lock(fd, sys.TryLockExclusive)).Err == nil {
			return new(fd)
		}
		h.Clock.Sleep(time.Duration(50) * time.Millisecond)
	}
	_ = h.Fs.Close(fd)
	return nil
}

func investigationSecret(h *Host, path string, create bool) *string {
	if !create {
		text, err := h.Fs.ReadText(path)
		if err != nil {
			return nil
		}
		if len(text) == 64 {
			return new(text)
		}
		return nil
	}
	parent, err := rt.ParentPathIn(rt.HostFlavor(), path)
	if err != nil {
		return nil
	}
	if err := h.Fs.MakeDirAll(parent); err != nil {
		return nil
	}
	v, err := h.Random.Bytes(32)
	if err != nil {
		return nil
	}
	secret := hex.EncodeToString(rt.SHA256(v))
	if err := boardReplace(h, path, secret, 384); err != nil {
		return nil
	}
	return new(secret)
}

func investigation(h *Host, call InvestigationCall) InvestigationReply {
	found := investigationFiles(call)
	if found == nil {
		return InvestigationReply{}
	}
	files := *found
	text := rt.Lower(rt.Trim(call.Prompt))
	exists := fileExists(h, files.State)
	if !exists && (call.Mode != "prompt" || !investigationWanted(text)) {
		return InvestigationReply{}
	}
	parent, err := rt.ParentPathIn(rt.HostFlavor(), files.State)
	if err != nil {
		return InvestigationReply{}
	}
	if err := h.Fs.MakeDirAll(parent); err != nil {
		return InvestigationReply{}
	}
	found2 := investigationLock(h, files.State)
	if found2 == nil {
		return InvestigationReply{}
	}
	fd := *found2
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	raw, _ := h.Fs.ReadText(files.State)
	state, err := jsonx.Decode[Investigation](raw)
	if err != nil {
		state = Investigation{Revision: 1}
	}
	if !exists {
		for _, path := range []string{files.State, files.Key} {
			v, err := rt.ParentPathIn(rt.HostFlavor(), path)
			if err != nil {
				continue
			}
			hookPruneOldFiles(h, v, 86400)
		}
	}
	found3 := investigationSecret(h, files.Key, state.Objective == "")
	if found3 == nil {
		return InvestigationReply{}
	}
	secret := *found3
	reply := InvestigationReply{}
	switch call.Mode {
	case "prompt":
		if text == "/deep cancel investigation" {
			state = Investigation{Revision: 1}
		} else {
			investigationPrompt(&state, secret, text)
		}
	case "before":
		reply.Reason = investigationBefore(&state, investigationStrategy(secret, call.Tool, call.Input).Key)
	case "after":
		reply.Note = investigationResult(&state, secret, investigationStrategy(secret, call.Tool, call.Input), call.Event)
	default:
		reply.Reason = investigationStop(h, &state, call.Root, call.Sid)
	}
	if state.Objective == "" {
		_ = h.Fs.Remove(files.State)
		_ = h.Fs.Remove(files.Key)
		return reply
	}
	if err := boardReplace(h, files.State, jsonx.Encode(state), 384); err != nil {
		return reply
	}
	reply.Active = true
	return reply
}
