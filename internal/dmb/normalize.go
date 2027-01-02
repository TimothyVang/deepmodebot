package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func foldedCode(c uint32) uint32 {
	if c >= 0xff01 && c <= 0xff5e {
		return c - 0xfee0
	}
	if c >= 0x2010 && c <= 0x2015 {
		return 45
	}
	switch c {
	case 0x2212:
		return 45
	case 0x2223, 0x01c0:
		return 124
	case 192, 193, 194, 195, 196, 197:
		return 65
	case 224, 225, 226, 227, 228, 229:
		return 97
	case 199:
		return 67
	case 231:
		return 99
	case 200, 201, 202, 203:
		return 69
	case 232, 233, 234, 235:
		return 101
	case 204, 205, 206, 207:
		return 73
	case 236, 237, 238, 239:
		return 105
	case 209:
		return 78
	case 241:
		return 110
	case 210, 211, 212, 213, 214, 216:
		return 79
	case 242, 243, 244, 245, 246, 248:
		return 111
	case 217, 218, 219, 220:
		return 85
	case 249, 250, 251, 252:
		return 117
	case 221, 376:
		return 89
	case 253, 255:
		return 121
	case 0x0430, 0x0251, 0x03b1:
		return 97
	case 0x0432:
		return 98
	case 0x0441, 0x03f2:
		return 99
	case 0x0501:
		return 100
	case 0x0435, 0x03b5:
		return 101
	case 0x0261:
		return 103
	case 0x04bb, 0x043d:
		return 104
	case 0x0456, 0x0269, 0x0131, 0x03b9:
		return 105
	case 0x0458:
		return 106
	case 0x043a, 0x03ba:
		return 107
	case 0x04cf:
		return 108
	case 0x043c:
		return 109
	case 0x043f, 0x03b7:
		return 110
	case 0x043e, 0x03bf:
		return 111
	case 0x0440, 0x03c1:
		return 112
	case 0x051b:
		return 113
	case 0x0455:
		return 115
	case 0x0442, 0x03c4:
		return 116
	case 0x03c5:
		return 117
	case 0x0475, 0x03bd:
		return 118
	case 0x051d, 0x0461:
		return 119
	case 0x0445, 0x03c7:
		return 120
	case 0x0443, 0x03b3:
		return 121
	case 0x0410, 0x0391:
		return 65
	case 0x0412:
		return 66
	case 0x0421, 0x03f9:
		return 67
	case 0x0500:
		return 68
	case 0x0415, 0x0395:
		return 69
	case 0x04ba, 0x041d:
		return 72
	case 0x0406, 0x0399:
		return 73
	case 0x0408:
		return 74
	case 0x041a, 0x039a:
		return 75
	case 0x04c0:
		return 76
	case 0x041c:
		return 77
	case 0x041f, 0x0397:
		return 78
	case 0x041e, 0x039f:
		return 79
	case 0x0420, 0x03a1:
		return 80
	case 0x051a:
		return 81
	case 0x0405:
		return 83
	case 0x0422, 0x03a4:
		return 84
	case 0x03a5:
		return 85
	case 0x0474, 0x039d:
		return 86
	case 0x051c, 0x0460:
		return 87
	case 0x0425, 0x03a7:
		return 88
	case 0x0423, 0x0393:
		return 89
	default:
		return c
	}
}

func control(c uint32) bool {
	return c < 32 || c >= 127 && c <= 159
}

func invisibleCombiningMark(c uint32) bool {
	return c >= 0x0300 && c <= 0x036f || c >= 0x0483 && c <= 0x0489 || c >= 0x1ab0 && c <= 0x1aff || c >= 0x1dc0 && c <= 0x1dff
}

func invisible(c uint32) bool {
	switch c {
	case 0x3164, 0x115f, 0x1160, 0x2800, 0x17b4, 0x17b5, 0x180e, 0xad, 0x061c, 0xfeff:
		return true
	default:
		return control(c) || invisibleCombiningMark(c) || c >= 0x200b && c <= 0x200f || c >= 0x202a && c <= 0x202e || c >= 0x2060 && c <= 0x206f || c >= 0x20d0 && c <= 0x20ff || c >= 0xfe00 && c <= 0xfe0f || c >= 0xfe20 && c <= 0xfe2f || c >= 0xfff9 && c <= 0xfffb || c >= 0xe0000 && c <= 0xe01ef
	}
}

