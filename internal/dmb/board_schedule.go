package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func boardDependenciesReady(dependencies, done rt.Set[int]) bool {
	for _, dep := range dependencies.Items() {
		if !done.Has(dep) {
			return false
		}
	}
	return true
}

func boardBatch(plan BoardPlan, done rt.Set[int], jobs int) []int {
	var batch []int
	var used rt.Set[string]
	for _, index := range plan.Order {
		if done.Has(index) {
			continue
		}
		task := plan.Tasks[index]
		if !boardDependenciesReady(task.Dependencies, done) {
			continue
		}
		if task.Exclusive {
			if len(batch) == 0 {
				batch = append(batch, index)
			}
			break
		}
		var conflict bool
		found := false
		for _, resource := range task.Resources.Items() {
			if used.Has(resource) {
				conflict = true
				found = true
				break
			}
		}
		if !found {
			conflict = false
		}
		if conflict {
			continue
		}
		for _, resource2 := range task.Resources.Items() {
			used.Insert(resource2)
		}
		batch = append(batch, index)
		if len(batch) >= jobs {
			break
		}
	}
	return batch
}

func boardPrerequisiteOK(plan BoardPlan, dep int, testProof bool, cache BoardCache) bool {
	found := cache.Results.Lookup(plan.Tasks[dep].Command)
	if found == nil {
		return false
	}
	return found.A == 0 && (!testProof || boardTestOutputPassed(found.B))
}

func boardCanRun(plan BoardPlan, index int, cache BoardCache) bool {
	task := plan.Tasks[index]
	for _, dep := range task.RequireSuccess.Items() {
		if !boardPrerequisiteOK(plan, dep, false, cache) {
			return false
		}
	}
	for _, chain := range task.Consumers {
		var pass bool
		found := false
		for _, item := range chain {
			if !boardPrerequisiteOK(plan, item.A, item.B, cache) {
				pass = false
				found = true
				break
			}
		}
		if !found {
			pass = true
		}
		if pass {
			return true
		}
	}
	return false
}

func boardRunBatch(h *Host, root string, commands []string, timeout int) []rt.Tuple2[int32, string] {
	if len(commands) == 0 {
		return []rt.Tuple2[int32, string]{}
	}
	if len(commands) == 1 {
		v, v2 := boardProcess(h, root, commands[0], timeout)
		return []rt.Tuple2[int32, string]{rt.Tuple2[int32, string]{A: v, B: v2}}
	}
	// Resolve the environment on the owning thread before starting read-only workers.
	var prepared []sys.Command
	for _, text := range commands {
		prepared = append(prepared, boardShell(h, root, text))
	}
	return rt.ParMap2(h.Tasks, prepared, func(cmd sys.Command) (int32, string) { return boardExecuteShell(h, cmd, timeout) })
}

func boardInputsMatch(snapshotValue BoardSnapshot, tree string, rows []BoardSpec) bool {
	if len(rows) == 0 {
		return snapshotValue.Tree == tree
	}
	for _, row := range rows {
		if boardStamp(snapshotValue, row) != row.CurrentProofSha {
			return false
		}
	}
	return true
}

func boardCheckTree(h *Host, root, tree string, rows []BoardSpec) error {
	if !boardInputsMatch(boardSnapshot(h, root, true), tree, rows) {
		return DbError{Message: "tree changed during proof execution; evidence discarded"}
	}
	return nil
}

func boardSchedule(h *Host, root string, rows []BoardSpec, options BoardOptions, tree string) (BoardCache, error) {
	plan, err := boardPlan(rows, options.Declarations)
	if err != nil {
		return BoardCache{}, err
	}
	cache := BoardCache{Requested: plan.Requested, Cached: true}
	captured := 0
	var done rt.Set[int]
	for done.Len() < len(plan.Tasks) {
		if err := boardCheckTree(h, root, tree, rows); err != nil {
			return BoardCache{}, err
		}
		ready := boardBatch(plan, done, options.Jobs)
		if len(ready) == 0 {
			return BoardCache{}, DbError{Message: "proof dependency scheduler made no progress"}
		}
		var batch []int
		var commands []string
		for _, index := range ready {
			command := plan.Tasks[index].Command
			if boardCanRun(plan, index, cache) {
				batch = append(batch, index)
				commands = append(commands, command)
			} else {
				done.Insert(index)
				cache.Results.Insert(command, rt.Tuple2[int32, string]{A: 125, B: "proof prerequisite failed; command not executed"})
			}
		}
		results := boardRunBatch(h, root, commands, options.Timeout)
		if err := boardCheckTree(h, root, tree, rows); err != nil {
			return BoardCache{}, err
		}
		for i := range len(batch) {
			pair := results[i]
			code, output := pair.A, pair.B
			captured += len(output)
			if captured > 134217728 {
				return BoardCache{}, DbError{Message: "proof output cache exceeded 128 MiB; reduce captured proof output"}
			}
			done.Insert(batch[i])
			cache.Results.Insert(commands[i], rt.Tuple2[int32, string]{A: code, B: output})
		}
	}
	return cache, nil
}
