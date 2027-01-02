package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// The reference slide-name pattern uses Unicode 16 Decimal_Number. Each run starts at zero.
var docDecimalZeros []uint32 = []uint32{0x30, 0x660, 0x6f0, 0x7c0, 0x966, 0x9e6, 0xa66, 0xae6, 0xb66, 0xbe6, 0xc66, 0xce6, 0xd66, 0xde6, 0xe50, 0xed0, 0xf20, 0x1040, 0x1090, 0x17e0, 0x1810, 0x1946, 0x19d0, 0x1a80, 0x1a90, 0x1b50, 0x1bb0, 0x1c40, 0x1c50, 0xa620, 0xa8d0, 0xa900, 0xa9d0, 0xa9f0, 0xaa50, 0xabf0, 0xff10, 0x104a0, 0x10d30, 0x10d40, 0x11066, 0x110f0, 0x11136, 0x111d0, 0x112f0, 0x11450, 0x114d0, 0x11650, 0x116c0, 0x116d0, 0x116da, 0x11730, 0x118e0, 0x11950, 0x11bf0, 0x11c50, 0x11d50, 0x11da0, 0x11f50, 0x16130, 0x16a60, 0x16ac0, 0x16b50, 0x16d70, 0x1ccf0, 0x1d7ce, 0x1d7d8, 0x1d7e2, 0x1d7ec, 0x1d7f6, 0x1e140, 0x1e2f0, 0x1e4f0, 0x1e5f1, 0x1e950, 0x1fbf0}

func docSlideName(name string) bool {
	prefixValue := "ppt/slides/slide"
	if !strings.HasPrefix(name, prefixValue) || !strings.HasSuffix(name, ".xml") || len(name) <= len(prefixValue)+4 {
		return false
	}
	for c := range rt.Chars(name[len(prefixValue) : len(name)-4]) {
		var digit bool
		found := false
		for _, zero := range docDecimalZeros {
			if c < zero {
				digit = false
				found = true
				break
			}
			if c <= zero+9 {
				digit = true
				found = true
				break
			}
		}
		if !found {
			digit = false
		}
		if !digit {
			return false
		}
	}
	return true
}

func docSlide(root XmlNode, slide, rel string, findings *[]DocFinding) {
	count := 0
	for _, shape := range docNodes(root, "sp") {
		words := rt.Fields(docText(shape, "t"))
		count += len(words)
		joined := strings.Join(words, " ")
		if strings.Contains(joined, "{{") && strings.Contains(joined, "}}") {
			preview := firstChars(joined, 60)
			*findings = append(*findings, DocFinding{
				File:     rel,
				Severity: "error",
				Rule:     "pptx-unfilled-placeholder",
				Message:  slide + " still contains template token in '" + preview + "'",
			})
		}
	}
	if count == 0 {
		*findings = append(*findings, DocFinding{File: rel, Severity: "warning", Rule: "pptx-blank-slide", Message: slide + " has zero text words"})
	} else if count > 140 {
		*findings = append(*findings, DocFinding{
			File:     rel,
			Severity: "warning",
			Rule:     "pptx-dense-slide",
			Message:  slide + " has " + strconv.Itoa(count) + " words (>140 risk text overflow)",
		})
	}
}

func docPptx(zip *DocZip, rel string, findings *[]DocFinding) (string, error) {
	var slides []string
	for _, name := range zip.Names {
		if docSlideName(name) {
			slides = append(slides, name)
		}
	}
	rt.Sort(slides)
	if len(slides) == 0 {
		*findings = append(*findings, DocFinding{File: rel, Severity: "error", Rule: "pptx-no-slides", Message: "Presentation contains 0 slides"})
	}
	for _, slide := range slides {
		xml, err := docZipText(zip, slide)
		if err != nil {
			return "", err
		}
		v, err := docParseXML(xml)
		if err != nil {
			return "", err
		}
		docSlide(v, slide, rel, findings)
	}
	return "{\"slides\":" + strconv.Itoa(len(slides)) + "}", nil
}

func docWordBody(root XmlNode, rel string, findings *[]DocFinding) int {
	// Word inserts a space between runs. A pair of braces split across runs is not a token.
	open := false
	closeValue := false
	visible := false
	for _, node := range docNodes(root, "t") {
		if strings.Contains(node.Text, "{{") {
			open = true
		}
		if strings.Contains(node.Text, "}}") {
			closeValue = true
		}
		if !(rt.Trim(node.Text) == "") {
			visible = true
		}
	}
	if open && closeValue {
		*findings = append(*findings, DocFinding{
			File:     rel,
			Severity: "error",
			Rule:     "docx-unfilled-placeholder",
			Message:  "Document contains unfilled {{...}} placeholder tokens",
		})
	}
	if !visible {
		*findings = append(*findings, DocFinding{File: rel, Severity: "warning", Rule: "docx-empty-text", Message: "Document contains zero visible text characters"})
	}
	return len(docNodes(root, "p"))
}

func docDocx(zip *DocZip, rel string, findings *[]DocFinding) (string, error) {
	paragraphs := 0
	if slices.Contains(zip.Names, "word/document.xml") {
		xml, err := docZipText(zip, "word/document.xml")
		if err != nil {
			return "", err
		}
		v, err := docParseXML(xml)
		if err != nil {
			return "", err
		}
		paragraphs = docWordBody(v, rel, findings)
	} else {
		*findings = append(*findings, DocFinding{File: rel, Severity: "error", Rule: "docx-missing-body", Message: "Missing word/document.xml"})
	}
	return "{\"paragraphs\":" + strconv.Itoa(paragraphs) + "}", nil
}
