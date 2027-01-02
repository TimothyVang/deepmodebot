package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func ghbCLI(h *Host, args []string) (byte, error) {
	cmd, ok := rt.At(args, 0)
	if !ok {
		cmd = "help"
	}
	var rest []string
	if len(args) == 0 {
		rest = slices.Clone(args)
	} else {
		rest = slices.Clone(args[1:len(args)])
	}
	brand := ghbBrand(h)
	switch cmd {
	case "webhook":
		v, err := ghWebhook(h, rest)
		if err != nil {
			return 0, err
		}
		return v, nil
	case "brand":
		v2, err := ghbBrandCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v2, nil
	case "review-context":
		v3, err := rvContextCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v3, nil
	case "install":
		v4, err := ghbInstall(h, rest)
		if err != nil {
			return 0, err
		}
		return v4, nil
	case "setup":
		v5, err := ghbSetup(h, brand, rest)
		if err != nil {
			return 0, err
		}
		return v5, nil
	case "token", "whoami":
		v6, err := ghbAuth(h, brand, cmd, rest)
		if err != nil {
			return 0, err
		}
		return v6, nil
	case "once", "watch", "status", "preflight", "install-autostart", "uninstall-autostart", "update", "cleanup":
		if err := ghbValidateBotOptions(cmd, rest); err != nil {
			failure := err.(UsageError)
			v7, err := ghbBotInvalid(h, failure.Message)
			if err != nil {
				return 0, err
			}
			return v7, nil
		}
		if cmd == "update" {
			v7, err := ghbUpdate(h, ghbCacheDir(h, brand), rest)
			if err != nil {
				return 0, err
			}
			return v7, nil
		}
		if cmd == "cleanup" {
			items := ghbItems(h, nativeJoin(ghbConfigDir(h, brand), "bot-state.json"))
			v8, err := ghbCleanup(h, ghbCacheDir(h, brand), items, rest)
			if err != nil {
				return 0, err
			}
			return v8, nil
		}
		if strings.HasSuffix(cmd, "autostart") {
			v9, err := ghbAutostart(h, brand, cmd, rest)
			if err != nil {
				return 0, err
			}
			return v9, nil
		}
		v10, err := ghbBot(h, brand, cmd, rest)
		if err != nil {
			return 0, err
		}
		return v10, nil
	default:
	}
	known := cmd == "help" || cmd == "-h" || cmd == "--help"
	if !known {
		h.Stdio.Eprintln("github-app: unknown subcommand " + simDebug(cmd))
	}
	if err := h.Stdio.Write([]byte(`dmb github-app — GitHub App bot, identity, setup, local updates, review context, and workspace cleanup
Usage:
dmb github-app brand [--name NAME] [--mention M] [--json]
dmb github-app setup [--name NAME] [--org ORG] [--port P] [--timeout S] [--no-browser] [--force]
dmb github-app token --repo OWNER/REPO
dmb github-app whoami
dmb github-app install [--check] [--yes] [--no-autostart] [--brand NAME] [--homepage URL] [--author A] [--reviewer R]
dmb github-app once [--repo OWNER/REPO] [--item pr:N|issue:N] [--backlog] [--dry-run]
dmb github-app watch [--interval 120]
dmb github-app update --target DIR [--prefix SUBDIR] [--source DIR] [--dry-run] [--json]
dmb github-app cleanup [--repo OWNER/REPO] [--apply] [--json]
dmb github-app status [--json]
dmb github-app preflight [--json]   Check configured reviewer/verifier models locally without dispatch
dmb github-app install-autostart | uninstall-autostart
dmb github-app webhook [--addr 127.0.0.1:8787] [--secret-env DMB_WEBHOOK_SECRET]
dmb github-app review-context --repo DIR --base OID --head OID [--max-files N] [--max-file-bytes N] [--max-total-bytes N]
`)); err != nil {
		return 0, err
	}
	if known {
		return 0, nil
	}
	return 2, nil
}
