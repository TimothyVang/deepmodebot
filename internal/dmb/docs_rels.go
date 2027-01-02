package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Package paths use "/" on every host. A relationship is relative to the
// source part's directory, one level above the _rels directory.
func docRelTarget(base, target string) string {
	var parts []string
	for _, part := range rt.Split(graphJoin(base, target), "/") {
		switch part {
		case "", ".":
		case "..":
			_, _ = rt.Pop(&parts)
		default:
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, "/")
}

func docRelCheck(item, xml string, names rt.Map[string, bool], rel string, findings *[]DocFinding) {
	root, err := docParseXML(xml)
	if err != nil {
		failure := err.(UsageError)
		*findings = append(*findings, DocFinding{File: rel, Severity: "error", Rule: "ooxml-xml-parse", Message: item + ": " + failure.Message})
		return
	}
	base := graphParent(graphParent(item))
	for _, node := range docNodes(root, "Relationship") {
		v, _ := node.Attrs.Get("TargetMode")
		if rt.AsciiLower(v) == "external" {
			continue
		}
		target, _ := node.Attrs.Get("Target")
		if target == "" || strings.HasPrefix(target, "#") {
			continue
		}
		resolved := docRelTarget(base, target)
		if !names.Has(resolved) {
			*findings = append(*findings, DocFinding{
				File:     rel,
				Severity: "error",
				Rule:     "ooxml-broken-rel",
				Message:  item + " references missing archive member '" + resolved + "'",
			})
		}
	}
}

func docRels(zip *DocZip, rel string, findings *[]DocFinding) {
	var names rt.Map[string, bool]
	var items []string
	for _, name := range zip.Names {
		if strings.HasSuffix(name, ".rels") && !names.Has(name) {
			items = append(items, name)
		}
		names.Insert(name, true)
	}
	rt.Sort(items)
	for _, item := range items {
		xml, err := docZipText(zip, item)
		if err != nil {
			failure := err.(UsageError)
			*findings = append(*findings, DocFinding{File: rel, Severity: "error", Rule: "corrupt-container", Message: item + ": " + failure.Message})
			continue
		}
		docRelCheck(item, xml, names, rel, findings)
	}
}
