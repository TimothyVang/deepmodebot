package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type DocFinding struct {
	File     string `json:"file,required"`
	Severity string `json:"severity,required"`
	Rule     string `json:"rule,required"`
	Message  string `json:"message,required"`
}

var docExts []string = []string{"xlsx", "pptx", "docx", "pdf"}

func docBytesMatch(data []byte, pos int, keyword string) bool {
	if pos+len(keyword) > len(data) {
		return false
	}
	for i := range len(keyword) {
		if data[pos+i] != keyword[i] {
			return false
		}
	}
	return true
}

// PDF streams can contain arbitrary binary data. Match the reference's Latin-1
// whitespace set directly without converting the file to a second string.
func docPdfObjects(data []byte) (int, bool) {
	count := 0
	hasCount := false
	pos := 0
	for pos < len(data) {
		if data[pos] != 47 {
			pos++
			continue
		}
		if docBytesMatch(data, pos, "/Count") {
			hasCount = true
		}
		if !docBytesMatch(data, pos, "/Type") {
			pos++
			continue
		}
		pos += 5
		for pos < len(data) {
			b := data[pos]
			if b != 32 && (b < 9 || b > 13) && b != 133 && b != 160 {
				break
			}
			pos++
		}
		if !docBytesMatch(data, pos, "/Page") {
			continue
		}
		pos += 5
		if pos == len(data) || !rt.IsASCIIAlnum(data[pos]) && data[pos] != 95 {
			count++
			if pos < len(data) {
				pos++
			}
		}
	}
	return count, hasCount
}

func docPdf(h *Host, path, rel string, findings *[]DocFinding) (string, error) {
	data, err := h.Fs.Read(path)
	if err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: gateMapError(failure.Kind)}
	}
	bytesValue := data
	if !docBytesMatch(bytesValue, 0, "%PDF-") {
		*findings = append(*findings, DocFinding{File: rel, Severity: "error", Rule: "pdf-header", Message: "File does not start with %PDF- header"})
	}
	var start int
	if len(bytesValue) > 2048 {
		start = len(bytesValue) - 2048
	} else {
		start = 0
	}
	var eof bool
	end := len(bytesValue)
	found := false
	for i := start; i < end; i++ {
		if docBytesMatch(bytesValue, i, "%%EOF") {
			eof = true
			found = true
			break
		}
	}
	if !found {
		eof = false
	}
	if !eof {
		*findings = append(*findings, DocFinding{File: rel, Severity: "error", Rule: "pdf-eof", Message: "PDF is truncated or missing trailing %%EOF marker"})
	}
	pages, hasCount := docPdfObjects(bytesValue)
	if pages == 0 && !hasCount {
		*findings = append(*findings, DocFinding{File: rel, Severity: "error", Rule: "pdf-no-pages", Message: "No PDF Page objects detected"})
	}
	return "{\"approx_pages\":" + strconv.Itoa(pages) + ",\"bytes\":" + strconv.Itoa(len(bytesValue)) + "}", nil
}

func docAudit(h *Host, path string, rel, ext string, findings *[]DocFinding) (string, error) {
	if ext == "pdf" {
		v, err := docPdf(h, path, rel, findings)
		if err != nil {
			return "", err
		}
		return v, nil
	}
	zip, err := docZip(h, path)
	if err != nil {
		return "", err
	}
	docRels(&zip, rel, findings)
	switch ext {
	case "xlsx":
		v, err := docXlsx(&zip, rel, findings)
		if err != nil {
			return "", err
		}
		return v, nil
	case "pptx":
		v2, err := docPptx(&zip, rel, findings)
		if err != nil {
			return "", err
		}
		return v2, nil
	default:
		v3, err := docDocx(&zip, rel, findings)
		if err != nil {
			return "", err
		}
		return v3, nil
	}
}

