package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type GradeAndStage struct {
	SuppliedSkills []string
	Oracle         jsonx.Value
	Transcript     BlindedTranscript
}

func freezeCanonical(h *Host, path string) (string, error) {
	v, err := h.Fs.Resolve(path)
	if err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: path + ": " + gateMapError(failure.Kind)}
	}
	return stripWinNamespace(v), nil
}

func freezeProject(h *Host, root, directory string) (string, error) {
	var v string
	if rt.IsAbsolute(directory) {
		v = directory
	} else {
		v = nativeJoin(root, directory)
	}
	project, err := freezeCanonical(h, v)
	if err != nil {
		return "", err
	}
	ok := !wsIsDir(h, project)
	if !ok {
		v2, _ := inside(h, project, root)
		ok = !v2
	}
	if ok {
		return "", UsageError{Message: "test project must be a directory within the repository"}
	}
	return project, nil
}

func freezeNewDir(h *Host, path string) error {
	if err := h.Fs.CreateDirMode(path, 448); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: path + ": " + gateMapError(failure.Kind)}
	}
	return nil
}

func freezeTemp(h *Host, parent, prefixValue string) (string, error) {
	pid, seed := h.Fs.TempSeed(prefixValue)
	for i := range 64 {
		path := nativeJoin(parent, prefixValue+"-"+strconv.Itoa(int(pid))+"-"+strconv.Itoa(seed)+"-"+strconv.Itoa(i))
		if err := h.Fs.CreateDirMode(path, 448); err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.Exists {
				continue
			}
			if failure2, ok2 := err.(sys.IoError); ok2 {
				return "", UsageError{Message: path + ": " + gateMapError(failure2.Kind)}
			}
		}
		return path, nil
	}
	return "", UsageError{Message: "cannot allocate temporary directory in " + parent}
}

func freezeWork(h *Host, root, prefixValue string) (string, error) {
	scratch, err := workflowInside(h, root, ".scratch")
	if err != nil {
		return "", err
	}
	if err := f2pMkdir(h, scratch); err != nil {
		return "", err
	}
	v, err := freezeTemp(h, scratch, prefixValue)
	if err != nil {
		return "", err
	}
	return v, nil
}

func freezeEntries(h *Host, dir string) ([]sys.DirEntry, error) {
	v, err := h.Fs.List(dir)
	if err != nil {
		failure := err.(sys.IoError)
		return nil, UsageError{Message: dir + ": " + gateMapError(failure.Kind)}
	}
	return v, nil
}

type FreezeEntry struct {
	Path      string
	Name      string
	Directory bool
}

func freezeWalk(h *Host, root string, all bool) ([]FreezeEntry, error) {
	if !wsIsDir(h, root) {
		return nil, UsageError{Message: "missing directory: " + root}
	}
	var entries []FreezeEntry
	dirs := []string{""}
	for !(len(dirs) == 0) {
		prefixValue, ok := rt.Pop(&dirs)
		if !ok {
			break
		}
		dir, err := workflowInside(h, root, prefixValue)
		if err != nil {
			return nil, err
		}
		v, err := freezeEntries(h, dir)
		if err != nil {
			return nil, err
		}
		for _, entry := range v {
			if !all && ciIn([]string{".git", ".omp", ".scratch", ".worktrees", "node_modules"}, entry.Name) {
				continue
			}
			var name string
			if prefixValue == "" {
				name = entry.Name
			} else {
				name = prefixValue + "/" + entry.Name
			}
			path, err := workflowInside(h, root, name)
			if err != nil {
				return nil, err
			}
			info, err := h.Fs.Lstat(path)
			if err != nil {
				failure := err.(sys.IoError)
				return nil, UsageError{Message: path + ": " + gateMapError(failure.Kind)}
			}
			if info.Kind == sys.KindDir {
				dirs = append(dirs, name)
			} else if info.Kind != sys.KindFile {
				return nil, UsageError{Message: "unsupported file: " + name}
			}
			entries = append(entries, FreezeEntry{Path: path, Name: name, Directory: info.Kind == sys.KindDir})
		}
	}
	return entries, nil
}

