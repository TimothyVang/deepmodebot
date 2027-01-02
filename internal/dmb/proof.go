package dmb

import (
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func proofRoot(h *Host, root string) (string, error) {
	v, err := quotaRoot(h, root)
	if err != nil {
		failure := err.(UsageError)
		return "", DbError{Message: failure.Message}
	}
	return v, nil
}

func proofContained(h *Host, path, root string) (string, error) {
	base, err := proofRoot(h, root)
	if err != nil {
		return "", err
	}
	if err := boardCheckLink(h, path, "path"); err != nil {
		return "", err
	}
	target, err := boardReal(h, path)
	if err != nil {
		return "", err
	}
	v, _ := inside(h, target, base)
	if !v {
		return "", DbError{Message: "path " + target + " escapes project root " + base}
	}
	v2, err := boardContained(h, base, target)
	if err != nil {
		return "", err
	}
	return v2, nil
}

func proofWrite(h *Host, path string, root, content string) error {
	safe, err := proofContained(h, path, root)
	if err != nil {
		return err
	}
	parent, err := rt.ParentPathIn(rt.HostFlavor(), safe)
	if err != nil {
		return DbError{Message: "missing parent for " + safe}
	}
	if _, err := proofContained(h, parent, root); err != nil {
		return err
	}
	if err := setupWrite(h, safe, content); err != nil {
		return err
	}
	return nil
}

func proofCLI(h *Host, args []string) (byte, error) {
	usage := "verify-proof <audit-static|able-to-fail|dag>"
	if len(args) == 0 {
		h.Stdio.Eprintln("usage: " + usage + " ...")
		return 2, nil
	}
	rest := slices.Clone(args[1:len(args)])
	subject := args[0]
	switch subject {
	case "-h", "--help", "help":
		if err := h.Stdio.Write([]byte(usage + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	case "audit-static":
		v, err := proofAuditCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v, nil
	case "able-to-fail":
		v2, err := proofFailCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v2, nil
	case "dag":
		v3, err := proofDagCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v3, nil
	default:
		h.Stdio.Eprintln("verify-proof: unknown subcommand " + jsonx.Encode(args[0]))
		return 2, nil
	}
}
