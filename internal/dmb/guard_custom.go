package dmb

import (
	"math"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func guardCustomGlob(path, glob string) bool {
	name, err := rt.FileName(path)
	if err != nil {
		name = path
	}
	short := rt.Replace(glob, "**/", "")
	return slopGlob(glob, path) || slopGlob(glob, name) || !(short == "") && (slopGlob(short, path) || slopGlob(short, name))
}

// Custom expressions come from the repository. Use a fallible, bounded parser
// and the existing Thompson emitter, never the trusted literal parser.
type InvalidGuardPattern struct {
}

func (e InvalidGuardPattern) Error() string { return rt.Failure("InvalidGuardPattern", e) }

func guardRepeatCount(p *Parser) (int, error) {
	start := p.Pos
	n := 0
	for peek(*p) >= 48 && peek(*p) <= 57 {
		n = n*10 + int(peek(*p)) - 48
		if n > 4096 {
			return 0, InvalidGuardPattern{}
		}
		p.Pos++
	}
	if p.Pos == start {
		return 0, InvalidGuardPattern{}
	}
	return n, nil
}

func guardEscapeHex(p *Parser, width int) (uint32, error) {
	braces := eat(p, 123)
	var value uint32
	start := p.Pos
	for braces && peek(*p) != 125 || !braces && p.Pos-start < width {
		found := rt.HexNibble(peek(*p))
		if found == nil {
			return 0, InvalidGuardPattern{}
		}
		if p.Pos-start >= 8 {
			return 0, InvalidGuardPattern{}
		}
		value = value*16 + uint32(*found)
		p.Pos++
	}
	if p.Pos == start || value > 1114111 || value >= 55296 && value <= 57343 {
		return 0, InvalidGuardPattern{}
	}
	if braces {
		p.Pos++
	}
	return value, nil
}

func guardChar(p *Parser, atom *Atom, bracket bool) (*uint32, error) {
	if p.Pos >= len(p.Source) {
		return nil, InvalidGuardPattern{}
	}
	if !eat(p, 92) {
		scalarValue := rt.DecodeChar(p.Source, p.Pos)
		p.Pos += scalarValue.Len
		return new(scalarValue.C), nil
	}
	if p.Pos >= len(p.Source) || peek(*p) >= 128 {
		return nil, InvalidGuardPattern{}
	}
	c := peek(*p)
	p.Pos++
	switch c {
	case 119:
		atom.Word = true
		return nil, nil
	case 115:
		atom.Space = true
		return nil, nil
	case 83:
		atom.Nonspace = true
		return nil, nil
	case 100:
		atom.Ranges = append(atom.Ranges, Range{Low: 48, High: 57})
		return nil, nil
	case 68, 87:
		if bracket {
			return nil, InvalidGuardPattern{}
		}
		atom.Negate = true
		if c == 87 {
			atom.Word = true
		} else {
			atom.Ranges = append(atom.Ranges, Range{Low: 48, High: 57})
		}
		return nil, nil
	case 110:
		return new(uint32(10)), nil
	case 114:
		return new(uint32(13)), nil
	case 116:
		return new(uint32(9)), nil
	case 102:
		return new(uint32(12)), nil
	case 118:
		return new(uint32(11)), nil
	case 97:
		return new(uint32(7)), nil
	case 120:
		v, err := guardEscapeHex(p, 2)
		if err != nil {
			return nil, err
		}
		return new(v), nil
	case 117:
		v2, err := guardEscapeHex(p, 4)
		if err != nil {
			return nil, err
		}
		return new(v2), nil
	case 85:
		v3, err := guardEscapeHex(p, 8)
		if err != nil {
			return nil, err
		}
		return new(v3), nil
	default:
		if c >= 48 && c <= 57 || c >= 65 && c <= 90 || c >= 97 && c <= 122 {
			return nil, InvalidGuardPattern{}
		}
		return new(uint32(c)), nil
	}
}

func guardQuantifierStart(b byte) bool {
	return b == 42 || b == 43 || b == 63 || b == 123
}

func guardRange(p *Parser, atom *Atom, bracket bool, low uint32) error {
	high := low
	if bracket && peek(*p) == 45 && p.Pos+1 < len(p.Source) && p.Source[p.Pos+1] != 93 {
		p.Pos++
		v, err := guardChar(p, atom, true)
		if err != nil {
			return err
		}
		if v == nil {
			return InvalidGuardPattern{}
		}
		if *v < low {
			return InvalidGuardPattern{}
		}
		high = *v
	}
	atom.Ranges = append(atom.Ranges, Range{Low: low, High: high})
	return nil
}

func guardAtom(p *Parser, dotAll bool) (Node, error) {
	if eat(p, 94) {
		return Node{Op: OpStart, Min: 1, Max: 1}, nil
	}
	if eat(p, 36) {
		return Node{Op: OpEnd, Min: 1, Max: 1}, nil
	}
	if peek(*p) == 92 && p.Pos+1 < len(p.Source) && p.Source[p.Pos+1] == 98 {
		p.Pos += 2
		return Node{Op: OpBoundary, Min: 1, Max: 1}, nil
	}
	atom := Atom{}
	if eat(p, 46) {
		atom.Negate = true
		if !dotAll {
			atom.Ranges = append(atom.Ranges, Range{Low: 10, High: 10})
		}
	} else {
		if guardQuantifierStart(peek(*p)) {
			return Node{}, InvalidGuardPattern{}
		}
		bracket := eat(p, 91)
		atom.Negate = bracket && eat(p, 94)
		for {
			if bracket && peek(*p) == 91 {
				return Node{}, InvalidGuardPattern{}
			}
			v, err := guardChar(p, &atom, bracket)
			if err != nil {
				return Node{}, err
			}
			if v != nil {
				if err := guardRange(p, &atom, bracket, *v); err != nil {
					return Node{}, err
				}
			}
			if !bracket || eat(p, 93) {
				break
			}
		}
	}
	p.Atoms = append(p.Atoms, atom)
	return Node{Op: OpConsume, Value: len(p.Atoms) - 1, Min: 1, Max: 1}, nil
}

func guardTerm(p *Parser, depth int, dotAll bool) (Node, int, error) {
	size := 1
	var node Node
	if eat(p, 40) {
		if eat(p, 63) && !eat(p, 58) {
			return Node{}, 0, InvalidGuardPattern{}
		}
		inner, n, err := guardExpression(p, depth+1, dotAll)
		if err != nil {
			return Node{}, 0, err
		}
		if !eat(p, 41) {
			return Node{}, 0, InvalidGuardPattern{}
		}
		size = n
		node = Node{Op: OpMark, Children: []int{inner}, Min: 1, Max: 1}
	} else {
		v, err := guardAtom(p, dotAll)
		if err != nil {
			return Node{}, 0, err
		}
		node = v
	}
	return node, size, nil
}

func guardQuantifier(p *Parser, node *Node) error {
	repeat := true
	if eat(p, 42) {
		node.Min = 0
		node.Max = math.MaxInt
	} else if eat(p, 43) {
		node.Max = math.MaxInt
	} else if eat(p, 63) {
		node.Min = 0
	} else if eat(p, 123) {
		v, err := guardRepeatCount(p)
		if err != nil {
			return err
		}
		node.Min = v
		node.Max = node.Min
		if eat(p, 44) {
			if peek(*p) == 125 {
				node.Max = math.MaxInt
			} else {
				v2, err := guardRepeatCount(p)
				if err != nil {
					return err
				}
				node.Max = v2
			}
		}
		if !eat(p, 125) || node.Max < node.Min {
			return InvalidGuardPattern{}
		}
	} else {
		repeat = false
	}
	node.Lazy = repeat && eat(p, 63)
	return nil
}

func guardExpression(p *Parser, depth int, dotAll bool) (int, int, error) {
	if depth > 32 {
		return 0, 0, InvalidGuardPattern{}
	}
	var branches []int
	cost := 1
	for {
		var seq []int
		for p.Pos < len(p.Source) && peek(*p) != 41 && peek(*p) != 124 {
			node, size, err := guardTerm(p, depth, dotAll)
			if err != nil {
				return 0, 0, err
			}
			if err := guardQuantifier(p, &node); err != nil {
				return 0, 0, err
			}
			// Bound expanded instructions as well as syntax size for nested repetitions.
			var v int
			if node.Max == math.MaxInt {
				v = size*(node.Min+1) + 1
			} else {
				v = size*node.Max + node.Max - node.Min
			}
			cost += v
			if cost > 8192 {
				return 0, 0, InvalidGuardPattern{}
			}
			seq = append(seq, addNode(p, node))
		}
		branches = append(branches, addNode(p, Node{Op: OpMark, Children: seq, Min: 1, Max: 1}))
		if !eat(p, 124) {
			break
		}
		cost++
	}
	return addNode(p, Node{Op: OpChoice, Children: branches, Min: 1, Max: 1}), cost, nil
}

func guardCompile(source string) (Pattern, error) {
	if len(source) > 4096 {
		return Pattern{}, InvalidGuardPattern{}
	}
	p := Parser{Source: source}
	insensitive := false
	dotAll := false
	for strings.HasPrefix(p.Source[p.Pos:len(p.Source)], "(?") {
		start := p.Pos
		p.Pos += 2
		for peek(p) == 105 || peek(p) == 109 || peek(p) == 115 {
			if peek(p) == 105 {
				insensitive = true
			}
			if peek(p) == 115 {
				dotAll = true
			}
			p.Pos++
		}
		if p.Pos == start+2 {
			p.Pos = start
			break
		}
		if !eat(&p, 41) {
			return Pattern{}, InvalidGuardPattern{}
		}
	}
	root, _, err := guardExpression(&p, 0, dotAll)
	if err != nil {
		return Pattern{}, err
	}
	if p.Pos != len(source) {
		return Pattern{}, InvalidGuardPattern{}
	}
	pattern := Pattern{Insensitive: insensitive, Groups: 0, Atoms: p.Atoms}
	end := emit(&pattern, OpAccept, 0, 0)
	entry := emitNode(&pattern, p.Nodes, root, end)
	pattern.Entry = entry
	return pattern, nil
}

func guardCustomMatch(rule GuardRule, rel, text string, added *rt.Set[int], out *[]SlopFinding) {
	if result := rt.Try(guardCompile(rule.Pattern)); result.Err == nil {
		line := 0
		for _, raw := range rt.Lines(text) {
			line++
			if added != nil && !added.Has(line) {
				continue
			}
			if findRule(result.Value, raw, 0) != nil {
				*out = append(*out, guardFinding([]GuardRule{rt.Clone(rule)}, rule.ID, rel, line, rule.Wrong))
				break
			}
		}
	}
}

func guardCustomAbsent(rule GuardRule, rel, text string, out *[]SlopFinding) {
	pattern, err := guardCompile(rule.AbsentPattern)
	if err != nil {
		return
	}
	present := findRule(pattern, text, 0) != nil
	if !present && (strings.Contains(rule.AbsentPattern, "^") || strings.Contains(rule.AbsentPattern, "$")) {
		for _, raw := range rt.Split(text, "\n") {
			if findRule(pattern, raw, 0) != nil {
				present = true
				break
			}
		}
	}
	if !present {
		*out = append(*out, guardFinding([]GuardRule{rt.Clone(rule)}, rule.ID, rel, 1, rule.Wrong))
	}
}

func guardCustom(rel, text string, catalog []GuardRule, added *rt.Set[int]) []SlopFinding {
	if strings.HasPrefix(rel, ".deepmodebot/guardrails/") {
		return []SlopFinding{}
	}
	var out []SlopFinding
	for _, rule := range catalog {
		if rule.Category != "custom" {
			continue
		}
		applies := len(rule.Globs) == 0
		for _, glob := range rule.Globs {
			if guardCustomGlob(rel, glob) {
				applies = true
				break
			}
		}
		if !applies {
			continue
		}
		if !(rule.Pattern == "") {
			guardCustomMatch(rule, rel, text, added, &out)
		}
		if !(rule.AbsentPattern == "") {
			guardCustomAbsent(rule, rel, text, &out)
		}
	}
	return out
}