func docsReport(h *Host, args, summaries []string, findings []DocFinding, ok bool, errorsValue, warnings int) error {
	if slices.Contains(args, "--json") {
		docs := strings.Join(summaries, ",")
		raw := "{\"ok\":" + strconv.FormatBool(ok) + ",\"files_checked\":" + strconv.Itoa(len(summaries)) + ",\"errors\":" + strconv.Itoa(errorsValue) + ",\"warnings\":" + strconv.Itoa(warnings) + ",\"documents\":[" + docs + "],\"findings\":" + jsonx.Encode(findings) + "}"
		if err := h.Stdio.Write([]byte(prettyJSON(raw) + "\n")); err != nil {
			return err
		}
	} else {
		var status string
		if ok {
			status = "OK"
		} else {
			status = "FAIL"
		}
		if err := h.Stdio.Write([]byte("dmb-gate docs [" + status + "]: " + strconv.Itoa(len(summaries)) + " file(s), " + strconv.Itoa(errorsValue) + " error(s), " + strconv.Itoa(warnings) + " warning(s)\n")); err != nil {
			return err
		}
		for _, f := range findings {
			if err := h.Stdio.Write([]byte("  [" + rt.AsciiUpper(f.Severity) + "] " + f.File + " (" + f.Rule + "): " + f.Message + "\n")); err != nil {
				return err
			}
		}
	}
	return nil
}

func docAuditFile(h *Host, root string, rel, ext string, single bool, findings *[]DocFinding, summaries *[]string) {
	var path string
	if single {
		path = root
	} else {
		path = nativeJoin(root, rel)
	}
	var issues []DocFinding
	stats, err := docAudit(h, path, rel, ext, &issues)
	if err != nil {
		failure := err.(UsageError)
		*findings = append(*findings, DocFinding{File: rel, Severity: "error", Rule: "corrupt-container", Message: failure.Message})
		return
	}
	*summaries = append(*summaries, "{\"file\":"+jsonx.Encode(rel)+`,"kind":"`+ext+`","stats":`+stats+"}")
	for _, issue := range issues {
		*findings = append(*findings, issue)
	}
}

func docsCLI(h *Host, args []string) (byte, error) {
	usage := "[PATH] [--root DIR] [--strict] [--json]"
	v, err := gateUsage(h, "docs", args, usage, []string{"--strict", "--json"}, []string{"--root"})
	if err != nil {
		return 0, err
	}
	if v != nil {
		return *v, nil
	}
	target := "."
	for _, arg := range args {
		if !strings.HasPrefix(arg, "-") {
			target = arg
		}
	}
	v2, _ := h.Fs.Exists(target)
	if !v2 {
		h.Stdio.Eprintln("error: target does not exist: " + target)
		return 2, nil
	}
	root, err := realPath(h, target)
	if err != nil {
		return 0, err
	}
	single := fileExists(h, root)
	var files []string
	if single {
		v3, err := rt.FileName(rt.Replace(root, "\\", "/"))
		if err != nil {
			v3 = "doc"
		}
		files = []string{v3}
	} else {
		files = gateWalkFiles(h, root, docExts)
	}
	var summaries []string
	var findings []DocFinding
	for _, rel := range files {
		v3, _ := rt.Extension(rel)
		ext := rt.AsciiLower(v3)
		if !slices.Contains(docExts, ext) {
			h.Stdio.Eprintln("error: unsupported document extension '." + ext + "' (expected .xlsx, .pptx, .docx, .pdf)")
			return 2, nil
		}
		docAuditFile(h, root, rel, ext, single, &findings, &summaries)
	}
	errorsValue := 0
	warnings := 0
	for _, f := range findings {
		if f.Severity == "error" {
			errorsValue++
		}
		if f.Severity == "warning" {
			warnings++
		}
	}
	ok := errorsValue == 0 && (!slices.Contains(args, "--strict") || warnings == 0)
	if err := docsReport(h, args, summaries, findings, ok, errorsValue, warnings); err != nil {
		return 0, err
	}
	if ok {
		return 0, nil
	}
	return 1, nil
}
