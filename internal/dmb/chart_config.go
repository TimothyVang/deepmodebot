package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type ChartCfg struct {
	File     string
	Tokens   []ChartToken
	At       int
	Delayed  string
	Fields   rt.Map[string, jsonx.Value]
	Lists    rt.Map[string, []string]
	Sections []jsonx.Value
}

func chartKeyword(key string) (string, string, string) {
	switch key {
	case "CONSTANT", "CONSTANTS":
		return "CONSTANT", "", ""
	case "INVARIANT", "INVARIANTS":
		return "INVARIANT", "invariants", "invariant"
	case "PROPERTY", "PROPERTIES":
		return "PROPERTY", "properties", "property"
	case "CONSTRAINT", "CONSTRAINTS":
		return "CONSTRAINT", "constraints", "constraint"
	case "ACTION_CONSTRAINT", "ACTION_CONSTRAINTS":
		return "ACTION_CONSTRAINT", "actionConstraints", "action constraint"
	case "CHECK_DEADLOCK":
		return key, "checkDeadlock", ""
	case "INIT":
		return key, "init", "initial predicate"
	case "NEXT":
		return key, "next", "next state action"
	case "SPECIFICATION":
		return key, "spec", "name"
	case "VIEW":
		return key, "view", "view function"
	case "SYMMETRY":
		return key, "symmetry", "symmetry function"
	case "TYPE":
		return key, "type", ""
	case "TYPE_CONSTRAINT":
		return key, "typeConstraint", ""
	default:
		return "", "", ""
	}
}

func chartIsKeyword(name string) bool {
	key, _, _ := chartKeyword(name)
	return !(key == "")
}

func chartConfigName(name string) bool {
	found := false
	for i := range len(name) {
		if !chartWordChar(name[i]) {
			return false
		}
		if chartLetter(name[i]) {
			found = true
		}
	}
	return found
}

func chartRefuse(file string, line int, words string) UsageError {
	return UsageError{Message: "TLC refuses the config " + file + " at line " + strconv.Itoa(line) + ". " + words}
}

func chartTake(p *ChartCfg) ChartToken {
	item := p.Tokens[p.At]
	if !(item.Image == "") {
		p.At++
	}
	return item
}

// TLC reports syntax errors before deferred name and value diagnostics.
func chartDelayed(p *ChartCfg, tValue ChartToken, what string) {
	if !(p.Delayed == "") {
		return
	}
	name := tValue.Image
	var words string
	if chartIsKeyword(name) {
		words = "TLC would read the keyword " + name + " as " + what + "."
	} else if what == "a value" {
		ok := strings.HasPrefix(name, "\"")
		if !ok {
			v, err := rt.ParseCount(name)
			if err != nil {
				v = 2147483648
			}
			ok = v <= 2147483647
		}
		if ok {
			return
		}
		words = "TLC would read " + name + " as a value. A value is a name, a number, a string, or a set in braces."
	} else {
		words = "TLC would read " + name + " as " + what + ", and it is not a name."
	}
	if !chartConfigName(name) || chartIsKeyword(name) {
		p.Delayed = chartCannot(p.File, tValue.Line, words).Message
	}
}

func chartDefined(p *ChartCfg, tValue ChartToken, noun string) {
	if p.Delayed == "" && !(noun == "") && !chartConfigName(tValue.Image) {
		name := tValue.Image
		p.Delayed = chartRefuse(p.File, tValue.Line, "The "+noun+" "+name+" specified in the configuration file is not defined in the specification.").Message
	}
}

func chartCfgValue(p *ChartCfg) error {
	depth := 0
	for {
		tValue := chartTake(p)
		if tValue.Image == "" {
			return chartRefuse(p.File, tValue.Line, "It was expecting a value, but did not find it.")
		}
		if tValue.Image == "{" {
			if p.Tokens[p.At].Image != "}" {
				depth++
				continue
			}
			p.At++
		} else {
			chartDelayed(p, tValue, "a value")
		}
		for depth > 0 && p.Tokens[p.At].Image == "}" {
			p.At++
			depth--
		}
		if depth == 0 {
			return nil
		}
		separator := chartTake(p)
		if separator.Image != "," {
			return chartRefuse(p.File, separator.Line, "It was expecting }, but did not find it.")
		}
	}
}

func chartModuleName(p *ChartCfg, op string) error {
	if p.Tokens[p.At].Image != "[" {
		return nil
	}
	p.At++
	moduleName := chartTake(p)
	if moduleName.Image == "" {
		return chartRefuse(p.File, moduleName.Line, "Expected an identifier after "+op+"[.")
	}
	chartDelayed(p, moduleName, "a module name")
	closeValue := chartTake(p)
	if closeValue.Image != "]" {
		return chartRefuse(p.File, closeValue.Line, "It was expecting ], but did not find it.")
	}
	return nil
}

