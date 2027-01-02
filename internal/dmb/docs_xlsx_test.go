package dmb

import (
	"strings"
	"testing"
)

func Test_DocsXlsx_DocsXLSXTotalsResolveSharedAndInlineLabelsExcludeFormulasAndNondecimalNumbers(t *testing.T) {
	audit := xlsxAudit("book.xlsx")
	audit.Shared = append(audit.Shared, "  Grand Total (net)")
	var hits []DocFinding
	root, err := docParseXML("<sheet><row><other/><c t='s'><v>0</v></c><c r='B1' t='n'><v> -1.25 </v></c><c><f>1</f><v>1</v></c><c><v>1e4</v></c></row><row><c t='inlineStr'><is><r><t>Net </t></r><t>income</t></is></c><c><v>7</v></c></row><row><c><v>Totals</v></c><c><v>7</v></c></row></sheet>")
	if err != nil {
		t.Fatal(err)
	}
	xlsxSheet(&audit, "sheet1.xml", root, &hits)
	if !(audit.Formulas == 1 && audit.ErrorCells == 0 && len(hits) == 2) {
		t.Fatal("assert failed: !(audit.Formulas == 1 && audit.ErrorCells == 0 && len(hits) == 2)")
	}
	if !(hits[0].Rule == "xlsx-hardcoded-total" && hits[0].Message == "sheet1.xml:B1 on summary row '  Grand Total (net)' has hardcoded number -1.25 instead of a formula") {
		t.Fatal("assert failed: !(hits[0].Rule == \"xlsx-hardcoded-total\" && hits[0].Message == \"sheet1.xml:B1 on summary row '  Grand Total (net)' has hardcoded number -1.25 instead of a formula\")")
	}
	if !strings.HasPrefix(hits[1].Message, "sheet1.xml:? on summary row 'Net income'") {
		t.Fatal("assert failed: !strings.HasPrefix(hits[1].Message, \"sheet1.xml:? on summary row 'Net income'\")")
	}
}

func Test_DocsXlsx_DocsXLSXCountsFormulaAndCachedErrorsSeparately(t *testing.T) {
	audit := xlsxAudit("book.xlsx")
	var hits []DocFinding
	root, err := docParseXML("<sheet><row><c r='A1' t='e'><f> #REF!+#N/A </f><v>#REF!</v></c><c t='e'><v>other</v></c><c><v>#NULL!</v></c></row></sheet>")
	if err != nil {
		t.Fatal(err)
	}
	xlsxSheet(&audit, "sheet2.xml", root, &hits)
	if !(audit.Formulas == 1 && audit.ErrorCells == 4 && len(hits) == 4) {
		t.Fatal("assert failed: !(audit.Formulas == 1 && audit.ErrorCells == 4 && len(hits) == 4)")
	}
	if hits[0].Message != "sheet2.xml:A1 formula contains error literal (#REF!+#N/A)" {
		t.Fatal("assert failed: hits[0].Message != \"sheet2.xml:A1 formula contains error literal (#REF!+#N/A)\"")
	}
	if hits[1].Message != "sheet2.xml:A1 evaluates to error '#REF!'" {
		t.Fatal("assert failed: hits[1].Message != \"sheet2.xml:A1 evaluates to error '#REF!'\"")
	}
	if !(hits[2].Rule == "xlsx-cell-error" && hits[3].Rule == "xlsx-cell-error") {
		t.Fatal("assert failed: !(hits[2].Rule == \"xlsx-cell-error\" && hits[3].Rule == \"xlsx-cell-error\")")
	}
}
