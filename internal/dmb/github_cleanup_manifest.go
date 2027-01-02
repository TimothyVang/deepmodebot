package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func ghbAlias(repo string, repos []string) *string {
	slug := rt.AsciiLower(rt.Replace(repo, "/", "-"))
	for _, name := range repos {
		if name != repo && rt.AsciiLower(rt.Replace(name, "/", "-")) == slug {
			return new(name)
		}
	}
	return nil
}

func ghbCompleted(kind string, item jsonx.Value) bool {
	status := boardDisplay(item, "status", "")
	if kind == "pr" {
		if !ciIn([]string{"reviewed", "merged", "closed", "merged-reverting"}, status) {
			return false
		}
	} else if kind != "issue" || !ciIn([]string{"discussed", "implemented"}, status) {
		return false
	}
	for _, key := range []string{"afterMerge", "pendingComments", "workspaceIncomplete", "workspaceActive"} {
		v, _ := item.Get(key)
		if simTruthy(v) || v.AsFloat() != nil && v.Encode() != "0" {
			return false
		}
	}
	return true
}

func ghbBaseline(item jsonx.Value) bool {
	if decisionFields(item).Len() != 1 {
		return false
	}
	heads, _ := item.Get("heads")
	if heads.IsObject() {
		values := heads.Items()
		for i := range len(values) {
			if !rt.Equal(values[i].AsString(), new("before-install")) {
				return false
			}
		}
		return len(values) > 0
	}
	return false
}

func ghbJobReady(kind string, item jsonx.Value) error {
	if !ghbCompleted(kind, item) {
		return UsageError{Message: "job is unfinished, failed, blocked or waiting"}
	}
	v, _ := item.Get("workspaceCleanupReady")
	if !rt.Equal(v.AsBool(), new(true)) {
		return UsageError{Message: "no durable completed-agent/session receipt; legacy work preserved"}
	}
	v2, v3 := item.Get("workspaceSessions")
	if result := rt.TryOK(v2, v3, rt.NotFound{}); result.Err == nil {
		if result.Value.IsList() {
			items := result.Value.Items()
			if len(items) == 0 {
				return nil
			}
		}
		return UsageError{Message: "outstanding agent sessions must close before disposal"}
	}
	return nil
}

func ghbJobNames(item jsonx.Value) ([]string, error) {
	value, ok := item.Get("workspacePaths")
	if !ok {
		return []string{}, nil
	}
	names, err := jsonx.Decode[[]string](value.Encode())
	if err != nil {
		return nil, UsageError{Message: "invalid workspace ownership manifest"}
	}
	var unique []string
	for _, name := range names {
		if !slices.Contains(unique, name) {
			unique = append(unique, name)
		}
	}
	return unique, nil
}

func ghbJobPath(kind string, num int, name string) bool {
	if kind == "issue" {
		return name == "issue"+strconv.Itoa(num) || name == "issue"+strconv.Itoa(num)+"-impl"
	}
	if kind != "pr" {
		return false
	}
	prefixValue := "pr" + strconv.Itoa(num) + "-"
	if !strings.HasPrefix(name, prefixValue) {
		return false
	}
	role := name[len(prefixValue):]
	if ciIn([]string{"review", "author", "check", "revert"}, role) {
		return true
	}
	if len(role) < 2 || !strings.HasPrefix(role, "v") || role[1] == 48 {
		return false
	}
	for _, b := range []byte(role[1:]) {
		if b < 48 || b > 57 {
			return false
		}
	}
	return true
}

func ghbJobRefs(kind string, num int, item jsonx.Value) ([]string, error) {
	refs, ok := item.Get("workspaceRefs")
	if !ok {
		return []string{}, nil
	}
	remote := "refs/pull/" + strconv.Itoa(num) + "/head"
	if refs.IsObject() {
		keys := refs.Keys()
		values := refs.Items()
		for i := range len(keys) {
			k := keys[i]
			if kind != "pr" || !strings.HasPrefix(k, "refs/") || strings.HasPrefix(k, "refs/heads/") || strings.HasPrefix(k, "refs/remotes/") || strings.HasPrefix(k, "refs/tags/") || !strings.HasSuffix(k, "/pr/"+strconv.Itoa(num)) || !rt.Equal(values[i].AsString(), new(remote)) {
				return nil, UsageError{Message: "recorded ref does not belong to this PR"}
			}
		}
		if len(keys) == 0 {
			return []string{}, nil
		}
		return []string{remote}, nil
	}
	return nil, UsageError{Message: "invalid recorded PR ref manifest"}
}

func ghbCacheFile(name string) bool {
	parts := rt.Split(name, "/")
	if len(parts) < 2 {
		return false
	}
	last := parts[len(parts)-1]
	if last == ".env" || strings.HasPrefix(last, ".env.") {
		return false
	}
	for i := range len(parts) - 1 {
		if ciIn([]string{"node_modules", "__pycache__", ".pytest_cache", ".mypy_cache", ".ruff_cache"}, parts[i]) {
			return true
		}
		if i+2 < len(parts) && parts[i] == ".scratch" && parts[i+1] == "tmp" {
			return true
		}
	}
	return false
}

func ghbJobID(id string) *rt.Tuple2[string, int] {
	parts := rt.SplitN(id, ":", 2)
	if len(parts) != 2 {
		return nil
	}
	number, err := rt.ParseCount(parts[1])
	if err != nil {
		return nil
	}
	return new(rt.Tuple2[string, int]{A: parts[0], B: number})
}

func ghbCloneRefs(repo string, items rt.Map[string, jsonx.Value]) ([]string, error) {
	var refs []string
	jobs := 0
	unfinished := UsageError{Message: "repository has unfinished jobs or lacks durable completed-agent receipts"}
	prefixValue := repo + "#"
	for _, key := range slices.Clone(items.Keys()) {
		if !strings.HasPrefix(key, prefixValue) {
			continue
		}
		item, ok := items.Get(key)
		if !ok {
			return nil, unfinished
		}
		if ghbBaseline(item) {
			continue
		}
		found := ghbJobID(key[len(prefixValue):])
		if found == nil {
			return nil, UsageError{Message: "invalid job identity"}
		}
		kind, num := (*found).A, (*found).B
		if err := ghbJobReady(kind, item); err != nil {
			return nil, unfinished
		}
		jobs++
		v, err := ghbJobNames(item)
		if err != nil {
			return nil, err
		}
		for _, name := range v {
			if !ghbJobPath(kind, num, name) {
				return nil, UsageError{Message: "manifest path does not belong to this job"}
			}
		}
		v2, err := ghbJobRefs(kind, num, item)
		if err != nil {
			return nil, err
		}
		for _, refname := range v2 {
			if !slices.Contains(refs, refname) {
				refs = append(refs, refname)
			}
		}
	}
	if jobs == 0 {
		return nil, unfinished
	}
	return refs, nil
}
