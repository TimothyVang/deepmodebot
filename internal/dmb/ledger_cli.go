package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func ledgerValue(a *LedgerArgs, flag string, args []string, i *int) {
	val := args[*i]
	switch flag {
	case "--root":
		a.Root = val
	case "--slug":
		a.Slug = val
	case "--state-dir":
		a.StateDir = new(val)
	case "--goal":
		a.Goal = val
	case "--verify-cmd":
		a.VerifyCmd = val
	case "--artifact":
		a.Artifact = val
	case "--receipt":
		a.Receipt = val
	case "--notes":
		a.Notes = val
	case "--model":
		a.Model = val
	case "--signer-name":
		a.SignerName = val
	case "--transcript":
		a.Transcript = new(val)
	default:
		return
	}
	*i++
}

func ledgerList(a *LedgerArgs, flag string, args []string, i *int) {
	for *i < len(args) && !strings.HasPrefix(args[*i], "--") {
		switch flag {
		case "--gates":
			a.Gates = append(a.Gates, args[*i])
		case "--references":
			a.References = append(a.References, args[*i])
		case "--thresholds":
			a.Thresholds = append(a.Thresholds, args[*i])
		case "--required-producers":
			a.RequiredProducers = append(a.RequiredProducers, args[*i])
		case "--trusted-pubkeys":
			a.TrustedPubkeys = append(a.TrustedPubkeys, args[*i])
		case "--artifacts":
			a.Artifacts = append(a.Artifacts, args[*i])
		case "--inputs":
			a.Inputs = append(a.Inputs, args[*i])
		case "--renders":
			a.Renders = append(a.Renders, args[*i])
		default:
		}
		*i++
	}
}

func ledgerArgs(h *Host, args []string) LedgerArgs {
	a := LedgerArgs{Model: rt.Or(h.Env.Var("DEEPMODEBOT_JUDGE_MODEL"), "@smol"), Root: "."}
	i := 1
loop42:
	for i < len(args) {
		flag := args[i]
		i++
		switch flag {
		case "--strict":
			a.Strict = true
		case "--force":
			a.Force = true
		case "--json":
			a.JSON = true
		case "--gates", "--references", "--thresholds", "--required-producers", "--trusted-pubkeys", "--artifacts", "--inputs", "--renders":
			ledgerList(&a, flag, args, &i)
		default:
			if i == len(args) {
				break loop42
			}
			ledgerValue(&a, flag, args, &i)
		}
	}
	return a
}

func ledgerAction(h *Host, cmd string, a LedgerArgs) (jsonx.Value, error) {
	switch cmd {
	case "lock-contract":
		v, err := ledgerLock(h, a)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	case "record-provenance":
		if a.Artifact == "" || a.Receipt == "" {
			return jsonx.Value{}, DbError{Message: "record-provenance requires --artifact and --receipt"}
		}
		v, err := ledgerProvenance(h, a)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	case "run-judge":
		if a.Transcript == nil {
			return jsonx.Value{}, DbError{Message: "run-judge requires --transcript <sealed-ndjson> (spawning external model tokens from gate binary is disabled)"}
		}
		v2, err := ledgerJudge(h, a)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v2, nil
	case "verdict":
		v3, err := ledgerVerdict(h, a.Root, a.Slug, a.StateDir)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v3, nil
	default:
		return jsonx.Value{}, DbError{Message: "unknown reward subcommand `" + cmd + "`"}
	}
}

func ledgerOutput(cmd string, value jsonx.Value) string {
	if cmd == "lock-contract" {
		v, _ := value.Get("gates")
		gates := decisionFields(v).Len()
		v2, _ := value.Get("references")
		refs := decisionFields(v2).Len()
		return "locked contract " + boardDisplay(value, "slug", "") + " (" + strconv.Itoa(gates) + " gate(s), " + strconv.Itoa(refs) + " ref(s))"
	}
	if cmd == "record-provenance" {
		return "verified " + boardDisplay(value, "signature_scheme", "") + " provenance for " + boardDisplay(value, "artifact", "") + " (" + boardDisplay(value, "producer", "") + ":" + boardDisplay(value, "job_id", "") + ")"
	}
	v2 := boardDisplay(value, "verdict", "")
	v3 := " (failed: "
	v, _ := value.Get("failed_gates")
	return v2 + v3 + orderedJSON(v) + ")"
}

func ledgerCLI(h *Host, args []string) (byte, error) {
	cmd := args[0]
	if cmd == "record-judge" {
		h.Stdio.Eprintln("dmb-gate reward error: self-reported `record-judge` is banned; use `run-judge` with a sealed judge transcript.")
		return 2, nil
	}
	a := ledgerArgs(h, args)
	if a.Slug == "" {
		h.Stdio.Eprintln("reward-guard error: --slug is required")
		return 2, nil
	}
	value, err := ledgerAction(h, cmd, a)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("reward-guard error: " + failure.Message)
		return 1, nil
	}
	var out string
	if a.JSON {
		out = prettyJSON(orderedJSON(value))
	} else {
		out = ledgerOutput(cmd, value)
	}
	if err := h.Stdio.Write([]byte(out + "\n")); err != nil {
		return 0, err
	}
	if (cmd == "run-judge" || cmd == "verdict" && a.Strict) && boardDisplay(value, "verdict", "") != "REWARD_GUARD_PASSED" {
		return 1, nil
	}
	return 0, nil
}
