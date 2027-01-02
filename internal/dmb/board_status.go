package dmb

import (
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const specUsage string = "Usage: dmb spec <subcommand> --root <repo> [--slug <board> | --session <id>] [options]\n\nSubcommands:\n  init          --slug <s> --title <t> [--size S|M|L|XL] [--max-rounds <n>] [--session <id>]\n                [--spec <json> ... | --specs-json <file> | --stdin] [--confirm-reset]\n  add-spec      --spec <json>\n  update        --id <S1> [--score <0-100>] [--gap <text>] [--next <text>] [--artifact <path>]\n  verify        --id <S1> [--timeout <seconds, default 1800>] [--artifact <path>]\n                [--critic-verdict <v>] [--critic-notes <text>]\n  reverify-all  [--stale-only] [--timeout <seconds, default 1800>] [--jobs <1..32>] [--execution-plan <file>]\n                (dmb spec reverify-all --help for details)\n  block         --id <S1> --evidence <text> [--unblock]\n  status        [--allow-blocked] [--json]\n  verdict       [--allow-blocked] [--json]\n  pause         --reason <text>\n  resume\n  attach        --session <id> --slug <s>\n  note          --text <text> [--kind <k>] [--id <S1>]\n  hook-check    --event <e> [--target <path>] [--command <cmd>] [--dirty] [--require-board] [--strict-session]\n\nFreshness: a proof stays fresh while file contents are unchanged. Commits, `git add` and branch\nswitches that keep the same contents do not stale a board; any content change does."

const reverifyUsage string = `Usage: dmb spec reverify-all --root <repo> [--stale-only] [--slug <board> | --session <id>] [--timeout <seconds>] [--jobs <1..32>] [--execution-plan <json-file>] [--json]
Use --stale-only to wait for a live verifier, skip fresh receipts and retry failed command proofs. Omit it to force a full pass on previously verified proofs. An explicit execution plan requires a full pass.
Default: one worker, exclusive effects. Exact command text is reused only within this stable-tree run; spec/subcheck/test/critic decisions and receipts remain independent.
Execution plan: JSON array of {"command":"<locked proof>","effect":"read-only","resources":["<exclusive resource>"],"depends_on":["<locked proof>"]}. Unspecified effects are exclusive ordering barriers. Dependencies must exist and be acyclic.
Measure: compare warm --jobs 1 and --jobs N runs using the same explicit safe plan and --json. execution.elapsed_ms reports end-to-end revalidation time; requested_commands / unique_commands reports execution deduplication on passing runs. Compare unchanged board verdicts and individual receipts, not time alone.`

func boardJSON(state BoardState) (jsonx.Value, error) {
	v, err := jsonx.Parse(jsonx.Encode(state))
	if err != nil {
		return jsonx.Value{}, DbError{Message: "invalid spec board JSON"}
	}
	return v, nil
}

func boardSpecAction(h *Host, root, command string, args []string, json bool) (byte, string, error) {
	slug := boardOption(args, "--slug")
	selected := boardOption(args, "--session")
	var state BoardState
	switch command {
	case "init":
		v, err := boardSetup(h, args)
		if err != nil {
			return 0, "", err
		}
		v2, err := boardCreate(h, root, v)
		if err != nil {
			return 0, "", err
		}
		state = v2
	case "add-spec":
		v, err := boardAdd(h, root, args)
		if err != nil {
			return 0, "", err
		}
		state = v
	case "update", "block":
		v2, err := boardChange(h, root, args)
		if err != nil {
			return 0, "", err
		}
		state = v2
	case "pause":
		v3, err := boardPause(h, root, slug, selected, rt.Or(boardOption(args, "--reason"), ""))
		if err != nil {
			return 0, "", err
		}
		state = v3
	case "resume":
		v4, err := boardResume(h, root, slug, selected)
		if err != nil {
			return 0, "", err
		}
		state = v4
	case "attach":
		if selected == nil {
			return 0, "", DbError{Message: "--session is required"}
		}
		id := *selected
		v5, err := boardAttach(h, root, id, slug)
		if err != nil {
			return 0, "", err
		}
		state = v5
	default:
		return 0, "", DbError{Message: "unknown dmb spec subcommand: " + command}
	}
	result, err := boardJSON(state)
	if err != nil {
		return 0, "", err
	}
	if command == "resume" {
		banner := boardBanner(result)
		if !json {
			return 0, banner, nil
		}
		return 0, prettyJSON("{\"banner\":" + jsonx.Encode(banner) + ",\"board\":" + orderedJSON(result) + "}"), nil
	}
	var v6 string
	if json {
		v6 = prettyJSON(orderedJSON(result))
	} else {
		v6 = boardMarkdown(result)
	}
	return 0, v6, nil
}

func boardMissingStatus(json, verdict bool) (byte, string) {
	if !json {
		var v string
		if verdict {
			v = "SPEC_RUBRIC_MISSING: no active spec board found"
		} else {
			v = "No active Spec-to-100 board found."
		}
		return 1, v
	}
	if verdict {
		return 1, prettyJSON(`{"exists":false,"passed":false,"reasons":["no active spec-rubric board"],"verdict":"NO_SPEC_BOARD"}`)
	}
	return 1, `{"exists":false,"passed":false,"verdict":"NO_SPEC_BOARD"}`
}

func specQuery(h *Host, args []string) (byte, string, error) {
	command, _ := rt.At(args, 0)
	if len(args) == 0 {
		return 0, "", DbError{Message: specUsage}
	}
	help := slices.Contains(args, "--help") || slices.Contains(args, "-h")
	if command == "reverify-all" {
		if help && len(args) == 2 {
			return 0, reverifyUsage, nil
		}
	} else if help || command == "help" {
		return 0, specUsage, nil
	}
	if command == "note" {
		note, err := saveBoardNote(h, args, true)
		if err != nil {
			return 0, "", err
		}
		if !slices.Contains(args, "--json") {
			return 0, "Recorded [" + note.Kind + "] note on `" + note.Slug + "` (total notes: " + strconv.FormatInt(note.NotesCount, 10) + ").", nil
		}
		raw := "{\"body\":" + jsonx.Encode(note.Body) + ",\"created_at\":" + rt.ShowFloat(note.CreatedAt) + ",\"kind\":" + jsonx.Encode(note.Kind) + ",\"notes_count\":" + strconv.FormatInt(note.NotesCount, 10) + ",\"slug\":" + jsonx.Encode(note.Slug) + ",\"spec_id\":" + jsonx.Encode(note.SpecID) + "}"
		return 0, prettyJSON(raw), nil
	}
	if command == "hook-check" {
		v, err := boardHook(h, args)
		if err != nil {
			return 0, "", err
		}
		return 0, v, nil
	}
	verdict := command == "verdict"
	root, err := quotaRoot(h, rt.Or(boardOption(args, "--root"), "."))
	if err != nil {
		failure := err.(UsageError)
		return 0, "", DbError{Message: failure.Message}
	}
	json := slices.Contains(args, "--json")
	if command == "reverify-all" {
		v2, v3, err := boardRecheck(h, root, args)
		if err != nil {
			return 0, "", err
		}
		return v2, v3, nil
	}
	if command == "verify" {
		v4, v5, err := boardVerify(h, root, args)
		if err != nil {
			return 0, "", err
		}
		return v4, v5, nil
	}
	if !verdict && command != "status" {
		v6, v7, err := boardSpecAction(h, root, command, args, json)
		if err != nil {
			return 0, "", err
		}
		return v6, v7, nil
	}
	// The spec CLI only uses a session when explicitly selected.
	session := rt.Or(boardOption(args, "--session"), "")
	found := boardResolve(h, root, boardOption(args, "--slug"), new(session))
	if found == nil {
		v8, v9 := boardMissingStatus(json, verdict)
		return v8, v9, nil
	}
	state, err := boardEvaluate(h, root, *found, slices.Contains(args, "--allow-blocked"))
	if err != nil {
		return 0, "", err
	}
	value, err := boardJSON(state)
	if err != nil {
		return 0, "", err
	}
	var output string
	if json {
		output = prettyJSON(orderedJSON(value))
	} else {
		output = boardMarkdown(value)
	}
	var v10 byte
	if verdict && !state.Passed {
		v10 = 1
	} else {
		v10 = 0
	}
	return v10, output, nil
}

func specCLI(h *Host, args []string) (byte, error) {
	code, output, err := specQuery(h, args)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("ERROR: " + failure.Message)
		return 2, nil
	}
	if err := h.Stdio.Write([]byte(output + "\n")); err != nil {
		return 0, err
	}
	return code, nil
}