func freezeCopy(h *Host, source, dest string, all bool) error {
	if err := f2pMkdir(h, dest); err != nil {
		return err
	}
	v, err := freezeWalk(h, source, all)
	if err != nil {
		return err
	}
	for _, entry := range v {
		target, err := workflowInside(h, dest, entry.Name)
		if err != nil {
			return err
		}
		if entry.Directory {
			if err := f2pMkdir(h, target); err != nil {
				return err
			}
			continue
		}
		if _, err := h.Fs.CopyFileWith(entry.Path, target, sys.CopyOptions{}); err != nil {
			failure := err.(sys.IoError)
			return UsageError{Message: target + ": " + gateMapError(failure.Kind)}
		}
	}
	return nil
}

func outcomeCopyTree(h *Host, source, dest string) error {
	if err := freezeCopy(h, source, dest, false); err != nil {
		return err
	}
	return nil
}

func outcomeCopyJudgePack(h *Host, source, dest string) error {
	if err := freezeCopy(h, source, dest, true); err != nil {
		return err
	}
	return nil
}

func outcomeIsSpec(name string) bool {
	js := strings.HasSuffix(name, ".js") || strings.HasSuffix(name, ".mjs") || strings.HasSuffix(name, ".cjs")
	return js && (strings.HasPrefix(name, "spec/") || strings.HasPrefix(name, "test/") || strings.HasPrefix(name, "tests/") || strings.Contains(name, ".spec.") || strings.Contains(name, ".test."))
}

func freezeRead(h *Host, path string, strict bool) (string, error) {
	data, err := h.Fs.Read(path)
	if err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: path + ": " + gateMapError(failure.Kind)}
	}
	var text string
	if strict {
		v, err := rt.Text(data)
		if err != nil {
			return "", UsageError{Message: path + ": invalid UTF-8"}
		}
		text = v
	} else {
		text = rt.Lossy(data)
	}
	return rt.Replace(rt.Replace(text, "\r\n", "\n"), "\r", "\n"), nil
}

func freezeFiles(h *Host, root string, specs bool) (rt.Map[string, string], error) {
	var files rt.Map[string, string]
	v, err := freezeWalk(h, root, false)
	if err != nil {
		return rt.Map[string, string]{}, err
	}
	for _, entry := range v {
		if entry.Directory || specs && !outcomeIsSpec(entry.Name) {
			continue
		}
		v2, err := freezeRead(h, entry.Path, specs)
		if err != nil {
			return rt.Map[string, string]{}, err
		}
		files.Insert(entry.Name, v2)
	}
	return files, nil
}

func freezeSnapshot(h *Host, root, directory string) (rt.Map[string, string], error) {
	v, err := freezeProject(h, root, directory)
	if err != nil {
		return rt.Map[string, string]{}, err
	}
	v2, err := freezeFiles(h, v, false)
	if err != nil {
		return rt.Map[string, string]{}, err
	}
	return v2, nil
}

func outcomeSnapshotCommand(h *Host, root string, args []string) (string, error) {
	if len(args) != 1 {
		return "", UsageError{Message: "expected PROJECT_DIRECTORY"}
	}
	v, err := freezeSnapshot(h, root, args[0])
	if err != nil {
		return "", err
	}
	data, err := jsonx.Parse(jsonx.Encode(v))
	if err != nil {
		data = jsonx.Value{}
	}
	return orderedJSON(data), nil
}

func freezeCandidate(h *Host, source, dest string, supplied []string) error {
	skills, err := workflowInside(h, source, ".omp/skills")
	if err != nil {
		return err
	}
	if err := freezeNewDir(h, dest); err != nil {
		return err
	}
	if err := outcomeCopyTree(h, source, dest); err != nil {
		return err
	}
	if !wsIsDir(h, skills) {
		return nil
	}
	v, err := freezeEntries(h, skills)
	if err != nil {
		return err
	}
	for _, entry := range v {
		if entry.Kind != sys.KindDir || slices.Contains(supplied, entry.Name) {
			continue
		}
		from, err := workflowInside(h, skills, entry.Name)
		if err != nil {
			return err
		}
		to, err := workflowInside(h, dest, ".omp/skills/"+entry.Name)
		if err != nil {
			return err
		}
		if err := outcomeCopyTree(h, from, to); err != nil {
			return err
		}
	}
	return nil
}

