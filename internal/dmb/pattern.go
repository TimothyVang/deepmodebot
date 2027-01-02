package dmb

import (
	"math"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// The memory policy uses a fixed subset of regular expressions. Parse only
// trusted rule literals, never project text. Compile to a Thompson machine.
type Op int

const (
	OpConsume Op = iota
	OpStart
	OpEnd
	OpBoundary
	OpChoice
	OpMark
	OpAccept
)

var opNames = [...]string{"Consume", "Start", "End", "Boundary", "Choice", "Mark", "Accept"}

func (v Op) String() string      { return "Op." + opNames[v] }
func (v Op) EnumNames() []string { return opNames[:] }

type Range struct {
	Low  uint32
	High uint32
}

type Atom struct {
	Ranges   []Range
	Negate   bool
	Word     bool
	Space    bool
	Nonspace bool
}

type Node struct {
	Op       Op
	Value    int
	Children []int
	Min      int
	Max      int
	Lazy     bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *Node) SetDefaults() {
	v.Min = 1
	v.Max = 1
}

type Parser struct {
	Source string
	Pos    int
	Groups int
	Nodes  []Node
	Atoms  []Atom
}

func peek(p Parser) byte {
	if p.Pos == len(p.Source) {
		return 0
	}
	return p.Source[p.Pos]
}

func eat(p *Parser, token byte) bool {
	if peek(*p) != token {
		return false
	}
	p.Pos++
	return true
}

func decimal(p *Parser) int {
	value := 0
	first := p.Pos
	for peek(*p) >= 48 && peek(*p) <= 57 {
		value = value*10 + int(peek(*p)) - 48
		p.Pos++
	}
	if !(p.Pos > first) {
		panic("assert failed: !(p.Pos > first)")
	}
	return value
}

func classItem(p *Parser, atom *Atom) *uint32 {
	if eat(p, 92) {
		escaped := peek(*p)
		p.Pos++
		switch escaped {
		case 119:
			atom.Word = true
			return nil
		case 115:
			atom.Space = true
			return nil
		case 83:
			atom.Nonspace = true
			return nil
		case 100:
			atom.Ranges = append(atom.Ranges, Range{Low: 48, High: 57})
			return nil
		case 110:
			return new(uint32(10))
		case 114:
			return new(uint32(13))
		case 116:
			return new(uint32(9))
		case 117:
			return classBracedCode(p)
		default:
			return new(uint32(escaped))
		}
	}
	d := rt.DecodeChar(p.Source, p.Pos)
	p.Pos += d.Len
	return new(d.C)
}

func classBracedCode(p *Parser) *uint32 {
	if !eat(p, 123) {
		panic("assert failed: !eat(p, 123)")
	}
	var code uint32
	for !eat(p, 125) {
		found := rt.HexNibble(peek(*p))
		if found == nil {
			if !false {
				panic("assert failed: !false")
			}
			return nil
		}
		code = code*16 + uint32(*found)
		p.Pos++
	}
	return new(code)
}

func parseClass(p *Parser, atom *Atom) {
	bracket := eat(p, 91)
	atom.Negate = bracket && eat(p, 94)
	for {
		if found := classItem(p, atom); found != nil {
			high := *found
			if bracket && peek(*p) == 45 && p.Source[p.Pos+1] != 93 {
				p.Pos++
				high = rt.Or(classItem(p, atom), *found)
			}
			atom.Ranges = append(atom.Ranges, Range{Low: *found, High: high})
		}
		if !bracket || eat(p, 93) {
			break
		}
	}
}

func parseAtom(p *Parser) Node {
	if eat(p, 40) {
		group := 0
		if eat(p, 63) {
			if !eat(p, 58) {
				panic("assert failed: !eat(p, 58)")
			}
		} else {
			p.Groups++
			group = p.Groups
		}
		inner := parseExpression(p)
		if !eat(p, 41) {
			panic("assert failed: !eat(p, 41)")
		}
		return Node{Op: OpMark, Value: group, Children: []int{inner}, Min: 1, Max: 1}
	}
	if eat(p, 94) {
		return Node{Op: OpStart, Min: 1, Max: 1}
	}
	if eat(p, 36) {
		return Node{Op: OpEnd, Min: 1, Max: 1}
	}
	if peek(*p) == 92 && p.Source[p.Pos+1] == 98 {
		p.Pos += 2
		return Node{Op: OpBoundary, Min: 1, Max: 1}
	}
	atom := Atom{}
	if eat(p, 46) {
		atom.Negate = true
		atom.Ranges = append(atom.Ranges, Range{Low: 10, High: 10})
	} else {
		parseClass(p, &atom)
	}
	p.Atoms = append(p.Atoms, atom)
	return Node{Op: OpConsume, Value: len(p.Atoms) - 1, Min: 1, Max: 1}
}

func addNode(p *Parser, node Node) int {
	p.Nodes = append(p.Nodes, rt.Clone(node))
	return len(p.Nodes) - 1
}

func parseRepetition(p *Parser) Node {
	node := parseAtom(p)
	if eat(p, 42) {
		node.Min = 0
		node.Max = math.MaxInt
	} else if eat(p, 43) {
		node.Max = math.MaxInt
	} else if eat(p, 63) {
		node.Min = 0
	} else if eat(p, 123) {
		node.Min = decimal(p)
		node.Max = node.Min
		if eat(p, 44) {
			if peek(*p) == 125 {
				node.Max = math.MaxInt
			} else {
				node.Max = decimal(p)
			}
		}
		if !eat(p, 125) {
			panic("assert failed: !eat(p, 125)")
		}
	}
	node.Lazy = eat(p, 63)
	return node
}

func parseExpression(p *Parser) int {
	var alternatives []int
	for {
		var sequence []int
		for peek(*p) != 0 && peek(*p) != 41 && peek(*p) != 124 {
			node := parseRepetition(p)
			sequence = append(sequence, addNode(p, node))
		}
		alternatives = append(alternatives, addNode(p, Node{Op: OpMark, Children: sequence, Min: 1, Max: 1}))
		if !eat(p, 124) {
			break
		}
	}
	return addNode(p, Node{Op: OpChoice, Children: alternatives, Min: 1, Max: 1})
}

type Instruction struct {
	Op    Op
	Next  int
	Value int
}

type Pattern struct {
	Insensitive bool
	Atoms       []Atom
	Groups      int
	Code        []Instruction
	Entry       int
}

func emit(pat *Pattern, op Op, next, value int) int {
	pat.Code = append(pat.Code, Instruction{Op: op, Next: next, Value: value})
	return len(pat.Code) - 1
}

func emitOne(pat *Pattern, nodes []Node, node Node, next int) int {
	pc := next
	switch node.Op {
	case OpChoice:
		for i := range len(node.Children) {
			branch := emitNode(pat, nodes, node.Children[len(node.Children)-1-i], next)
			if i == 0 {
				pc = branch
			} else {
				pc = emit(pat, OpChoice, branch, pc)
			}
		}
	case OpMark:
		if node.Value > 0 {
			pc = emit(pat, OpMark, pc, node.Value*2+1)
		}
		for i := range len(node.Children) {
			pc = emitNode(pat, nodes, node.Children[len(node.Children)-1-i], pc)
		}
		if node.Value > 0 {
			pc = emit(pat, OpMark, pc, node.Value*2)
		}
	default:
		pc = emit(pat, node.Op, pc, node.Value)
	}
	return pc
}

func emitNode(pat *Pattern, nodes []Node, index, next int) int {
	node := nodes[index]
	pc := next
	if node.Max == math.MaxInt {
		pc = emit(pat, OpChoice, next, next)
		body := emitOne(pat, nodes, node, pc)
		if node.Lazy {
			pat.Code[pc].Value = body
		} else {
			pat.Code[pc].Next = body
		}
	} else {
		end := node.Max
		for i := node.Min; i < end; i++ {
			body := emitOne(pat, nodes, node, pc)
			if node.Lazy {
				pc = emit(pat, OpChoice, pc, body)
			} else {
				pc = emit(pat, OpChoice, body, pc)
			}
		}
	}
	for range node.Min {
		pc = emitOne(pat, nodes, node, pc)
	}
	return pc
}

func compileRule(source string) Pattern {
	insensitive := strings.HasPrefix(source, "(?i)")
	var v int
	if insensitive {
		v = 4
	} else {
		v = 0
	}
	p := Parser{Source: source, Pos: v}
	root := parseExpression(&p)
	if p.Pos != len(source) {
		panic("assert failed: p.Pos != len(source)")
	}
	if !(p.Groups <= 4) {
		panic("assert failed: !(p.Groups <= 4)")
	}
	pattern := Pattern{Insensitive: insensitive, Atoms: p.Atoms, Groups: p.Groups}
	end := emit(&pattern, OpAccept, 0, 0)
	entry := emitNode(&pattern, p.Nodes, root, end)
	pattern.Entry = entry
	return pattern
}

func wordChar(c uint32) bool {
	return c == 95 || rt.IsAlphanumeric(c)
}

func accepts(atom Atom, c uint32, insensitive bool) bool {
	if atom.Word && wordChar(c) || atom.Space && rt.IsSpace(c) || atom.Nonspace && !rt.IsSpace(c) {
		return !atom.Negate
	}
	var lo uint32
	if insensitive {
		lo = rt.LowerChar(c)
	} else {
		lo = c
	}
	var hi uint32
	if insensitive {
		hi = rt.UpperChar(c)
	} else {
		hi = c
	}
	for _, r := range atom.Ranges {
		if lo >= r.Low && lo <= r.High || hi >= r.Low && hi <= r.High {
			return !atom.Negate
		}
	}
	return atom.Negate
}

type ThreadState struct {
	Pc        int
	Positions []int
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *ThreadState) SetDefaults() {
	v.Positions = slices.Repeat([]int{math.MaxInt}, 10)
}

type Hit struct {
	Start   int
	End     int
	Groups  []string
	Offsets []int
}

func makeHit(state ThreadState, text string, count int) Hit {
	var groups []string
	var offsets []int
	for i := range count + 1 {
		a := state.Positions[2*i]
		b := state.Positions[2*i+1]
		offsets = append(offsets, a)
		var v string
		if a <= b && b <= len(text) {
			v = text[a:b]
		} else {
			v = ""
		}
		groups = append(groups, v)
	}
	return Hit{Start: offsets[0], End: state.Positions[1], Groups: groups, Offsets: offsets}
}

// Keep the earliest, highest priority path reaching each instruction per
// character. No recursive backtracking over user-controlled note contents.
func advanceThreads(pat Pattern, pos, length int, ch rt.Decoded, boundary bool, stack, active *[]ThreadState, seen *[]int, best **ThreadState) {
loop294:
	for !(len(*stack) == 0) {
		thread, ok := rt.Pop(stack)
		if !ok {
			break
		}
		pc := thread.Pc
		if (*seen)[pc] == pos {
			continue
		}
		(*seen)[pc] = pos
		op := pat.Code[pc]
		thread.Pc = op.Next
		switch op.Op {
		case OpConsume:
			if pos < length && accepts(pat.Atoms[op.Value], ch.C, pat.Insensitive) {
				*active = append(*active, thread)
			}
			continue
		case OpChoice:
			second := rt.Clone(thread)
			second.Pc = op.Value
			*stack = append(*stack, second)
		case OpStart:
			if pos != 0 {
				continue
			}
		case OpEnd:
			if pos != length {
				continue
			}
		case OpBoundary:
			if !boundary {
				continue
			}
		case OpMark:
			thread.Positions[op.Value] = pos
		case OpAccept:
			thread.Positions[1] = pos
			*best = new(thread)
			*stack = (*stack)[:0]
			break loop294
		}
		*stack = append(*stack, thread)
	}
}

func findRule(pat Pattern, text string, from int) *Hit {
	// A mandatory start assertion cannot begin a new match after byte zero.
	var anchored bool
	subject := pat.Code[pat.Entry].Op
	switch subject {
	case OpStart:
		anchored = true
	default:
		anchored = false
	}
	seen := rt.Filled[int](len(pat.Code), math.MaxInt)
	var active []ThreadState
	var stack []ThreadState
	var best *ThreadState
	pos := from
	previous := false
	if from > 0 {
		prev := rt.FloorCharBoundary(text, from-1)
		previous = wordChar(rt.DecodeChar(text, prev).C)
	}
	for {
		var ch rt.Decoded
		if pos == len(text) {
			ch = rt.Decoded{C: uint32(0), Len: 1}
		} else {
			ch = rt.DecodeChar(text, pos)
		}
		current := pos < len(text) && wordChar(ch.C)
		if anchored && pos > 0 && len(active) == 0 {
			break
		}
		if best == nil && (!anchored || pos == 0) {
			first := ThreadState{Pc: pat.Entry, Positions: slices.Repeat([]int{math.MaxInt}, 10)}
			first.Positions[0] = pos
			stack = append(stack, first)
		}
		for !(len(active) == 0) {
			v, ok := rt.Pop(&active)
			if !ok {
				break
			}
			stack = append(stack, v)
		}
		advanceThreads(pat, pos, len(text), ch, previous != current, &stack, &active, &seen, &best)
		if pos == len(text) || best != nil && len(active) == 0 {
			break
		}
		previous = current
		pos += ch.Len
	}
	if best == nil {
		return nil
	}
	return new(makeHit(*best, text, pat.Groups))
}

func matches(rules rt.Map[string, Pattern], name, text string) bool {
	found := rules.Lookup(name)
	if found == nil {
		if !false {
			panic("assert failed: !false")
		}
		return false
	}
	return findRule(*found, text, 0) != nil
}

func captures(rules rt.Map[string, Pattern], name, text string) []Hit {
	var hits []Hit
	found := rules.Lookup(name)
	if found == nil {
		if !false {
			panic("assert failed: !false")
		}
		return hits
	}
	at := 0
	for at <= len(text) {
		found2 := findRule(*found, text, at)
		if found2 == nil {
			break
		}
		at = found2.End
		if found2.End == found2.Start {
			if at == len(text) {
				break
			}
			at += rt.DecodeChar(text, at).Len
		}
		hits = append(hits, *found2)
	}
	return hits
}

func replaceMatches(rules rt.Map[string, Pattern], name string, text, replacement string) string {
	var result strings.Builder
	pos := 0
	for _, hit := range captures(rules, name, text) {
		result.WriteString(text[pos:hit.Start])
		result.WriteString(replacement)
		pos = hit.End
	}
	result.WriteString(text[pos:len(text)])
	return result.String()
}
