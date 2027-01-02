package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

var excelErrors []string = []string{"#REF!", "#DIV/0!", "#VALUE!", "#NAME?", "#N/A", "#NUM!", "#NULL!"}

type XlsxAudit struct {
	File       string
	Shared     []string
	Formulas   int
	ErrorCells int
	Summary    Pattern
	Number     Pattern
}

func xlsxAudit(rel string) XlsxAudit {
	return XlsxAudit{
		File:    rel,
		Summary: compileRule(`(?i)^\s*(?:total|subtotal|grand\s+total|net\s+income|ebitda|gross\s+profit)\b`),
		Number:  compileRule(`^-?\d+(?:\.\d+)?$`),
	}
}

func xlsxText(cell XmlNode, value string, shared []string) string {
	kind, _ := cell.Attrs.Get("t")
	if kind == "inlineStr" {
		if found := docChild(cell, "is"); found != nil {
			return docText(*found, "t")
		}
		return ""
	}
	if kind == "s" {
		i, err := rt.ParseCount(value)
		if err != nil {
			i = len(shared)
		}
		if i < len(shared) {
			return shared[i]
		}
	}
	return value
}

func xlsxHardcoded(audit XlsxAudit, kind, value string) bool {
	return (kind == "" || kind == "n") && !(value == "") && !(findRule(audit.Number, value, 0) == nil)
}

func xlsxFormula(audit *XlsxAudit, sheet, address string, f XmlNode, findings *[]DocFinding) {
	audit.Formulas++
	expr := rt.Trim(f.Text)
	for _, literal := range excelErrors {
		if !strings.Contains(expr, literal) {
			continue
		}
		audit.ErrorCells++
		*findings = append(*findings, DocFinding{
			File:     audit.File,
			Severity: "error",
			Rule:     "xlsx-formula-error",
			Message:  sheet + ":" + address + " formula contains error literal (" + expr + ")",
		})
		break
	}
}

func xlsxSheet(audit *XlsxAudit, sheet string, root XmlNode, findings *[]DocFinding) {
	for _, row := range docNodes(root, "row") {
		first := true
		label := ""
		summary := false
		for _, cell := range row.Children {
			if cell.LocalName != "c" {
				continue
			}
			address, ok := cell.Attrs.Get("r")
			if !ok {
				address = "?"
			}
			kind, _ := cell.Attrs.Get("t")
			var value string
			if found := docChild(cell, "v"); found != nil {
				value = rt.Trim(found.Text)
			} else {
				value = ""
			}
			text := xlsxText(cell, value, audit.Shared)
			formula := docChild(cell, "f")
			if formula != nil {
				xlsxFormula(audit, sheet, address, *formula, findings)
			}
			if kind == "e" || slices.Contains(excelErrors, text) {
				audit.ErrorCells++
				*findings = append(*findings, DocFinding{
					File:     audit.File,
					Severity: "error",
					Rule:     "xlsx-cell-error",
					Message:  sheet + ":" + address + " evaluates to error '" + text + "'",
				})
			}
			if first {
				first = false
				label = text
				summary = !(findRule(audit.Summary, label, 0) == nil)
			} else if summary && formula == nil && xlsxHardcoded(*audit, kind, value) {
				*findings = append(*findings, DocFinding{
					File:     audit.File,
					Severity: "warning",
					Rule:     "xlsx-hardcoded-total",
					Message:  sheet + ":" + address + " on summary row '" + label + "' has hardcoded number " + value + " instead of a formula",
				})
			}
		}
	}
}

func docXlsx(zip *DocZip, rel string, findings *[]DocFinding) (string, error) {
	audit := xlsxAudit(rel)
	if slices.Contains(zip.Names, "xl/sharedStrings.xml") {
		v, err := docZipText(zip, "xl/sharedStrings.xml")
		if err != nil {
			return "", err
		}
		root, err := docParseXML(v)
		if err != nil {
			return "", err
		}
		for _, entry := range docNodes(root, "si") {
			audit.Shared = append(audit.Shared, docText(entry, "t"))
		}
	}
	var sheets []string
	for _, name := range zip.Names {
		if strings.HasPrefix(name, "xl/worksheets/sheet") && strings.HasSuffix(name, ".xml") {
			sheets = append(sheets, name)
		}
	}
	if len(sheets) == 0 {
		*findings = append(*findings, DocFinding{File: rel, Severity: "error", Rule: "xlsx-empty", Message: "Workbook has no worksheets"})
	}
	rt.Sort(sheets)
	for _, sheet := range sheets {
		v, err := docZipText(zip, sheet)
		if err != nil {
			return "", err
		}
		root, err := docParseXML(v)
		if err != nil {
			return "", err
		}
		xlsxSheet(&audit, sheet, root, findings)
	}
	return "{\"error_cells\":" + strconv.Itoa(audit.ErrorCells) + ",\"formulas\":" + strconv.Itoa(audit.Formulas) + ",\"sheets\":" + strconv.Itoa(len(sheets)) + "}", nil
}
