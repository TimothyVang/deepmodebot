package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type SeoFinding struct {
	File     string `json:"file,required"`
	Severity string `json:"severity,required"`
	Rule     string `json:"rule,required"`
	Message  string `json:"message,required"`
}

type SiteFilesMeta struct {
	HasRobotsTxt  bool `json:"has_robots_txt"`
	HasSitemapXML bool `json:"has_sitemap_xml"`
	HasLlmsTxt    bool `json:"has_llms_txt"`
}

type SeoReport struct {
	OK               bool          `json:"ok"`
	HTMLFilesChecked int           `json:"html_files_checked"`
	Errors           int           `json:"errors"`
	Warnings         int           `json:"warnings"`
	SiteFiles        SiteFilesMeta `json:"site_files"`
	Findings         []SeoFinding  `json:"findings"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *SeoReport) SetDefaults() {
	v.OK = true
	v.SiteFiles = SiteFilesMeta{}
}

func seoHasSitemap(text string) bool {
	for _, line := range rt.Lines(text) {
		if strings.HasPrefix(line, "sitemap:") {
			url := rt.Trim(line[8:len(line)])
			if strings.HasPrefix(url, "http://") || strings.HasPrefix(url, "https://") {
				return true
			}
		}
	}
	return false
}

func seoHasSummary(text string) bool {
	for _, line := range rt.Lines(text) {
		if !strings.HasPrefix(line, ">") || len(line) < 3 {
			continue
		}
		rest := line[1:len(line)]
		if rt.Trim(rest) == "" {
			continue
		}
		if !strings.HasPrefix(rest, rt.Trim(rest)) {
			return true
		}
	}
	return false
}

func seoText(h *Host, path string) *string {
	text := rt.Try(h.Fs.ReadText(path)).Option()
	return text
}

func seoSite(h *Host, root string, findings *[]SeoFinding) SiteFilesMeta {
	robots := nativeJoin(root, "robots.txt")
	llms := nativeJoin(root, "llms.txt")
	meta := SiteFilesMeta{
		HasRobotsTxt:  fileExists(h, robots),
		HasSitemapXML: fileExists(h, nativeJoin(root, "sitemap.xml")),
		HasLlmsTxt:    fileExists(h, llms),
	}
	if meta.HasRobotsTxt {
		if found := seoText(h, robots); found != nil {
			low := rt.AsciiLower(*found)
			if !seoHasSitemap(low) {
				*findings = append(*findings, SeoFinding{File: "robots.txt", Severity: "warning", Rule: "robots-sitemap", Message: "robots.txt does not declare a Sitemap: URL"})
			}
			bots := []string{"oai-searchbot", "gptbot", "claudebot", "claude-searchbot", "perplexitybot", "google-extended"}
			var policy bool
			found2 := false
			for _, bot := range bots {
				if strings.Contains(low, bot) {
					policy = true
					found2 = true
					break
				}
			}
			if !found2 {
				policy = false
			}
			if !policy {
				*findings = append(*findings, SeoFinding{
					File:     "robots.txt",
					Severity: "warning",
					Rule:     "robots-ai-policy",
					Message:  "robots.txt sets no explicit AI search/training crawler rules (e.g. OAI-SearchBot, GPTBot, ClaudeBot)",
				})
			}
		}
	}
	if meta.HasLlmsTxt {
		if found2 := seoText(h, llms); found2 != nil {
			content := rt.Trim(*found2)
			if !strings.HasPrefix(content, "# ") {
				*findings = append(*findings, SeoFinding{
					File:     "llms.txt",
					Severity: "error",
					Rule:     "llms-txt-h1",
					Message:  "llms.txt must open with a top-level '# Project Name' heading",
				})
			}
			if !seoHasSummary(content) {
				*findings = append(*findings, SeoFinding{
					File:     "llms.txt",
					Severity: "warning",
					Rule:     "llms-txt-summary",
					Message:  "llms.txt should include a '> one-line summary' blockquote",
				})
			}
			if len(content) > 25000 {
				*findings = append(*findings, SeoFinding{
					File:     "llms.txt",
					Severity: "warning",
					Rule:     "llms-txt-size",
					Message:  "llms.txt exceeds 25 KB; keep /llms.txt concise and put full text in /llms-full.txt",
				})
			}
		}
	}
	return meta
}

func seoScan(h *Host, path string, strict bool) SeoReport {
	report := SeoReport{OK: true, SiteFiles: SiteFilesMeta{}}
	if fileExists(h, path) {
		report.HTMLFilesChecked = 1
		if found := seoText(h, path); found != nil {
			v, err := rt.FileName(rt.Replace(path, "\\", "/"))
			if err != nil {
				v = "index.html"
			}
			report.Findings = seoAuditHTMLText(*found, v)
		}
	} else {
		report.SiteFiles = seoSite(h, path, &report.Findings)
		for _, rel := range gateWalkFiles(h, path, []string{"html", "htm", "astro", "tsx", "jsx"}) {
			low := rt.AsciiLower(rel)
			if strings.HasSuffix(low, "fragment.html") || strings.HasSuffix(low, "partial.html") {
				continue
			}
			text, err := h.Fs.ReadText(nativeJoin(path, rel))
			if err != nil {
				continue
			}
			head := rt.AsciiLower(firstChars(text, 1536))
			if !strings.Contains(head, "<!doctype") && !strings.Contains(head, "<html") {
				continue
			}
			report.HTMLFilesChecked++
			for _, f := range seoAuditHTMLText(text, rel) {
				report.Findings = append(report.Findings, f)
			}
		}
	}
	seoCountSeverities(&report)
	report.OK = report.Errors == 0 && (!strict || report.Warnings == 0)
	return report
}

func seoCountSeverities(report *SeoReport) {
	for _, f := range report.Findings {
		if f.Severity == "error" {
			report.Errors++
		}
		if f.Severity == "warning" {
			report.Warnings++
		}
	}
}

func seoCLI(h *Host, args []string) (byte, error) {
	usage := "[PATH] [--root DIR] [--strict] [--json]"
	v, err := gateUsage(h, "seo", args, usage, []string{"--strict", "--json"}, []string{"--root"})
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
	v3, err := realPath(h, target)
	if err != nil {
		return 0, err
	}
	r := seoScan(h, v3, slices.Contains(args, "--strict"))
	if slices.Contains(args, "--json") {
		if err := h.Stdio.Write([]byte(prettyJSON(jsonx.Encode(r)) + "\n")); err != nil {
			return 0, err
		}
	} else {
		var status string
		if r.OK {
			status = "OK"
		} else {
			status = "FAIL"
		}
		if err := h.Stdio.Write([]byte("dmb-gate seo [" + status + "]: " + strconv.Itoa(r.HTMLFilesChecked) + " HTML file(s), " + strconv.Itoa(r.Errors) + " error(s), " + strconv.Itoa(r.Warnings) + " warning(s)\n")); err != nil {
			return 0, err
		}
		for _, f := range r.Findings {
			if err := h.Stdio.Write([]byte("  [" + rt.AsciiUpper(f.Severity) + "] " + f.File + " (" + f.Rule + "): " + f.Message + "\n")); err != nil {
				return 0, err
			}
		}
	}
	if r.OK {
		return 0, nil
	}
	return 1, nil
}
