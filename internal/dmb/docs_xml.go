package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type XmlNode struct {
	LocalName string
	Attrs     rt.Map[string, string]
	Children  []XmlNode
	Text      string
}

func docCollect(root XmlNode, local string, out *[]XmlNode) {
	if root.LocalName == local {
		*out = append(*out, rt.Clone(root))
	}
	for _, child := range root.Children {
		docCollect(child, local, out)
	}
}

func docNodes(root XmlNode, local string) []XmlNode {
	var out []XmlNode
	docCollect(root, local, &out)
	return out
}

func docChild(root XmlNode, local string) *XmlNode {
	for _, child := range root.Children {
		if child.LocalName == local {
			return new(rt.Clone(child))
		}
	}
	return nil
}

func docCollectText(root XmlNode, local string, out *string) {
	if root.LocalName == local {
		*out += root.Text
	}
	for _, child := range root.Children {
		docCollectText(child, local, out)
	}
}

func docText(root XmlNode, local string) string {
	out := ""
	docCollectText(root, local, &out)
	return out
}

// Resolve only predefined and numeric XML entities. Never expand a DTD.
func docEntity(entity string) *string {
	switch entity {
	case "amp":
		return new("&")
	case "lt":
		return new("<")
	case "gt":
		return new(">")
	case "quot":
		return new("\"")
	case "apos":
		return new("'")
	default:
	}
	if !strings.HasPrefix(entity, "#") {
		return nil
	}
	hexValue := strings.HasPrefix(entity, "#x") || strings.HasPrefix(entity, "#X")
	var base uint32
	if hexValue {
		base = 16
	} else {
		base = 10
	}
	var start int
	if hexValue {
		start = 2
	} else {
		start = 1
	}
	if start < len(entity) && entity[start] == 43 {
		start++
	}
	if start == len(entity) {
		return nil
	}
	var value uint32
	end := len(entity)
	for i := start; i < end; i++ {
		found := rt.HexNibble(entity[i])
		if found == nil {
			return nil
		}
		if uint32(*found) >= base {
			return nil
		}
		value = value*base + uint32(*found)
		if value > 0x10ffff {
			return nil
		}
	}
	if value >= 0xd800 && value <= 0xdfff {
		return nil
	}
	s := ""
	s += string(rune(uint32(value)))
	return new(s)
}

func docDecodeXMLEntities(input string) string {
	if !strings.Contains(input, "&") {
		return input
	}
	var out strings.Builder
	pos := 0
	for pos < len(input) {
		amp, ok := rt.FindFrom(input, "&", pos)
		if !ok {
			break
		}
		out.WriteString(input[pos:amp])
		pos = amp + 1
		end := pos
		for end < len(input) && input[end] != 59 && input[end] != 38 {
			end++
		}
		if end < len(input) && input[end] == 59 {
			if found := docEntity(input[pos:end]); found != nil {
				out.WriteString(*found)
				pos = end + 1
				continue
			}
		}
		out.WriteString("&")
	}
	out.WriteString(input[pos:len(input)])
	return out.String()
}

func docXMLSpace(b byte) bool {
	return b == 32 || b == 9 || b == 10 || b == 12 || b == 13
}

func docLocalName(name string) string {
	parts := rt.Split(name, ":")
	return parts[len(parts)-1]
}

func docAttrValue(raw, key string, i *int) (string, error) {
	for *i < len(raw) && docXMLSpace(raw[*i]) {
		*i++
	}
	if *i == len(raw) || raw[*i] != 61 {
		return "", UsageError{Message: "expected '=' after attribute " + key}
	}
	*i++
	for *i < len(raw) && docXMLSpace(raw[*i]) {
		*i++
	}
	if *i == len(raw) || raw[*i] != 34 && raw[*i] != 39 {
		return "", UsageError{Message: "expected quoted attribute value for " + key}
	}
	quote := raw[*i]
	*i++
	value := *i
	for *i < len(raw) && raw[*i] != quote {
		*i++
	}
	if *i == len(raw) {
		return "", UsageError{Message: "unterminated attribute value for " + key}
	}
	decoded := docDecodeXMLEntities(raw[value:*i])
	*i++
	return decoded, nil
}

func docXMLAttrs(raw string) (rt.Map[string, string], error) {
	var attrs rt.Map[string, string]
	i := 0
	for i < len(raw) {
		for i < len(raw) && docXMLSpace(raw[i]) {
			i++
		}
		if i == len(raw) || raw[i] == 47 {
			break
		}
		start := i
		for i < len(raw) && !docXMLSpace(raw[i]) && raw[i] != 61 && raw[i] != 47 {
			i++
		}
		if start == i {
			return rt.Map[string, string]{}, UsageError{Message: "malformed XML attribute name"}
		}
		key := raw[start:i]
		v2 := docLocalName(key)
		v, err := docAttrValue(raw, key, &i)
		if err != nil {
			return rt.Map[string, string]{}, err
		}
		attrs.Insert(v2, v)
	}
	return attrs, nil
}

