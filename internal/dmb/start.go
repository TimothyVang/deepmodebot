package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func startSlug(title string) string {
	var slug strings.Builder
	for _, c := range []byte(rt.AsciiLower(title)) {
		if rt.IsASCIIAlnum(c) {
			slug.WriteRune(rune(uint32(uint32(c))))
		} else if slug.String() != "" && !strings.HasSuffix(slug.String(), "-") {
			slug.WriteString("-")
		}
		if len(slug.String()) >= 48 {
			break
		}
	}
	if slug.String() == "" {
		return "deepwork"
	}
	return mdTrim(slug.String(), "-")
}

func startBoard(h *Host, root string, args []string) (string, string, string, error) {
	chosen := boardOption(args, "--session")
	session := boardImplicitSession(h, nativeJoin(nativeJoin(root, ".scratch"), "spec-rubric"), chosen)
	slug := boardOption(args, "--slug")
	specs := boardMulti(args, "--spec")
	file := boardOption(args, "--specs-json")
	if !(len(specs) == 0) || file != nil {
		title := boardOption(args, "--title")
		found := slug
		if found == nil {
			found = new(startSlug(rt.Or(title, "deepwork")))
		}
		id := *found
		init := []string{"--slug", id, "--title", rt.Or(title, id), "--session", session}
		if found2 := boardOption(args, "--size"); found2 != nil {
			init = append(init, "--size")
			init = append(init, *found2)
		}
		if file != nil {
			init = append(init, "--specs-json")
			init = append(init, *file)
		}
		for _, spec := range specs {
			init = append(init, "--spec")
			init = append(init, spec)
		}
		v, err := boardSetup(h, init)
		if err != nil {
			return "", "", "", err
		}
		v2, err := boardCreate(h, root, v)
		if err != nil {
			return "", "", "", err
		}
		state, err := boardJSON(v2)
		if err != nil {
			return "", "", "", err
		}
		return "init", orderedJSON(state), boardBanner(state), nil
	}
	found2 := boardResolve(h, root, slug, new(session))
	if found2 == nil {
		found := boardResolve(h, root, slug, nil)
		if found == nil {
			return "idle", "null", "", nil
		}
		found2 = new(*found)
	}
	found3 := *found2
	// An explicit attach is best-effort. Resume the known board even if its pointer could not be written.
	var binding *string
	if chosen != nil {
		v, err := func() (*string, error) {
			if _, err := boardAttach(h, root, *chosen, new(found3)); err != nil {
				return nil, err
			}
			return new(session), nil
		}()
		if err != nil {
			switch err.(type) {
			case DbError:
				v = nil
			}
		}
		binding = v
	} else {
		binding = new(session)
	}
	resumed, err := boardResume(h, root, new(found3), binding)
	if err != nil {
		return "idle", "null", "", nil
	}
	state, err := boardJSON(resumed)
	if err != nil {
		return "", "", "", err
	}
	return "resumed", orderedJSON(state), boardBanner(state), nil
}

func startMap(h *Host, root string, force bool) *string {
	found := wsRepo(h, root)
	if found == nil {
		return nil
	}
	repo := *found
	path := wsDBPath(h, nil, false, new(repo))
	if !force {
		v, _ := h.Fs.Exists(path)
		if !v {
			return nil
		}
	}
	opts := WsOpts{Offline: true, NoOrca: true, Fast: true, MaxBytes: 1200, Limit: 15, Depth: 2, Days: 30.0, Format: "text"}
	result, err := wsOverview(h, repo, path, opts)
	if err != nil {
		return nil
	}
	return new(result.OverviewText)
}

func startRead(h *Host, root, prompt string, detailed bool) (string, []MemoryEntry) {
	var opts rt.Map[string, string]
	opts.Insert("--no-touch", "")
	opts.Insert("--query", prompt)
	var v string
	if detailed {
		v = "600"
	} else {
		v = "200"
	}
	opts.Insert("--budget-tokens", v)
	var v2 string
	if detailed {
		v2 = "12"
	} else {
		v2 = "3"
	}
	opts.Insert("--limit", v2)
	result, err := recallNotes(h, root, opts, boardNow(h))
	if err != nil {
		switch failure := err.(type) {
		case DbError:
			return "{\"error\":" + jsonx.Encode(failure.Message) + ",\"items\":[]}", []MemoryEntry{}
		case sys.IoError:
			return "{\"error\":" + jsonx.Encode(failure.Path) + ",\"items\":[]}", []MemoryEntry{}
		default:
			panic("unreachable")
		}
	}
	return jsonx.Encode(result), rt.Clone(result.Items)
}

