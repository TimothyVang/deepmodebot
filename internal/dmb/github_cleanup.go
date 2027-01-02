package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type GhbCleanupRow struct {
	Path   string
	Action string
	Reason string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *GhbCleanupRow) SetDefaults() {
	v.Action = "retain"
}

type GhbCleanupOpts struct {
	Repo  *string
	Apply bool
	JSON  bool
}

func ghbCleanupOptions(rest []string) (GhbCleanupOpts, error) {
	opts := GhbCleanupOpts{}
	i := 0
	for i < len(rest) {
		arg := rest[i]
		i++
		if arg == "--repo" && i < len(rest) && !strings.HasPrefix(rest[i], "-") {
			opts.Repo = new(rest[i])
			i++
		} else if arg == "--apply" {
			opts.Apply = true
		} else if arg == "--json" {
			opts.JSON = true
		} else {
			return GhbCleanupOpts{}, UsageError{Message: "invalid cleanup option " + arg}
		}
	}
	return opts, nil
}

func ghbPresent(h *Host, path string) (bool, error) {
	if _, err := h.Fs.Lstat(path); err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			return false, nil
		}
		if failure2, ok2 := err.(sys.IoError); ok2 {
			return false, UsageError{Message: "cannot stat " + path + ": " + gateMapError(failure2.Kind)}
		}
	}
	return true, nil
}

func ghbCleanupProbe(h *Host, p GhbPaths, path string, primary bool, ownership *jsonx.Value) error {
	if err := ghbCheckPlain(h, p.Git); err != nil {
		return err
	}
	if err := ghbCheckPlain(h, nativeJoin(path, ".git")); err != nil {
		return err
	}
	if !primary {
		parent, _ := rt.ParentPathIn(rt.HostFlavor(), path)
		ok := parent != p.Trees
		if !ok {
			v, err := ghbPlainDir(h, path)
			if err != nil {
				return err
			}
			ok = !v
		}
		if ok {
			return UsageError{Message: "not an immediate job directory inside this repository's worktree root"}
		}
	}
	if _, err := ghbWalk(h, path, false, false); err != nil {
		return err
	}
	if _, err := ghbWalk(h, p.Git, true, false); err != nil {
		return err
	}
	if err := ghbMembership(h, p, path, primary); err != nil {
		return err
	}
	if err := ghbCleanFiles(h, path, ownership); err != nil {
		return err
	}
	return nil
}

func ghbCleanupProven(h *Host, p GhbPaths, path string, primary bool, ownership *jsonx.Value, refs []string, apply bool) (GhbCleanupRow, error) {
	identity, err := ghbTreeIdentity(h, path)
	if err != nil {
		return GhbCleanupRow{}, err
	}
	if err := ghbCleanupProbe(h, p, path, primary, ownership); err != nil {
		return GhbCleanupRow{}, err
	}
	proof, err := ghbOriginProof(h, p, primary, refs)
	if err != nil {
		return GhbCleanupRow{}, err
	}
	if apply {
		// Recheck local state after the potentially slow origin lookup.
		if primary {
			if err := ghbAssertClaim(h, p); err != nil {
				return GhbCleanupRow{}, err
			}
		}
		if err := ghbCleanupProbe(h, p, path, primary, ownership); err != nil {
			return GhbCleanupRow{}, err
		}
	}
	if err := ghbRecoverable(h, path, primary, proof); err != nil {
		return GhbCleanupRow{}, err
	}
	v, err := ghbTreeIdentity(h, path)
	if err != nil {
		return GhbCleanupRow{}, err
	}
	if !rt.Equal(v, identity) {
		return GhbCleanupRow{}, UsageError{Message: "workspace identity changed during inspection"}
	}
	if apply {
		if primary {
			if err := h.Fs.RemoveTree(p.Clone); err != nil {
				failure := err.(sys.IoError)
				return GhbCleanupRow{}, UsageError{Message: "failed removing clone: " + gateMapError(failure.Kind)}
			}
			_ = h.Fs.Remove(p.Receipt)
		} else if _, err := ghbCleanupGit(h, p.Clone, []string{"worktree", "remove", "--", path}); err != nil {
			return GhbCleanupRow{}, err
		}
	}
	var v2 string
	if apply {
		v2 = "removed"
	} else {
		v2 = "would-remove"
	}
	return GhbCleanupRow{Path: path, Action: v2, Reason: "completed and recoverable"}, nil
}

func ghbCleanupTree(h *Host, p GhbPaths, path string, name, kind string, num int, item jsonx.Value, apply bool) (GhbCleanupRow, error) {
	if !ghbJobPath(kind, num, name) {
		return GhbCleanupRow{}, UsageError{Message: "manifest path does not belong to this job"}
	}
	v, err := ghbPresent(h, path)
	if err != nil {
		return GhbCleanupRow{}, err
	}
	if !v {
		return GhbCleanupRow{Path: path, Action: "absent", Reason: "already removed"}, nil
	}
	var own *jsonx.Value
	v2, v3 := item.Get("workspaceOwnership")
	if result := rt.TryOK(v2, v3, rt.NotFound{}); result.Err == nil {
		if !result.Value.IsObject() {
			return GhbCleanupRow{}, UsageError{Message: "invalid workspace ownership manifest"}
		}
		v4, v5 := result.Value.Get(name)
		if result2 := rt.TryOK(v4, v5, rt.NotFound{}); result2.Err == nil {
			own = new(result2.Value)
		}
	}
	refs, err := ghbJobRefs(kind, num, item)
	if err != nil {
		return GhbCleanupRow{}, err
	}
	v6, err := ghbCleanupProven(h, p, path, false, own, refs, apply)
	if err != nil {
		return GhbCleanupRow{}, err
	}
	return v6, nil
}

