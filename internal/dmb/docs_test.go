package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_Docs_PDFPageCountExcludesPageTreesAndNamesWithSuffixes(t *testing.T) {
	bytesValue := []byte(nil)
	bytesValue = append(bytesValue, "/Type /Pages /Type/Page /Type\n/Page> /Type/Page2 /Type/Page_ /Type /Page"...)
	pages, _ := docPdfObjects(bytesValue)
	if pages != 3 {
		t.Fatal("assert failed: pages != 3")
	}
	h := &Host{}
	h.Fs = sys.NewMemFs()
	var issues []DocFinding
	if err := h.Fs.WriteText("/file.pdf", "%PDF-1.5 /Count 2 %%EOF"); err != nil {
		t.Fatal(err)
	}
	if _, err := docPdf(h, "/file.pdf", "file.pdf", &issues); err != nil {
		t.Fatal(err)
	}
	if len(issues) != 0 {
		t.Fatal("assert failed: len(issues) != 0")
	}
	if err := h.Fs.WriteText("/file.pdf", "truncated"); err != nil {
		t.Fatal(err)
	}
	if _, err := docPdf(h, "/file.pdf", "file.pdf", &issues); err != nil {
		t.Fatal(err)
	}
	if len(issues) != 3 {
		t.Fatal("assert failed: len(issues) != 3")
	}
}
