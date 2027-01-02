package dmb

import (
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type BoardTask struct {
	Command        string
	Dependencies   rt.Set[int]
	RequireSuccess rt.Set[int]
	Consumers      [][]rt.Tuple2[int, bool]
	Resources      rt.Set[string]
	Exclusive      bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *BoardTask) SetDefaults() {
	v.Exclusive = true
}

type BoardPlan struct {
	Tasks     []BoardTask
	Indices   rt.Map[string, int]
	Order     []int
	Requested int
}

// One process can supply evidence for many specifications. Keep each consumer's
// prerequisite chain separate, including whether it requires passing tests.
func boardConsume(plan *BoardPlan, command string, testProof bool, prior *[]rt.Tuple2[int, bool]) error {
	if _, err := boardValidateCmd(command); err != nil {
		return err
	}
	plan.Requested++
	index, ok := plan.Indices.Get(command)
	if !ok {
		next := len(plan.Tasks)
		plan.Tasks = append(plan.Tasks, BoardTask{Command: command, Exclusive: true})
		plan.Indices.Insert(command, next)
		index = next
	}
	if !(len(*prior) == 0) {
		pair := (*prior)[len(*prior)-1]
		previous, _ := pair.A, pair.B
		plan.Tasks[index].Dependencies.Insert(previous)
	}
	plan.Tasks[index].Consumers = append(plan.Tasks[index].Consumers, slices.Clone(*prior))
	*prior = append(*prior, rt.Tuple2[int, bool]{A: index, B: testProof})
	return nil
}

func boardPlanRow(plan *BoardPlan, row BoardSpec) error {
	checks, err := jsonx.Decode[[]BoardCheck](row.Subchecks.Encode())
	if err != nil {
		return DbError{Message: "invalid subchecks for " + row.ID}
	}
	var unique rt.Set[string]
	unique.Insert(row.ProofCmd)
	for _, check := range checks {
		if !unique.Insert(check.ProofCmd) {
			return DbError{Message: "duplicate proof for subcheck " + check.ID}
		}
	}
	var prior []rt.Tuple2[int, bool]
	for _, check2 := range checks {
		if err := boardConsume(plan, check2.ProofCmd, check2.ProofKind == "test", &prior); err != nil {
			return err
		}
	}
	if row.ProofKind == "cmd" || row.ProofKind == "test" {
		if err := boardConsume(plan, row.ProofCmd, row.ProofKind == "test", &prior); err != nil {
			return err
		}
	}
	return nil
}

func boardApplyPolicy(plan *BoardPlan, declarations []BoardDeclaration) error {
	var declared rt.Set[int]
	for _, policy := range declarations {
		index, ok := plan.Indices.Get(policy.Command)
		if !ok {
			return DbError{Message: "execution plan references unknown command " + jsonx.Encode(policy.Command)}
		}
		if !declared.Insert(index) {
			return DbError{Message: "duplicate execution plan command"}
		}
		plan.Tasks[index].Exclusive = policy.Effect != "read-only"
		for _, resource := range policy.Resources {
			if rt.Trim(resource) == "" {
				return DbError{Message: "empty execution resource"}
			}
			plan.Tasks[index].Resources.Insert(rt.AsciiLower(rt.Trim(resource)))
		}
		for _, command := range policy.DependsOn {
			dep, ok2 := plan.Indices.Get(command)
			if !ok2 {
				return DbError{Message: "unknown proof dependency " + jsonx.Encode(command)}
			}
			plan.Tasks[index].Dependencies.Insert(dep)
			plan.Tasks[index].RequireSuccess.Insert(dep)
		}
	}
	return nil
}

func boardPlanOrder(plan *BoardPlan) error {
	count := len(plan.Tasks)
	var incoming []int
	var successors [][]int
	ready := rt.Heap[int]{}
	for range count {
		successors = append(successors, []int{})
	}
	for i := range count {
		deps := plan.Tasks[i].Dependencies.Items()
		incoming = append(incoming, len(deps))
		// Reverse the index priority so ties follow first request order.
		if len(deps) == 0 {
			ready.Push(count - i)
		}
		for _, dep := range deps {
			successors[dep] = append(successors[dep], i)
		}
	}
	for {
		found := ready.Pop()
		if found == nil {
			break
		}
		index := count - *found
		plan.Order = append(plan.Order, index)
		for _, next := range successors[index] {
			incoming[next]--
			if incoming[next] == 0 {
				ready.Push(count - next)
			}
		}
	}
	if len(plan.Order) != count {
		return DbError{Message: "cyclic proof dependencies or incompatible execution ordering"}
	}
	var previous *int
	var readers []int
	for _, index2 := range plan.Order {
		if previous != nil {
			dep := *previous
			plan.Tasks[index2].Dependencies.Insert(dep)
		}
		if plan.Tasks[index2].Exclusive {
			for _, reader := range readers {
				plan.Tasks[index2].Dependencies.Insert(reader)
			}
			readers = readers[:0]
			previous = new(index2)
		} else {
			readers = append(readers, index2)
		}
	}
	return nil
}

func boardPlan(rows []BoardSpec, declarations []BoardDeclaration) (BoardPlan, error) {
	plan := BoardPlan{}
	for _, row := range rows {
		if err := boardPlanRow(&plan, row); err != nil {
			return BoardPlan{}, err
		}
	}
	if err := boardApplyPolicy(&plan, declarations); err != nil {
		return BoardPlan{}, err
	}
	if err := boardPlanOrder(&plan); err != nil {
		return BoardPlan{}, err
	}
	return plan, nil
}