func ghbAliasGuard(repo string, repos []string) error {
	if found := ghbAlias(repo, repos); found != nil {
		return UsageError{Message: "repository storage aliases " + *found + "; refusing shared-directory disposal"}
	}
	return nil
}

func ghbCleanupItem(h *Host, work string, repo, kind string, num int, item jsonx.Value, repos []string, apply bool, rows *[]GhbCleanupRow) error {
	if !ghbValidRepo(repo) || !ciIn([]string{"pr", "issue"}, kind) {
		return UsageError{Message: "invalid repository or item identity"}
	}
	if err := ghbJobReady(kind, item); err != nil {
		return err
	}
	names, err := ghbJobNames(item)
	if err != nil {
		return err
	}
	if len(names) == 0 {
		return nil
	}
	if err := ghbAliasGuard(repo, repos); err != nil {
		return err
	}
	p, err := ghbPaths(h, work, repo)
	if err != nil {
		return err
	}
	for _, name := range names {
		path := nativeJoin(p.Trees, name)
		row, err := ghbCleanupTree(h, p, path, name, kind, num, item, apply)
		if err != nil {
			switch failure := err.(type) {
			case UsageError:
				row = GhbCleanupRow{Path: path, Reason: failure.Message, Action: "retain"}
			}
		}
		*rows = append(*rows, row)
	}
	return nil
}

func ghbCleanupClone(h *Host, p GhbPaths, items rt.Map[string, jsonx.Value], repos []string, apply bool) (*GhbCleanupRow, error) {
	if err := ghbAliasGuard(p.Repo, repos); err != nil {
		return nil, err
	}
	v, err := ghbPresent(h, p.Clone)
	if err != nil {
		return nil, err
	}
	if !v {
		return nil, nil
	}
	if err := ghbAssertClaim(h, p); err != nil {
		return nil, err
	}
	refs, err := ghbCloneRefs(p.Repo, items)
	if err != nil {
		return nil, err
	}
	v2, err := ghbCleanupProven(h, p, p.Clone, true, nil, refs, apply)
	if err != nil {
		return nil, err
	}
	return new(v2), nil
}

func ghbCleanupRows(h *Host, work string, items rt.Map[string, jsonx.Value], opts GhbCleanupOpts) []GhbCleanupRow {
	keys := slices.Clone(items.Keys())
	rt.Sort(keys)
	var repos []string
	var selected []string
	var rows []GhbCleanupRow
	for _, key := range keys {
		name := rt.SplitN(key, "#", 2)[0]
		if !slices.Contains(repos, name) {
			repos = append(repos, name)
		}
	}
	for _, key2 := range keys {
		parts := rt.SplitN(key2, "#", 2)
		if len(parts) != 2 {
			continue
		}
		repo := parts[0]
		if opts.Repo != nil && repo != *opts.Repo {
			continue
		}
		if !slices.Contains(selected, repo) {
			selected = append(selected, repo)
		}
		found := ghbJobID(parts[1])
		if found == nil {
			continue
		}
		kind, num := (*found).A, (*found).B
		item, ok := items.Get(key2)
		if !ok {
			continue
		}
		if err := ghbCleanupItem(h, work, repo, kind, num, item, repos, opts.Apply, &rows); err != nil {
			switch failure := err.(type) {
			case UsageError:
				rows = append(rows, GhbCleanupRow{Reason: failure.Message, Action: "retain"})
			}
		}
	}
	rt.Sort(selected)
	for _, repo := range selected {
		ghbCleanupRepo(h, work, items, opts, repos, &rows, repo)
	}
	return rows
}

func ghbCleanupRepo(h *Host, work string, items rt.Map[string, jsonx.Value], opts GhbCleanupOpts, repos []string, rows *[]GhbCleanupRow, repo string) {
	p, err := ghbPaths(h, work, repo)
	if err != nil {
		failure := err.(UsageError)
		*rows = append(*rows, GhbCleanupRow{Reason: failure.Message, Action: "retain"})
		return
	}
	row, err := ghbCleanupClone(h, p, items, repos, opts.Apply)
	if err != nil {
		switch failure := err.(type) {
		case UsageError:
			row = new(GhbCleanupRow{Path: p.Clone, Reason: failure.Message, Action: "retain"})
		}
	}
	if row != nil {
		*rows = append(*rows, *row)
	}
}

func ghbCleanupRender(rows []GhbCleanupRow, json bool) string {
	var lines []string
	for _, row := range rows {
		if json {
			var path string
			if row.Path == "" {
				path = ""
			} else {
				path = "\"path\":" + jsonx.Encode(row.Path) + ","
			}
			lines = append(lines, "{"+path+"\"action\":"+jsonx.Encode(row.Action)+",\"reason\":"+jsonx.Encode(row.Reason)+"}")
		} else {
			lines = append(lines, "  ["+row.Action+"] "+row.Path+" — "+row.Reason)
		}
	}
	if json {
		return prettyJSON("[" + strings.Join(lines, ",") + "]")
	}
	if len(rows) == 0 {
		return "cleanup: no recorded workspaces to inspect"
	}
	return strings.Join(lines, "\n")
}

func ghbCleanup(h *Host, workDir string, items jsonx.Value, rest []string) (byte, error) {
	opts, err := ghbCleanupOptions(rest)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("bot: " + failure.Message)
		return 2, nil
	}
	if !items.IsObject() {
		h.Stdio.Eprintln("bot: invalid workspace state")
		return 1, nil
	}
	rows := ghbCleanupRows(h, workDir, decisionFields(items), opts)
	if err := h.Stdio.Write([]byte(ghbCleanupRender(rows, opts.JSON) + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