func docXMLTagEnd(input string, start int) (int, error) {
	var quote byte
	end := len(input)
	for i := start; i < end; i++ {
		b := input[i]
		if quote != 0 {
			if quote == b {
				quote = 0
			}
		} else if b == 34 || b == 39 {
			quote = b
		} else if b == 62 {
			return i, nil
		}
	}
	return 0, UsageError{Message: "unterminated XML tag"}
}

// Keep qualified names until an element closes. The public tree uses local
// names, but a different prefix in the closing tag is still a mismatch.
func docXMLContent(input string, i *int, stack *[]XmlNode) (bool, error) {
	depth := len(*stack)
	if input[*i] != 60 {
		end, ok := rt.FindFrom(input, "<", *i)
		if !ok {
			end = len(input)
		}
		if depth > 0 {
			(*stack)[depth-1].Text += docDecodeXMLEntities(input[*i:end])
		}
		*i = end
		return true, nil
	}
	rest := input[*i:len(input)]
	if strings.HasPrefix(rest, "<!--") {
		end, ok := rt.FindFrom(input, "-->", *i+4)
		if !ok {
			return false, UsageError{Message: "unterminated XML comment"}
		}
		*i = end + 3
		return true, nil
	}
	if strings.HasPrefix(rest, "<![CDATA[") {
		end2, ok2 := rt.FindFrom(input, "]]>", *i+9)
		if !ok2 {
			return false, UsageError{Message: "unterminated CDATA section"}
		}
		if depth > 0 {
			(*stack)[depth-1].Text += input[*i+9 : end2]
		}
		*i = end2 + 3
		return true, nil
	}
	if strings.HasPrefix(rest, "<?") {
		end3, ok3 := rt.FindFrom(input, "?>", *i+2)
		if !ok3 {
			return false, UsageError{Message: "unterminated XML processing instruction"}
		}
		*i = end3 + 2
		return true, nil
	}
	if strings.HasPrefix(rest, "<!") {
		end4, ok4 := rt.FindFrom(input, ">", *i+2)
		if !ok4 {
			return false, UsageError{Message: "unterminated XML declaration"}
		}
		*i = end4 + 1
		return true, nil
	}
	return false, nil
}

func docXMLOpen(raw string, names *[]string, stack *[]XmlNode) (bool, error) {
	leaf := strings.HasSuffix(raw, "/")
	var n int
	if leaf {
		n = len(raw) - 1
	} else {
		n = len(raw)
	}
	split := 0
	for split < n && !docXMLSpace(raw[split]) {
		split++
	}
	if split == 0 {
		return false, UsageError{Message: "empty XML tag name"}
	}
	name := raw[:split]
	attrs, err := docXMLAttrs(raw[split:n])
	if err != nil {
		return false, err
	}
	if len(*stack) >= 256 {
		return false, UsageError{Message: "XML element nesting depth exceeds maximum (256)"}
	}
	*stack = append(*stack, XmlNode{LocalName: docLocalName(name), Attrs: attrs})
	if !leaf {
		*names = append(*names, name)
	}
	return leaf, nil
}

func docParseXML(input string) (XmlNode, error) {
	var stack []XmlNode
	var names []string
	var root *XmlNode
	i := 0
	for i < len(input) {
		v, err := docXMLContent(input, &i, &stack)
		if err != nil {
			return XmlNode{}, err
		}
		if v {
			continue
		}
		end, err := docXMLTagEnd(input, i+1)
		if err != nil {
			return XmlNode{}, err
		}
		raw := rt.Trim(input[i+1 : end])
		i = end + 1
		if strings.HasPrefix(raw, "/") {
			closeValue := rt.Trim(raw[1:len(raw)])
			open, ok := rt.Pop(&names)
			if !ok {
				return XmlNode{}, UsageError{Message: "unexpected closing tag </" + closeValue + ">"}
			}
			if closeValue != open {
				return XmlNode{}, UsageError{Message: "mismatched closing tag </" + closeValue + "> for <" + open + ">"}
			}
		} else {
			v2, err := docXMLOpen(raw, &names, &stack)
			if err != nil {
				return XmlNode{}, err
			}
			if !v2 {
				continue
			}
		}
		node, ok := rt.Pop(&stack)
		if !ok {
			return XmlNode{}, UsageError{Message: "empty XML document"}
		}
		count := len(stack)
		if count == 0 {
			root = new(node)
		} else {
			stack[count-1].Children = append(stack[count-1].Children, node)
		}
	}
	if !(len(names) == 0) {
		return XmlNode{}, UsageError{Message: "unclosed XML tag <" + names[len(names)-1] + ">"}
	}
	if root == nil {
		return XmlNode{}, UsageError{Message: "empty XML document"}
	}
	return *root, nil
}