func chartConstant(p *ChartCfg, line int) error {
	for {
		token := chartTake(p)
		chartDelayed(p, token, "a constant name")
		if p.Tokens[p.At].Image != "!" {
			break
		}
		p.At++
	}
	op := chartTake(p)
	if op.Image == "<-" {
		var suffix string
		if p.Tokens[p.At].Image == "[" {
			suffix = "[mod]"
		} else {
			suffix = ""
		}
		if err := chartModuleName(p, "<-"); err != nil {
			return err
		}
		target := chartTake(p)
		if target.Image == "" {
			return chartRefuse(p.File, target.Line, "Expected an identifier after <-"+suffix+".")
		}
		chartDelayed(p, target, "the name after <-")
		return nil
	}
	if op.Image == "(" {
		for {
			if err := chartCfgValue(p); err != nil {
				return err
			}
			separator := chartTake(p)
			if separator.Image == ")" {
				break
			}
			if separator.Image != "," {
				return chartRefuse(p.File, line, "TLC gives no reason here. An operator's arguments are one or more values in ( ), with commas between them.")
			}
		}
		op = chartTake(p)
	}
	if op.Image != "=" {
		return chartRefuse(p.File, op.Line, "It was expecting = or <-, but did not find it.")
	}
	if err := chartModuleName(p, "="); err != nil {
		return err
	}
	if err := chartCfgValue(p); err != nil {
		return err
	}
	return nil
}

func chartCfgSingle(p *ChartCfg, keyword ChartToken, field, noun string) error {
	tValue := chartTake(p)
	key := keyword.Image
	if tValue.Image == "" {
		return chartRefuse(p.File, keyword.Line, "The keyword "+key+" was not followed by an identifier.")
	}
	if field == "checkDeadlock" && tValue.Image != "TRUE" && tValue.Image != "FALSE" {
		return chartRefuse(p.File, tValue.Line, "It was expecting TRUE or FALSE, but did not find it.")
	}
	if p.Fields.Lookup(field) != nil {
		return chartRefuse(p.File, keyword.Line, "The keyword "+key+" appeared twice.")
	}
	if field == "checkDeadlock" {
		p.Fields.Insert(field, jsonx.Bool(tValue.Image == "TRUE"))
	} else {
		p.Fields.Insert(field, cockpitStr(tValue.Image))
		if chartIsKeyword(tValue.Image) {
			chartDelayed(p, tValue, "the name after "+key)
		} else {
			chartDefined(p, tValue, noun)
		}
	}
	return nil
}

func chartCfgSection(p *ChartCfg) error {
	keyword := chartTake(p)
	key, field, noun := chartKeyword(keyword.Image)
	if key == "" {
		return chartRefuse(p.File, keyword.Line, "It was expecting a keyword, but did not find it.")
	}
	begin := p.At
	list := ciIn([]string{"invariants", "properties", "constraints", "actionConstraints"}, field)
	if field == "" || list {
		for !(p.Tokens[p.At].Image == "") && !chartIsKeyword(p.Tokens[p.At].Image) {
			if field == "" {
				if err := chartConstant(p, keyword.Line); err != nil {
					return err
				}
			} else {
				tValue := chartTake(p)
				chartDefined(p, tValue, noun)
			}
		}
	} else if err := chartCfgSingle(p, keyword, field, noun); err != nil {
		return err
	}
	var images []string
	end := p.At
	for i := begin; i < end; i++ {
		images = append(images, p.Tokens[i].Image)
	}
	if list {
		found := p.Lists.Remove(field)
		if found == nil {
			found = new([]string{})
		}
		all := *found
		for _, image := range images {
			all = append(all, image)
		}
		p.Lists.Insert(field, all)
	}
	p.Sections = append(p.Sections, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "key", B: cockpitStr(key)}, rt.Tuple2[string, jsonx.Value]{A: "line", B: cockpitNum(keyword.Line)}, rt.Tuple2[string, jsonx.Value]{A: "tokens", B: modelList(images)}}))
	return nil
}

func chartReadConfig(file, text string) (jsonx.Value, error) {
	v, err := chartTokens(file, text)
	if err != nil {
		return jsonx.Value{}, err
	}
	p := ChartCfg{File: file, Tokens: v}
	for !(p.Tokens[p.At].Image == "") {
		if err := chartCfgSection(&p); err != nil {
			return jsonx.Value{}, err
		}
	}
	if !(p.Delayed == "") {
		return jsonx.Value{}, UsageError{Message: p.Delayed}
	}
	for _, field := range []string{"invariants", "properties", "constraints", "actionConstraints"} {
		found := p.Lists.Remove(field)
		if found == nil {
			found = new([]string{})
		}
		p.Fields.Insert(field, modelList(*found))
	}
	p.Fields.Insert("sections", tourRows(p.Sections))
	return rulesObj(p.Fields), nil
}