func foldText(text, gap string) string {
	var out strings.Builder
	for c := range rt.Chars(text) {
		switch c {
		case 10, 11, 12, 13, 28, 29, 30, 133, 0x2028, 0x2029:
			out.WriteString("\n")
		default:
			if rt.IsSpace(c) {
				out.WriteString(" ")
			} else if invisible(c) {
				out.WriteString(gap)
			} else {
				out.WriteRune(rune(uint32(foldedCode(c))))
			}
		}
	}
	return out.String()
}

func percentUnquote(text string) string {
	out := []byte(nil)
	i := 0
	for i < len(text) {
		if text[i] == 37 && i+2 < len(text) {
			if found := rt.HexNibble(text[i+1]); found != nil {
				if found2 := rt.HexNibble(text[i+2]); found2 != nil {
					out = append(out, *found*16+*found2)
					i += 3
					continue
				}
			}
		}
		out = append(out, text[i])
		i++
	}
	return rt.Lossy(out)
}

// Decode one class of escapes at a time, preserving malformed sequences.
func decodeNumbers(text, marker string, base uint32, width int, entity bool) string {
	var out strings.Builder
	start := 0
	for start < len(text) {
		pos, ok := rt.FindFrom(text, marker, start)
		if !ok {
			break
		}
		out.WriteString(text[start:pos])
		first := pos + len(marker)
		end := first
		var value uint32
		for end < len(text) && end-first < width {
			found := rt.HexNibble(text[end])
			if found == nil {
				break
			}
			if uint32(*found) >= base {
				break
			}
			value = value*base + uint32(*found)
			end++
		}
		var valid bool
		if entity {
			valid = end > first && end < len(text) && text[end] == 59
		} else {
			valid = end-first == width
		}
		if valid && value <= 0x10ffff && !(value >= 0xd800 && value <= 0xdfff) {
			out.WriteRune(rune(uint32(value)))
			if entity {
				start = end + 1
			} else {
				start = end
			}
		} else {
			out.WriteString(marker)
			start = first
		}
	}
	out.WriteString(text[start:len(text)])
	return out.String()
}

func unescapeNote(text string) string {
	escaped := decodeNumbers(decodeNumbers(text, "\\u", 16, 4, false), "\\x", 16, 2, false)
	decimalValue := decodeNumbers(escaped, "&#", 10, 7, true)
	html := decodeNumbers(decodeNumbers(decimalValue, "&#x", 16, 6, true), "&#X", 16, 6, true)
	entities := rt.Replace(rt.Replace(rt.Replace(rt.Replace(rt.Replace(rt.Replace(html, "&lt;", "<"), "&gt;", ">"), "&amp;", "&"), "&quot;", "\""), "&apos;", "'"), "&nbsp;", " ")
	return percentUnquote(entities)
}

func printableNote(text string) bool {
	if rt.Trim(text) == "" {
		return false
	}
	valid := 0
	total := 0
	for c := range rt.Chars(text) {
		total++
		if !control(c) || rt.IsSpace(c) {
			valid++
		}
	}
	return valid*100 >= total*95
}

func decodedForms(text string) []string {
	forms := []string{text}
	decoded := unescapeNote(text)
	if decoded != text {
		forms = append(forms, decoded)
	}
	start := 0
	seen := 0
	for i := range len(text) + 1 {
		if i < len(text) {
			b := text[i]
			if rt.IsASCIIAlnum(b) || b == 43 || b == 47 {
				continue
			}
		}
		if i-start >= 24 {
			token := text[start:i]
			bytesValue, _ := rt.Base64Decode([]byte(token), rt.Base64StandardNoPad)
			value, _ := rt.Text(bytesValue)
			if printableNote(value) {
				forms = append(forms, value)
			}
			seen++
			if seen == 8 {
				break
			}
		}
		start = i + 1
	}
	return forms
}
