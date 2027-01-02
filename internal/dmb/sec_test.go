package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_Sec_ARepositoryScanReportsWorkflowCredentialInjectionAndBrowserRisks(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Tasks = rt.Tasks(1)
	if err := h.Fs.MakeDirAll("/repo/.github/workflows"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.github/workflows/ci.yml", `on:
  pull_request_target:
jobs:
  build:
    steps:
      - uses: thirdparty/action@v1
        with:
          ref: ${{ github.event.pull_request.head.sha }}
      - run: echo ${{ github.event.issue.title }}
`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/wrangler.toml", `[vars]
STRIPE_SECRET_KEY = "supersecretvalue123"
`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/app.py", `import yaml, pickle, subprocess, requests
yaml.load(raw)
pickle.loads(buf)
if expected_hmac == user_sig: pass
cursor.execute(f"SELECT * FROM users WHERE id={uid}")
subprocess.run(f"ls {path}", shell=True)
requests.get(f"https://{host}/a", verify=False)
`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/web.tsx", "const a = { dangerouslyAllowBrowser: true };\nconst b = process.env.NEXT_PUBLIC_STRIPE_SECRET;\nel.innerHTML = `<b>${user}</b>`;\n"); err != nil {
		t.Fatal(err)
	}
	report := secScan(h, "/repo", false)
	if !(!report.OK && report.FilesScanned == 4) {
		t.Fatal("assert failed: !(!report.OK && report.FilesScanned == 4)")
	}
	var found rt.Set[string]
	for _, row := range report.Findings {
		if !strings.HasPrefix(row.Cwe, "CWE-") {
			t.Fatal("assert failed: !strings.HasPrefix(row.Cwe, \"CWE-\")")
		}
		found.Insert(row.Rule)
	}
	var missing []string
	for _, rule := range []string{"gha-prt-untrusted-checkout", "gha-unpinned-action", "gha-script-injection", "wrangler-vars-secret", "unsafe-yaml-load", "unsafe-pickle-loads", "non-constant-time-secret-eq", "sql-fstring-interpolation", "subprocess-shell-fstring", "ssrf-unvalidated-fetch", "tls-verify-disabled", "llm-sdk-browser-key-exposure", "client-bundle-secret-env", "xss-inner-html"} {
		if !found.Has(rule) {
			missing = append(missing, rule)
		}
	}
	if !rt.Equal(missing, []string{}) {
		t.Fatal("assert failed: !rt.Equal(missing, []string{})")
	}
}

func Test_Sec_WarningsFailOnlyAStrictScan(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Tasks = rt.Tasks(1)
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/handler.py", "subprocess.run(f'echo {label}', shell=True, timeout=10)\n"); err != nil {
		t.Fatal(err)
	}
	report := secScan(h, "/repo", false)
	if !(report.OK && report.Warnings == 1 && report.Findings[0].Rule == "subprocess-shell-fstring") {
		t.Fatal("assert failed: !(report.OK && report.Warnings == 1 && report.Findings[0].Rule == \"subprocess-shell-fstring\")")
	}
	if secScan(h, "/repo", true).OK {
		t.Fatal("assert failed: secScan(h, \"/repo\", true).OK")
	}
}
