package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func devRoot(h *Host, arg *string) string {
	if arg != nil {
		v, err := realPath(h, *arg)
		if err != nil {
			v = *arg
		}
		return v
	}
	return rulesRoot(h, ".")
}

// Preserve the relative path spelling in public output on Windows.
func devJoin(root, rel string) string {
	if sys.Target() == sys.Windows && !strings.HasSuffix(root, "\\") && !strings.HasSuffix(root, "/") {
		return root + "\\" + rel
	}
	return rt.JoinPath(root, rel)
}

func llmsBuild(h *Host, root string, brand BrandSpec, write bool) (string, string, bool, error) {
	refs := "plugins/" + brand.Slug + "/skills/" + brand.MainSkillName + "/references"
	repo := "https://github.com/" + brand.Repo
	var out strings.Builder
	out.WriteString("# " + brand.Name + ": full docs\n\n> The key " + brand.Name + " docs concatenated as plain markdown. Source: " + repo + ". Site: " + brand.Homepage + "\n")
	for _, rel := range []string{"README.md", refs + "/flows.md", refs + "/techniques/github-app.md", refs + "/techniques/pr-conversation.md", refs + "/techniques/issue-conversation.md"} {
		text, err := devRead(h, devJoin(root, rel))
		if err != nil {
			failure := err.(DbError)
			return "", "", false, DbError{Message: "llms-full: missing " + failure.Message}
		}
		trimmed := rt.Trim(rt.Replace(text, "\r\n", "\n"))
		out.WriteString(`

---

Source: ` + repo + "/blob/main/" + rel + "\n\n" + trimmed + "\n")
	}
	dest := devJoin(root, "docs/llms-full.txt")
	v, _ := h.Fs.ReadText(dest)
	changed := rt.Replace(v, "\r\n", "\n") != out.String()
	if write {
		v2, _ := inside(h, dest, root)
		if !v2 || cqSymlink(h, dest) {
			return "", "", false, DbError{Message: "refusing to write outside project: " + dest}
		}
		if err := setupWrite(h, dest, out.String()); err != nil {
			failure := err.(DbError)
			return "", "", false, DbError{Message: "failed writing " + dest + ": " + failure.Message}
		}
	}
	return dest, out.String(), changed, nil
}

