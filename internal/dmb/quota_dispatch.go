package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type QuotaCheckpoint struct {
	Slug             string   `json:"slug"`
	HeadSha          *string  `json:"head_sha"`
	TreeDigest       string   `json:"tree_digest"`
	UpdatedAt        string   `json:"updated_at"`
	DoneSteps        []string `json:"done_steps"`
	OpenFindings     []string `json:"open_findings"`
	HotspotAnchors   []string `json:"hotspot_anchors"`
	VerifiedCommands []string `json:"verified_commands"`
}

type QuotaSaveArgs struct {
	Action     string
	Root       string
	Checkpoint QuotaCheckpoint
	JSON       bool
}

func quotaSaveArgs(args []string) (QuotaSaveArgs, error) {
	if len(args) == 0 {
		return QuotaSaveArgs{}, UsageError{Message: "usage: quota checkpoint <save|load> --root <repo> --slug <slug> ..."}
	}
	var root *string
	var slug *string
	item := QuotaCheckpoint{}
	json := false
	i := 1
	for i < len(args) {
		flag := args[i]
		i++
		switch flag {
		case "--root", "--slug":
			if i == len(args) {
				return QuotaSaveArgs{}, UsageError{Message: "missing value for " + flag}
			}
			if flag == "--root" {
				root = new(args[i])
			} else {
				slug = new(args[i])
			}
			i++
		case "--done", "--finding", "--anchor", "--cmd-ok":
			for i < len(args) && !strings.HasPrefix(args[i], "--") {
				switch flag {
				case "--done":
					item.DoneSteps = append(item.DoneSteps, args[i])
				case "--finding":
					item.OpenFindings = append(item.OpenFindings, args[i])
				case "--anchor":
					item.HotspotAnchors = append(item.HotspotAnchors, args[i])
				default:
					item.VerifiedCommands = append(item.VerifiedCommands, args[i])
				}
				i++
			}
		case "--json":
			json = true
		default:
			return QuotaSaveArgs{}, UsageError{Message: "quota checkpoint: unknown arg " + jsonx.Encode(flag)}
		}
	}
	if root == nil || slug == nil {
		return QuotaSaveArgs{}, UsageError{Message: "quota checkpoint requires --root and --slug"}
	}
	item.Slug = rt.Or(slug, "")
	return QuotaSaveArgs{Action: args[0], Root: rt.Or(root, ""), Checkpoint: item, JSON: json}, nil
}

func quotaCheckpoint(h *Host, opts QuotaSaveArgs) (string, error) {
	save := opts.Action == "save"
	if !save && opts.Action != "load" {
		return "", DbError{Message: "unknown checkpoint action " + jsonx.Encode(opts.Action)}
	}
	root, err := proofRoot(h, opts.Root)
	if err != nil {
		return "", err
	}
	slug := opts.Checkpoint.Slug
	if !gapSlug(slug) {
		return "", DbError{Message: "invalid slug " + jsonx.Encode(slug) + ": use lowercase kebab-case"}
	}
	path, err := proofContained(h, nativeJoin(root, ".scratch/quota-guard/"+slug+"-checkpoint.json"), root)
	if err != nil {
		return "", err
	}
	var data jsonx.Value = jsonx.Value{}
	if save {
		item := rt.Clone(opts.Checkpoint)
		if proofGitRoot(h, root) {
			ok, head := proofGitOutput(h, root, []string{"rev-parse", "--short", "HEAD"})
			if ok && !(rt.Trim(head) == "") {
				item.HeadSha = new(rt.Trim(head))
			}
		}
		item.TreeDigest = proofTreeDigest(h, root)
		item.UpdatedAt = cqIso(h)
		v, err := jsonx.Parse(jsonx.Encode(item))
		if err != nil {
			return "", DbError{Message: "invalid checkpoint payload"}
		}
		data = v
		if err := proofWrite(h, path, root, prettyJSON(orderedJSON(data))+"\n"); err != nil {
			return "", err
		}
	} else {
		if !fileExists(h, path) {
			return "", DbError{Message: "checkpoint not found: " + path}
		}
		raw, err := h.Fs.ReadText(path)
		if err != nil {
			return "", DbError{Message: "cannot read checkpoint: " + path}
		}
		v, err := jsonx.Parse(raw)
		if err != nil {
			return "", DbError{Message: "invalid checkpoint JSON: " + path}
		}
		data = v
		if !data.IsObject() {
			return "", DbError{Message: "expected checkpoint object: " + path}
		}
	}
	digest := boardDisplay(data, "tree_digest", "")
	fields := decisionFields(data)
	if !save {
		live := proofTreeDigest(h, root)
		fields.Insert("stale_tree", jsonx.Bool(live != digest))
		fields.Insert("live_tree_digest", jsonx.String(live))
	}
	if !opts.JSON {
		return "checkpoint: " + path + " (digest=" + digest + ")", nil
	}
	fields.Insert("checkpoint_path", jsonx.String(path))
	v2, err := jsonx.Parse(jsonx.Encode(fields))
	if err != nil {
		v2 = jsonx.Value{}
	}
	return prettyJSON(orderedJSON(v2)), nil
}

func quotaDispatch(h *Host, args []string) (byte, error) {
	usage := "quota <plan|checkpoint|audit-transcripts|status|check|record|failover>"
	if len(args) == 0 {
		h.Stdio.Eprintln("usage: " + usage + " ...")
		return 2, nil
	}
	rest := slices.Clone(args[1:len(args)])
	subject := args[0]
	switch subject {
	case "help", "--help", "-h":
		if err := h.Stdio.Write([]byte(usage + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	case "plan":
		v, err := quotaPlanCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v, nil
	case "audit-transcripts":
		v2, err := quotaAuditCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v2, nil
	case "record", "status", "check", "failover":
		v3, err := quotaLedgerCLI(h, args[0], rest)
		if err != nil {
			return 0, err
		}
		return v3, nil
	case "checkpoint":
		opts, err := quotaSaveArgs(rest)
		if err != nil {
			failure := err.(UsageError)
			h.Stdio.Eprintln(failure.Message)
			return 2, nil
		}
		text, err := quotaCheckpoint(h, opts)
		if err != nil {
			failure := err.(DbError)
			h.Stdio.Eprintln("quota checkpoint: " + failure.Message)
			return 2, nil
		}
		if err := h.Stdio.Write([]byte(text + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	default:
		h.Stdio.Eprintln("quota: unknown subcommand " + jsonx.Encode(args[0]))
		return 2, nil
	}
}
