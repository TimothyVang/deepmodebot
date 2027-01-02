package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// A Blood string can contain expressions with their own quoted literals.
// Alternate string and expression scopes without recursive calls on source text.
func cqBloodStringByte(text string, i *int, depth *[]int) {
	b := text[*i]
	top := len(*depth) - 1
	if b == 92 && *i+1 < len(text) {
		*i++
	} else if b == 34 {
		_, _ = rt.Pop(depth)
	} else if b == 36 && tokenByte(text, *i+1) == 123 {
		(*depth)[top] = 1
		*i++
	}
}

func cqBloodString(text string, start int) int {
	depth := []int{0}
	i := start + 1
	for i < len(text) && !(len(depth) == 0) {
		cqBloodStringStep(text, &depth, &i)
	}
	return i
}

func cqBloodStringStep(text string, depth *[]int, i *int) {
	top := len(*depth) - 1
	b := text[*i]
	next := tokenByte(text, *i+1)
	if (*depth)[top] == 0 {
		cqBloodStringByte(text, i, depth)
	} else if b == 123 {
		(*depth)[top]++
	} else if b == 125 {
		(*depth)[top]--
	} else if b == 34 {
		*depth = append(*depth, 0)
	} else if b == 114 && (next == 35 || next == 34) {
		if found := tokenLiteral(text, *i, "rs"); found != nil {
			*i = *found
			return
		}
	} else {
		if b == 47 && next == 47 {
			for *i < len(text) && text[*i] != 10 {
				*i++
			}
			return
		}
		if b == 47 && next == 42 {
			end, _ := cqBlockComment(text, *i, true)
			*i = end
			return
		}
	}
	*i++
}

// Unlike braced namespaces, "namespace dmb" does not open a scope.
// Effect lists belong to the signature, and foreign bindings have no body.
func cqBloodDecls(tValue CqTokens) []CqDecl {
	var found []CqDecl
	i := 0
	n := len(tValue.Tokens)
	for i+2 < n {
		cqBloodDecl(tValue, &found, &i, n)
	}
	return found
}

func cqBloodDecl(tValue CqTokens, found *[]CqDecl, i *int, n int) {
	start := *i
	*i++
	if tValue.Tokens[start] != "fn" || !cqIdent(tValue.Tokens[*i]) {
		return
	}
	params := cqAngles(tValue, *i+1, n)
	if params >= n || tValue.Tokens[params] != "(" {
		return
	}
	end, ok := tValue.Closes.Get(params)
	if !ok {
		return
	}
	pos := end + 1
	for pos < n {
		token := tValue.Tokens[pos]
		if token == "=" || token == "fn" || token == "}" || token == ";" {
			break
		}
		if token == "{" && tValue.Tokens[pos-1] != "needs" && tValue.Tokens[pos-1] != "fails" {
			found2 := cqDecl(tValue, start, tValue.Tokens[start+1], params, pos)
			if found2 == nil {
				break
			}
			decl := *found2
			*i = decl.Close + 1
			*found = append(*found, decl)
			break
		}
		v, ok2 := tValue.Closes.Get(pos)
		if !ok2 {
			v = pos
		}
		pos = v + 1
	}
}