func startCLI(h *Host, args []string) (byte, error) {
	ok2 := slices.Contains(args, "--help")
	if !ok2 {
		v, _ := rt.At(args, 0)
		ok2 = v == "-h"
	}
	if ok2 {
		if err := h.Stdio.Write([]byte("Usage: dmb start [--root DIR] [--slug S] [--title T] [--session ID] [--spec ID|TEXT|cmd:PROOF ...] [--specs-json FILE] [--size S|M|L] [--map] [--json]\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	found := boardOption(args, "--root")
	if found == nil {
		v2, err := realPath(h, ".")
		if err != nil {
			return 0, err
		}
		found = new(v2)
	}
	path := *found
	root, err := quotaRoot(h, path)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("ERROR: " + failure.Message)
		return 2, nil
	}
	mode, board, banner, err := startBoard(h, root, args)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("ERROR: " + failure.Message)
		return 2, nil
	}
	found2 := boardOption(args, "--title")
	if found2 == nil {
		found2 = new(rt.Or(boardOption(args, "--slug"), ""))
	}
	prompt := *found2
	budget := autoPlan(h, root, prompt)
	force := slices.Contains(args, "--map")
	json := slices.Contains(args, "--json")
	detailed := force || json || budget.MeasuredSize == "L"
	var overview *string
	if detailed {
		overview = startMap(h, root, force)
	} else {
		overview = nil
	}
	memory, items := startRead(h, root, prompt, detailed)
	var intel *TaskIntel
	if detailed && prompt != "" {
		v4, err := func() (*TaskIntel, error) {
			v3, err := buildIntel(h, root, prompt, 4000, 2)
			if err != nil {
				return nil, err
			}
			return new(v3), nil
		}()
		if err != nil {
			switch err.(type) {
			case sys.IoError:
				v4 = nil
			}
		}
		intel = v4
	} else {
		intel = nil
	}
	if json {
		raw := `{"ok":true,"mode":"` + mode + `","quota_budget":` + jsonx.Encode(budget) + ",\"root\":" + jsonx.Encode(path) + ",\"banner\":" + jsonx.Encode(banner) + ",\"board\":" + board + ",\"workspace_map\":" + jsonx.Encode(overview) + ",\"workspace_intelligence\":" + jsonx.Encode(intel) + ",\"memory\":" + memory + "}"
		if err := h.Stdio.Write([]byte(prettyJSON(raw) + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	var line string
	if banner != "" {
		line = banner
	} else {
		line = "Deepwork session ready at " + path + " (no active spec board yet; pass --spec to initialize)."
	}
	if err := h.Stdio.Write([]byte(quotaHint(budget) + "\n" + line + "\n")); err != nil {
		return 0, err
	}
	if overview != nil {
		if err := h.Stdio.Write([]byte("\n" + *overview + "\n")); err != nil {
			return 0, err
		}
	}
	if len(items) > 0 {
		if err := h.Stdio.Write([]byte("\nRecalled " + strconv.Itoa(len(items)) + " project memory item(s) (budget 600 tokens):\n")); err != nil {
			return 0, err
		}
		for i := range min(len(items), 6) {
			item := items[i]
			if err := h.Stdio.Write([]byte("  - [" + item.Kind + "] " + item.Key + ": " + firstChars(item.Content, 120) + "\n")); err != nil {
				return 0, err
			}
		}
	}
	if intel != nil {
		if err := h.Stdio.Write([]byte("\nPre-edit predicted risk: " + strconv.Itoa(intel.RiskScore) + "/100; effort: " + intel.ReasoningEffort + "\n" + intel.Context)); err != nil {
			return 0, err
		}
	}
	return 0, nil
}