type PackArtifacts struct {
	Reply   string `json:"reply,required"`
	Actions string `json:"actions,required"`
	Patch   string `json:"patch,required"`
}

func freezeStage(h *Host, source, target string, supplied []string, artifacts PackArtifacts) error {
	v, _ := h.Fs.Exists(target)
	if v {
		return UsageError{Message: "candidate pack already exists: " + target}
	}
	pack, err := rt.ParentPathIn(rt.HostFlavor(), target)
	if err != nil {
		return UsageError{Message: "missing review pack"}
	}
	staging, err := freezeTemp(h, pack, "candidate")
	if err != nil {
		return err
	}
	defer func() {
		_ = h.Fs.RemoveTree(staging)
	}()
	if err := freezeCandidate(h, source, nativeJoin(staging, "repo"), supplied); err != nil {
		return err
	}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "reply.md", B: artifacts.Reply}, rt.Tuple2[string, string]{A: "actions.txt", B: artifacts.Actions}, rt.Tuple2[string, string]{A: "diff.patch", B: artifacts.Patch}} {
		if err := workflowWriteNew(h, nativeJoin(staging, item.A), []byte(workflowLocalText(item.B))); err != nil {
			return err
		}
	}
	if err := h.Fs.Rename(staging, target); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: target + ": " + gateMapError(failure.Kind)}
	}
	return nil
}

func freezeDeliverable(h *Host, root string, sourceDir, destination string, supplied []string, artifacts *PackArtifacts) error {
	source, err := freezeProject(h, root, sourceDir)
	if err != nil {
		return err
	}
	var dest string
	if rt.IsAbsolute(destination) {
		dest = destination
	} else {
		dest = nativeJoin(root, destination)
	}
	parent, err := rt.ParentPathIn(rt.HostFlavor(), dest)
	if err != nil {
		return UsageError{Message: "missing pack parent"}
	}
	v, err := workflowInside(h, root, ".scratch")
	if err != nil {
		return err
	}
	scratch, err := freezeCanonical(h, v)
	if err != nil {
		return err
	}
	found := fenceRelative(root, parent)
	if found == nil {
		return UsageError{Message: "pack must stay inside .scratch"}
	}
	v2, err := workflowInside(h, root, *found)
	if err != nil {
		return err
	}
	target := wsReal(h, v2)
	v3, _ := inside(h, target, scratch)
	ok := !v3
	if !ok {
		v4, err := inside(h, target, source)
		if err != nil {
			v4 = true
		}
		ok = v4
	}
	if ok {
		return UsageError{Message: "pack must stay inside .scratch and outside the candidate"}
	}
	name, err := rt.FileNameIn(rt.HostFlavor(), dest)
	if err != nil {
		return UsageError{Message: "missing pack directory name"}
	}
	if artifacts != nil {
		if name != "repo" {
			return UsageError{Message: "candidate artifacts require a repo destination"}
		}
		if err := freezeStage(h, source, target, supplied, *artifacts); err != nil {
			return err
		}
		return nil
	}
	if err := f2pMkdir(h, target); err != nil {
		return err
	}
	v5, err := workflowInside(h, target, name)
	if err != nil {
		return err
	}
	if err := freezeCandidate(h, source, v5, supplied); err != nil {
		return err
	}
	return nil
}

func outcomeCopyDeliverableCommand(h *Host, root string, args []string) error {
	v, _ := rt.At(args, 0)
	withArtifacts := v == "--with-artifacts"
	var artifacts *PackArtifacts
	start := 0
	if withArtifacts {
		v2, err := controlPacket(h)
		if err != nil {
			return err
		}
		raw := v2.Encode()
		v3, err := jsonx.Decode[PackArtifacts](raw)
		if err != nil {
			bad := err.(jsonx.Bad)
			return UsageError{Message: "invalid candidate artifacts: " + guardJSONError(raw, bad)}
		}
		artifacts = new(v3)
		start = 1
	}
	if len(args) < start+2 {
		return UsageError{Message: "expected SOURCE DESTINATION [SUPPLIED_SKILL ...]"}
	}
	if err := freezeDeliverable(h, root, args[start], args[start+1], slices.Clone(args[(start+2):len(args)]), artifacts); err != nil {
		return err
	}
	return nil
}
