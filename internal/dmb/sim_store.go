package dmb

import (
	"encoding/hex"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type SimSource interface{ isSimSource() }

type SimSourceDisk struct{}
type SimSourceIndex struct{}
type SimSourceCommit struct{ Value string }

func (SimSourceDisk) isSimSource()   {}
func (SimSourceIndex) isSimSource()  {}
func (SimSourceCommit) isSimSource() {}

type SimError struct {
	Message string
	Fix     string
}

func (e SimError) Error() string { return rt.Failure("SimError", e) }

type SimStore struct {
	Value jsonx.Value
	Sha   string
}

type SimRaw struct {
	Sim    *[]byte
	Shards []rt.Tuple2[string, []byte]
}

func simPresent(h *Host, root string) bool {
	for _, rel := range []string{simRel, ".deepmodebot/sim"} {
		if rt.Try(h.Fs.Lstat(nativeJoin(root, rel))).Err == nil {
			return true
		}
	}
	return false
}

func simMain(h *Host, root string) string {
	if slices.Contains(rt.Split(rt.Replace(root, "\\", "/"), "/"), ".scratch") {
		return root
	}
	found := rulesGitBytes(h, root, []string{"rev-parse", "--path-format=absolute", "--git-common-dir"})
	if found == nil {
		return root
	}
	common := rt.Replace(rt.Trim(rt.Lossy(*found)), "\\", "/")
	if strings.HasSuffix(common, "/.git") {
		v, err := rt.ParentPath(common)
		if err != nil {
			v = root
		}
		return v
	}
	return root
}

func simOSMeta(name string) bool {
	switch name {
	case ".DS_Store", "desktop.ini", "Thumbs.db", ".gitkeep":
		return true
	default:
		return false
	}
}

func simDiskNames(h *Host, dir string) ([]string, error) {
	var names []string
	if dir == "" {
		return names, nil
	}
	v, _ := h.Fs.List(dir)
	for _, item := range v {
		name := item.Name
		if item.Kind == sys.KindSymlink {
			return nil, SimError{Message: "SIM shard " + name + " must not be a symlink.", Fix: "Use regular files."}
		}
		if item.Kind != sys.KindDir && simOSMeta(name) {
			continue
		}
		if item.Kind != sys.KindFile || !strings.HasSuffix(name, ".json") {
			return nil, SimError{
				Message: "Unexpected non-shard entry " + name + " under `" + simShards + "`.",
				Fix:     "Keep only top-level `<proposal_id>.json` shard files.",
			}
		}
		names = append(names, name)
	}
	rt.Sort(names)
	return names, nil
}

func simLinkedParent(h *Host, path string) bool {
	if cqSymlink(h, path) {
		return true
	}
	dir, err := rt.ParentPathIn(rt.HostFlavor(), path)
	if err != nil {
		return false
	}
	return cqSymlink(h, dir)
}

func simDiskRaw(h *Host, file, dir string) (SimRaw, error) {
	if simLinkedParent(h, file) {
		return SimRaw{}, SimError{Message: "SIM store or `.deepmodebot` directory must not be a symlink.", Fix: "Use regular directories and files."}
	}
	if !(dir == "") && simLinkedParent(h, dir) {
		return SimRaw{}, SimError{Message: "SIM shard directory must not be a symlink.", Fix: "Use regular directories."}
	}
	raw := SimRaw{}
	v, err := simDiskNames(h, dir)
	if err != nil {
		return SimRaw{}, err
	}
	for _, name := range v {
		data, err := h.Fs.Read(nativeJoin(dir, name))
		if err != nil {
			failure := err.(sys.IoError)
			return SimRaw{}, SimError{Message: "Cannot read SIM shard " + name + ": " + gateMapError(failure.Kind), Fix: simRestore}
		}
		raw.Shards = append(raw.Shards, rt.Tuple2[string, []byte]{A: name, B: data})
	}
	if result := rt.Try(h.Fs.Read(file)); result.Err == nil {
		raw.Sim = new(slices.Clone(result.Value))
	}
	return raw, nil
}

func simGitPaths(names []string) ([]string, error) {
	var paths []string
	prefixValue := simShards + "/"
	for _, path := range names {
		if !strings.HasPrefix(path, prefixValue) {
			return nil, SimError{Message: "Invalid SIM shard path " + path + ".", Fix: simRestore}
		}
		name := path[len(prefixValue):len(path)]
		if simOSMeta(name) {
			continue
		}
		if strings.Contains(name, "/") || !strings.HasSuffix(name, ".json") {
			return nil, SimError{
				Message: "Nested or non-JSON SIM shard " + path + " is forbidden.",
				Fix:     "Keep shards directly under `.deepmodebot/sim/shards/<proposal_id>.json`.",
			}
		}
		paths = append(paths, path)
	}
	rt.Sort(paths)
	return paths, nil
}

func simGitRaw(h *Host, root string, source SimSource) (SimRaw, error) {
	prefixValue := ":"
	var names []string
	switch kind := source.(type) {
	case SimSourceDisk:
		v, err := simDiskRaw(h, nativeJoin(root, simRel), nativeJoin(root, simShards))
		if err != nil {
			return SimRaw{}, err
		}
		return v, nil
	case SimSourceIndex:
		names = rulesGitList(h, root, []string{"ls-files", "-z", "--", simShards})
	case SimSourceCommit:
		if strings.HasPrefix(kind.Value, "-") || strings.Contains(kind.Value, "\n") || strings.Contains(kind.Value, "\r") || rulesGitBytes(h, root, []string{"rev-parse", "--verify", "--end-of-options", kind.Value}) == nil {
			return SimRaw{}, nil
		}
		prefixValue = kind.Value + ":"
		names = rulesGitList(h, root, []string{"ls-tree", "-r", "-z", "--name-only", kind.Value, "--", simShards})
	}
	paths := []string{simRel}
	v, err := simGitPaths(names)
	if err != nil {
		return SimRaw{}, err
	}
	for _, path := range v {
		paths = append(paths, path)
	}
	var blobs rt.Map[string, []byte]
	// Digest the exact Git bytes, including CRLF sequences.
	count := rulesReadBatch(h, root, paths, &blobs, prefixValue, false)
	end := len(paths)
	for i := count; i < end; i++ {
		if found := rulesGitBytes(h, root, []string{"cat-file", "blob", prefixValue + paths[i]}); found != nil {
			blobs.Insert(paths[i], slices.Clone(*found))
		}
	}
	raw := SimRaw{}
	v2, v3 := blobs.GetClone(simRel)
	if result := rt.TryOK(v2, v3, rt.NotFound{}); result.Err == nil {
		raw.Sim = new(slices.Clone(result.Value))
	}
	end2 := len(paths)
	for i := 1; i < end2; i++ {
		path2 := paths[i]
		data, ok := blobs.GetClone(path2)
		if !ok {
			return SimRaw{}, SimError{Message: "Cannot read SIM shard " + path2 + ".", Fix: simRestore}
		}
		raw.Shards = append(raw.Shards, rt.Tuple2[string, []byte]{A: path2[len(simShards)+1 : len(path2)], B: data})
	}
	return raw, nil
}

func simStoreJSON(data []byte, shard string) (jsonx.Value, error) {
	var label string
	if shard == "" {
		label = "Invalid JSON"
	} else {
		label = "Invalid JSON in SIM shard " + shard
	}
	text, err := rt.Text(data)
	if err != nil {
		return jsonx.Value{}, SimError{Message: label + ": invalid UTF-8", Fix: simRestore}
	}
	var doc jsonx.Value
	subject := rt.Try(jsonx.Parse(text))
	if subject.Err == nil {
		doc = subject.Value
	} else {
		bad := subject.Err.(jsonx.Bad)
		return jsonx.Value{}, SimError{Message: label + ": " + seoJSONError(text, bad), Fix: simRestore}
	}
	if shard == "" && !doc.IsObject() {
		return jsonx.Value{}, SimError{Message: "Invalid JSON: root must be an object", Fix: simRestore}
	}
	return doc, nil
}

func simShardAlias(aliases jsonx.Value, id string) string {
	if !aliases.IsObject() {
		return id
	}
	target := rt.Trim(id)
	var seen rt.Set[string]
	for seen.Insert(target) {
		v, _ := aliases.Get(target)
		found := v.AsString()
		if found == nil {
			break
		}
		target = rt.Trim(*found)
	}
	return target
}

func simShardIndex(problems []jsonx.Value, target, cause string) *int {
	var same *int
	for i := range len(problems) {
		var problem jsonx.Value = problems[i]
		if !problem.IsObject() {
			continue
		}
		v, _ := problem.Get("id")
		if rt.Equal(v.AsString(), new(target)) {
			return new(i)
		}
		if same == nil && !(cause == "") {
			v2, _ := problem.Get("name")
			if simCause(rt.Or(v2.AsString(), "")) == cause {
				same = new(i)
			}
		}
	}
	return same
}

func simStoreValue(encoded string) (jsonx.Value, error) {
	v, err := jsonx.Parse(encoded)
	if err != nil {
		return jsonx.Value{}, SimError{Message: "Cannot serialize merged SIM store.", Fix: simRestore}
	}
	return v, nil
}

func simShardValues(value jsonx.Value) []jsonx.Value {
	var values []jsonx.Value
	if value.IsList() {
		items := value.Items()
		for i := range len(items) {
			values = append(values, items[i])
		}
	}
	return values
}

func simAttachShard(problems *[]jsonx.Value, valid bool, aliases jsonx.Value, file string, bytesValue []byte) error {
	shard, err := simStoreJSON(bytesValue, file)
	if err != nil {
		return err
	}
	v, _ := shard.Get("schema_version")
	if !rt.Equal(v.AsInt64(), new(int64(1))) {
		return SimError{Message: "SIM shard " + file + " must have `schema_version: 1`.", Fix: simRestore}
	}
	var stem string
	if strings.HasSuffix(file, ".json") {
		stem = file[:len(file)-5]
	} else {
		stem = file
	}
	v2, _ := shard.Get("proposal_id")
	if !rt.Equal(v2.AsString(), new(stem)) {
		return SimError{Message: "SIM shard " + file + " `proposal_id` must match shard filename.", Fix: simRestore}
	}
	missing := SimError{Message: "SIM shard " + file + " needs string `problem_id` and `name`.", Fix: simRestore}
	v3, _ := shard.Get("problem_id")
	found := v3.AsString()
	if found == nil {
		return missing
	}
	v4, _ := shard.Get("name")
	found2 := v4.AsString()
	if found2 == nil {
		return missing
	}
	attempt, _ := shard.Get("attempt")
	if !attempt.IsObject() {
		return SimError{Message: "SIM shard " + file + " needs an `attempt` object.", Fix: simRestore}
	}
	if !valid {
		return SimError{Message: "SIM shard " + file + " cannot attach to a store without `problems`.", Fix: simRestore}
	}
	target := simShardAlias(aliases, *found)
	found3 := simShardIndex(*problems, target, simCause(*found2))
	var fields rt.Map[string, jsonx.Value]
	if found3 != nil {
		fields = decisionFields((*problems)[*found3])
	} else {
		fields.Insert("id", jsonx.String(target))
		fields.Insert("name", jsonx.String(simWs(*found2)))
		v5, _ := shard.Get("opened_round")
		fields.Insert("opened_round", v5)
	}
	v6, _ := fields.Get("attempts")
	attemptsValue := simShardValues(v6)
	attemptsValue = append(attemptsValue, attempt)
	v7, err := simStoreValue(jsonx.Encode(attemptsValue))
	if err != nil {
		return err
	}
	fields.Insert("attempts", v7)
	problem, err := simStoreValue(jsonx.Encode(fields))
	if err != nil {
		return err
	}
	if found3 != nil {
		(*problems)[*found3] = problem
	} else {
		*problems = append(*problems, problem)
	}
	return nil
}

func simFoldRaw(raw SimRaw) (*SimStore, error) {
	if raw.Sim == nil && len(raw.Shards) == 0 {
		return nil, nil
	}
	value := simEmpty(jsonx.Value{})
	var digest strings.Builder
	digest.WriteString("empty")
	if raw.Sim != nil {
		v, err := simStoreJSON(*raw.Sim, "")
		if err != nil {
			return nil, err
		}
		value = v
		digest.Reset()
		digest.WriteString(hex.EncodeToString(rt.SHA256(*raw.Sim)))
	}
	if len(raw.Shards) == 0 {
		return new(SimStore{Value: value, Sha: digest.String()}), nil
	}
	base, _ := value.Get("problems")
	problems := simShardValues(base)
	aliases, _ := value.Get("aliases")
	for _, item := range raw.Shards {
		if err := simAttachShard(&problems, base.IsList(), aliases, item.A, item.B); err != nil {
			return nil, err
		}
		digest.WriteString("\n" + item.A + ":" + hex.EncodeToString(rt.SHA256(item.B)))
	}
	fields := decisionFields(value)
	v2, err := simStoreValue(jsonx.Encode(problems))
	if err != nil {
		return nil, err
	}
	fields.Insert("problems", v2)
	v3, err := simStoreValue(jsonx.Encode(fields))
	if err != nil {
		return nil, err
	}
	return new(SimStore{Value: v3, Sha: hex.EncodeToString(rt.SHA256([]byte(digest.String())))}), nil
}

func simLoad(h *Host, root string, source SimSource) (*SimStore, error) {
	v, err := simGitRaw(h, root, source)
	if err != nil {
		return nil, err
	}
	v2, err := simFoldRaw(v)
	if err != nil {
		return nil, err
	}
	return v2, nil
}
