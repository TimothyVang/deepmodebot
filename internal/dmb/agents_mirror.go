package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const agentsCanonical string = ".omp/skills"

const agentsMirror string = ".agents/skills"

type MirrorOp struct {
	Root     string
	RelLabel string
	Source   *string
}

func agentsVerifyNames(h *Host, dir string) []string {
	var names []string
	v, _ := h.Fs.List(dir)
	for _, entry := range v {
		if (entry.Kind == sys.KindDir || entry.Kind == sys.KindSymlink) && strings.HasPrefix(entry.Name, "verify-") {
			names = append(names, entry.Name)
		}
	}
	rt.Sort(names)
	return names
}

func agentsSkillFiles(h *Host, base string) []string {
	var files []string
	stack := []string{""}
	for !(len(stack) == 0) {
		parent, ok := rt.Pop(&stack)
		if !ok {
			break
		}
		v, _ := h.Fs.List(nativeJoin(base, parent))
		for _, entry := range v {
			var rel string
			if parent == "" {
				rel = entry.Name
			} else {
				rel = parent + "/" + entry.Name
			}
			if entry.Kind == sys.KindDir {
				stack = append(stack, rel)
			} else if entry.Kind == sys.KindFile {
				files = append(files, rel)
			}
		}
	}
	return files
}

func agentsSameFile(h *Host, src, dst string) bool {
	a, err := h.Fs.Read(src)
	if err != nil {
		return false
	}
	b, err := h.Fs.Read(dst)
	if err != nil {
		return false
	}
	return rt.Equal(a, b)
}

func agentsSkillDrift(h *Host, root, name string) []MirrorOp {
	src := nativeJoin(root, agentsCanonical+"/"+name)
	dst := nativeJoin(root, agentsMirror+"/"+name)
	canonical := agentsSkillFiles(h, src)
	mirrored := agentsSkillFiles(h, dst)
	var drift []string
	for _, rel := range canonical {
		if !slices.Contains(mirrored, rel) || !agentsSameFile(h, nativeJoin(src, rel), nativeJoin(dst, rel)) {
			drift = append(drift, rel)
		}
	}
	for _, rel2 := range mirrored {
		if !slices.Contains(canonical, rel2) {
			drift = append(drift, rel2)
		}
	}
	rt.Sort(drift)
	var ops []MirrorOp
	for _, rel3 := range drift {
		var source *string
		if slices.Contains(canonical, rel3) {
			source = new(nativeJoin(src, rel3))
		} else {
			source = nil
		}
		ops = append(ops, MirrorOp{Root: root, RelLabel: agentsMirror + "/" + name + "/" + rel3, Source: source})
	}
	return ops
}

func agentsMirrorIssues(h *Host, root string) []string {
	var issues []string
	v, _ := h.Fs.Exists(nativeJoin(root, ".agents"))
	if !v {
		return issues
	}
	names := agentsVerifyNames(h, nativeJoin(root, agentsCanonical))
	if len(names) == 0 {
		return issues
	}
	for _, name := range names {
		drift := agentsSkillDrift(h, root, name)
		if len(drift) == 0 {
			continue
		}
		var shown []string
		prefixValue := agentsMirror + "/" + name + "/"
		for _, op := range drift {
			if len(shown) == 5 {
				break
			}
			shown = append(shown, op.RelLabel[len(prefixValue):len(op.RelLabel)])
		}
		sample := strings.Join(shown, ", ")
		issues = append(issues, agentsMirror+"/"+name+" differs from "+agentsCanonical+"/"+name+" ("+strconv.Itoa(len(drift))+" file(s): "+sample+")")
	}
	for _, extra := range agentsVerifyNames(h, nativeJoin(root, agentsMirror)) {
		if !slices.Contains(names, extra) {
			issues = append(issues, agentsMirror+"/"+extra+" has no canonical counterpart under "+agentsCanonical+"/"+extra)
		}
	}
	return issues
}

func agentsPlanSkillMirrors(h *Host, root string) ([]MirrorOp, error) {
	var ops []MirrorOp
	v, _ := h.Fs.Exists(nativeJoin(root, ".agents"))
	if !v {
		return ops, nil
	}
	for _, name := range agentsVerifyNames(h, nativeJoin(root, agentsCanonical)) {
		for _, op := range agentsSkillDrift(h, root, name) {
			if _, err := agentsSafeTarget(h, root, op.RelLabel); err != nil {
				return nil, err
			}
			ops = append(ops, op)
		}
	}
	return ops, nil
}

func agentsApplyMirror(h *Host, op MirrorOp) (string, error) {
	// Recheck after planning in case another build has replaced a directory with a link.
	target, err := agentsSafeTarget(h, op.Root, op.RelLabel)
	if err != nil {
		return "", err
	}
	v, err := func() (string, error) {
		if op.Source != nil {
			bytesValue, err := h.Fs.Read(*op.Source)
			if err != nil {
				return "", err
			}
			parent, err := rt.ParentPathIn(rt.HostFlavor(), target)
			if err != nil {
				parent = op.Root
			}
			if err := h.Fs.MakeDirAll(parent); err != nil {
				return "", err
			}
			if err := h.Fs.WriteAtomic(target, bytesValue); err != nil {
				return "", err
			}
			return "written", nil
		}
		if err := h.Fs.Remove(target); err != nil {
			return "", err
		}
		return "removed", nil
	}()
	if err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: failure.Path + ": " + gateMapError(failure.Kind)}
	}
	return v, nil
}

func agentsExecuteSkillMirrors(h *Host, ops []MirrorOp, dryRunValue bool) ([]AgentsStatus, error) {
	var statuses []AgentsStatus
	for _, op := range ops {
		var status string
		if dryRunValue {
			status = "would change"
		} else {
			v, err := agentsApplyMirror(h, op)
			if err != nil {
				return nil, err
			}
			status = v
		}
		statuses = append(statuses, AgentsStatus{File: op.RelLabel, Status: status})
	}
	return statuses, nil
}
