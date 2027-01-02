package dmb

import (
	"hash/crc32"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func impactRefChar(b byte) bool {
	return rewardWord(b) || b == 45 || b == 46 || b >= 128
}

func impactRelativeSkill(source string, parts []string) string {
	stack := rt.Split(source, "/")
	_, _ = rt.Pop(&stack)
	for _, part := range parts {
		if part == "." {
			continue
		}
		if part == ".." {
			if _, ok2 := rt.Pop(&stack); !ok2 {
				return ""
			}
		} else {
			stack = append(stack, part)
		}
	}
	v, _ := rt.At(stack, 0)
	return v
}

func impactPathRefs(path, source string, names []string, found *[]string) {
	parts := rt.Split(path, "/")
	for i := range len(parts) - 1 {
		if parts[i+1] != "SKILL.md" && (i == 0 || parts[i-1] != "skills") {
			continue
		}
		name := parts[i]
		if slices.Contains(names, name) && !slices.Contains(*found, name) {
			*found = append(*found, name)
		}
	}
	if source == "" {
		return
	}
	root := impactRelativeSkill(source, parts)
	if slices.Contains(names, root) && !slices.Contains(*found, root) {
		*found = append(*found, root)
	}
}

func impactUriRef(body string, first int, names []string, found *[]string) int {
	i := first
	for i < len(body) && impactRefChar(body[i]) {
		i++
	}
	end := i
	for end > first && body[end-1] == 46 {
		end--
	}
	name := body[first:end]
	if end > first && rt.IsASCIIAlnum(body[first]) && slices.Contains(names, name) && !slices.Contains(*found, name) {
		*found = append(*found, name)
	}
	return i
}

func impactPathEnd(bytesValue []byte, slash int) int {
	i := slash
	for i+1 < len(bytesValue) && bytesValue[i] == 47 && impactRefChar(bytesValue[i+1]) {
		i++
		for i < len(bytesValue) && impactRefChar(bytesValue[i]) {
			i++
		}
	}
	return i
}

// Scan maximal path components separately from skill:// URIs. Unknown targets
// are external to the pinned tree and cannot be retired by this experiment.
func impactFindRefs(body, source string, names []string, found *[]string) {
	bytesValue := []byte(body)
	i := 0
	for i < len(bytesValue) {
		if !impactRefChar(bytesValue[i]) {
			i++
			continue
		}
		start := i
		for i < len(bytesValue) && impactRefChar(bytesValue[i]) {
			i++
		}
		if strings.HasSuffix(body[start:i], "skill") && (i-start == 5 || bytesValue[i-6] == 46) && strings.HasPrefix(body[i:len(body)], "://") {
			i = impactUriRef(body, i+3, names, found)
			continue
		}
		slash := i
		i = impactPathEnd(bytesValue, slash)
		if i > slash {
			impactPathRefs(body[start:i], source, names, found)
		}
	}
}

func impactDependencies(source OutcomeSkills) (rt.Map[string, []string], error) {
	entries, err := outcomeSkillIndex(source.Archive, source.Prefix)
	if err != nil {
		return rt.Map[string, []string]{}, err
	}
	var inventory rt.Map[string, string]
	for _, item := range entries {
		inventory.Insert(item.A, "")
	}
	names := outcomeSetupNames(inventory)
	var graph rt.Map[string, []string]
	var command []string
	impactFindRefs(source.Command, "", names, &command)
	rt.Sort(command)
	graph.Insert("<command>", command)
	for _, name := range names {
		graph.Insert(name, []string{})
	}
	for _, item2 := range entries {
		owner := rt.SplitN(item2.A, "/", 2)[0]
		if !slices.Contains(names, owner) {
			continue
		}
		// outcome_snapshot requests uncompressed Git ZIPs (-0).
		data := source.Archive[item2.B.Start : item2.B.Start+item2.B.Compressed]
		if item2.B.Method != 0 || len(data) != item2.B.Size || crc32.ChecksumIEEE(data) != item2.B.Crc {
			return rt.Map[string, []string]{}, zipInvalid()
		}
		body, err := rt.Text(data)
		if err != nil {
			continue
		}
		var found []string
		impactFindRefs(body, item2.A, names, &found)
		targets, _ := graph.GetClone(owner)
		for _, target := range found {
			if target != owner && !slices.Contains(targets, target) {
				targets = append(targets, target)
			}
		}
		rt.Sort(targets)
		graph.Insert(owner, targets)
	}
	return graph, nil
}

func impactRetirement(graph rt.Map[string, []string], name string) error {
	if name == "<command>" || !graph.Has(name) {
		return UsageError{Message: "unknown skill: " + name}
	}
	if name == "deepmodebot" {
		return UsageError{Message: "deepmodebot is required and cannot be retired"}
	}
	sources := slices.Clone(graph.Keys())
	rt.Sort(sources)
	for _, source := range sources {
		if source == name {
			continue
		}
		queue := []string{source}
		var paths rt.Map[string, string]
		paths.Insert(source, source)
		i := 0
		for i < len(queue) {
			node := queue[i]
			i++
			path, _ := paths.Get(node)
			v, _ := graph.GetClone(node)
			for _, target := range v {
				if target == name {
					return UsageError{Message: "skill is required: " + path + " -> " + name}
				}
				if paths.Has(target) {
					continue
				}
				paths.Insert(target, path+" -> "+target)
				queue = append(queue, target)
			}
		}
	}
	return nil
}

func impactInspect(h *Host, root string, args []string) (jsonx.Value, error) {
	options, err := impactOptions(slices.Clone(args[1:len(args)]))
	if err != nil {
		return jsonx.Value{}, err
	}
	reference, _ := options.Get("--ref")
	if args[1] == "preview" {
		v, err := outcomeSnapshot(h, root, reference, true)
		if err != nil {
			return jsonx.Value{}, err
		}
		v2, _ := options.Get("--skill")
		v3, err := impactCompression(v, v2)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v3, nil
	}
	snapshotValue, err := outcomeSnapshot(h, root, reference, false)
	if err != nil {
		return jsonx.Value{}, err
	}
	graph, err := impactDependencies(snapshotValue)
	if err != nil {
		return jsonx.Value{}, err
	}
	var dependencies rt.Map[string, jsonx.Value]
	for _, key := range graph.Keys() {
		v4, _ := graph.GetClone(key)
		dependencies.Insert(key, outcomeModelList(v4))
	}
	result := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "ref", B: cockpitStr(snapshotValue.Commit)}, rt.Tuple2[string, jsonx.Value]{A: "dependencies", B: rulesObj(dependencies)}})
	v4, v5 := options.Get("--skill")
	if result2 := rt.TryOK(v4, v5, rt.NotFound{}); result2.Err == nil {
		var check jsonx.Value
		subject := rt.TryUnit(impactRetirement(graph, result2.Value))
		if subject.Err == nil {
			check = cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "allowed", B: jsonx.Bool(true)}})
		} else if subject.Err != nil {
			if failure, ok2 := subject.Err.(UsageError); ok2 {
				check = cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "allowed", B: jsonx.Bool(false)}, rt.Tuple2[string, jsonx.Value]{A: "reason", B: cockpitStr(failure.Message)}})
			}
		}
		result = tourPut(result, "retirement", check)
	}
	return result, nil
}