func brandExportCLI(h *Host, cmd string, args []string) (byte, error) {
	var rootArg *string
	var brandArg *string
	check := false
	ownRun := false
	json := false
	i := 0
	for i < len(args) {
		flag := args[i]
		i++
		switch flag {
		case "-h", "--help":
			var opt string
			if cmd == "media" {
				opt = "--own-run"
			} else {
				opt = "--check"
			}
			if err := h.Stdio.Write([]byte("Usage: dmb " + cmd + " [--brand brand/brand.json] [--root DIR] [" + opt + "] [--json]\n")); err != nil {
				return 0, err
			}
			return 0, nil
		case "--brand", "--root":
			if i >= len(args) {
				continue
			}
			if flag == "--root" {
				rootArg = new(args[i])
			} else {
				brandArg = new(args[i])
			}
			i++
		case "--check":
			check = true
		case "--own-run":
			ownRun = true
		case "--json":
			json = true
		default:
		}
	}
	root := devRoot(h, rootArg)
	found := brandArg
	if found == nil {
		found = new(nativeJoin(root, "brand/brand.json"))
	}
	brand, err := brandSpec(h, *found)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln(cmd + ": " + failure.Message)
		return 2, nil
	}
	if cmd == "media" {
		paths, err := brandMedia(h, brand, root, ownRun)
		if err != nil {
			failure := err.(DbError)
			h.Stdio.Eprintln("media: " + failure.Message)
			return 2, nil
		}
		var body string
		if json {
			body = prettyJSON("{\"rendered\":" + jsonx.Encode(paths) + "}")
		} else {
			body = strings.Join(paths, "\n")
		}
		if err := h.Stdio.Write([]byte(body + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	path, text, changed, err := llmsBuild(h, root, brand, !check)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln(cmd + ": " + failure.Message)
		return 1, nil
	}
	if json {
		body2 := prettyJSON("{\"bytes\":" + strconv.Itoa(len(text)) + ",\"changed\":" + strconv.FormatBool(changed) + ",\"path\":" + jsonx.Encode(path) + "}")
		if err := h.Stdio.Write([]byte(body2 + "\n")); err != nil {
			return 0, err
		}
	} else if err := h.Stdio.Write([]byte(path + "\n")); err != nil {
		return 0, err
	}
	if check && changed {
		return 1, nil
	}
	return 0, nil
}

func coverageCLI(h *Host, args []string) (byte, error) {
	first, ok := rt.At(args, 0)
	if !ok {
		first = "help"
	}
	help := ciIn([]string{"-h", "--help", "help"}, first)
	if !help {
		rest := slices.Clone(args[1:len(args)])
		if first == "plan" {
			v, err := coveragePlanCLI(h, rest)
			if err != nil {
				return 0, err
			}
			return v, nil
		}
		if first == "verify" {
			v2, err := coverageVerifyCLI(h, rest)
			if err != nil {
				return 0, err
			}
			return v2, nil
		}
		if first == "report" || first == "coverage" {
			v3, err := coverageReportCLI(h, rest)
			if err != nil {
				return 0, err
			}
			return v3, nil
		}
		for _, flag := range []string{"--coverage", "--lcov", "--cobertura", "--gocover"} {
			if slices.Contains(args, flag) {
				v4, err := coverageReportCLI(h, args)
				if err != nil {
					return 0, err
				}
				return v4, nil
			}
		}
		h.Stdio.Eprintln("diff-coverage: unknown subcommand " + jsonx.Encode(first))
	}
	if err := h.Stdio.Write([]byte(strings.Join([]string{"dmb diff-coverage — deterministic PR file review planner, verifier, and LCOV/Cobertura/Go diff coverage", "Usage:", "dmb diff-coverage plan [<repo>] [--repo DIR] [--diff FILE] [--base REF] [--head REF] [--include-untracked] [--max-batch-files N] [--max-batch-lines N] [--max-file-lines N] [--out FILE] [--json]", "dmb diff-coverage verify <plan.json> [--repo DIR] [--reviewed FILE ...] [--skipped PATH=REASON ...] [--all-reviewed] [--findings FILE] [--json]", "dmb diff-coverage report [--diff FILE | --repo DIR --base REF [--head REF]] (--coverage FILE | --lcov FILE | --cobertura FILE | --gocover FILE) [--min-pct N] [--json]", ""}, "\n"))); err != nil {
		return 0, err
	}
	if help {
		return 0, nil
	}
	return 2, nil
}

func devCLI(h *Host, args []string) (byte, error) {
	cmd, ok := rt.At(args, 0)
	if !ok {
		cmd = "help"
	}
	var rest []string
	if len(args) == 0 {
		rest = []string{}
	} else {
		rest = slices.Clone(args[1:len(args)])
	}
	switch cmd {
	case "-V", "--version":
		if err := h.Stdio.Write([]byte("dmb-tools " + dmbVersion + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	case "-h", "--help", "help":
		if err := h.Stdio.Write([]byte("Usage: dmb dev <trending|pr-overlap|sync-roadmap|check|eval-routing|whitelabel|llms-full|media|diff-coverage|verify-control|dl|check-agy> [args...]\n")); err != nil {
			return 0, err
		}
		return 0, nil
	case "whitelabel":
		v, err := whitelabelCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v, nil
	case "check":
		v2, err := repoCheckCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v2, nil
	case "llms-full", "media":
		v3, err := brandExportCLI(h, cmd, rest)
		if err != nil {
			return 0, err
		}
		return v3, nil
	case "eval-routing":
		v4, err := evalRoutingCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v4, nil
	case "diff-coverage":
		v5, err := coverageCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v5, nil
	default:
		h.Stdio.Eprintln("dmb-tools: unknown subcommand " + jsonx.Encode(cmd))
		return 2, nil
	}
}
