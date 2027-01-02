package dmb

import (
	"strings"
	"testing"
)

func Test_SecConfig_WranglerNamesPlaceholdersAndCommentsAreNotCredentials(t *testing.T) {
	rules := secRules()
	src := `# API_KEY = "abcdefghij"
SECRET_NAME = "my-secret-name"
API_KEY = "${API_KEY}"
AUTH_TOKEN = "your_token_here"
STRIPE_SECRET_KEY = "supersecretvalue123"
`
	rows := secScanWrangler(rules, "wrangler.toml", src)
	if !(len(rows) == 1 && rows[0].Line == 5) {
		t.Fatal("assert failed: !(len(rows) == 1 && rows[0].Line == 5)")
	}
}

func Test_SecConfig_WorkflowRunBlocksEndBeforeSiblingEnvValues(t *testing.T) {
	rules := secRules()
	sha := strings.Repeat("a", 40)
	src := "steps:\n  - uses: Actions/checkout@v4\n  - uses: x/y@" + sha + `
  - uses: ./local
  - run: |
      echo ${{ github.event.comment.body }}
    env:
      BODY: ${{ github.event.comment.body }}
`
	rows := secScanWorkflow(rules, ".github/workflows/ci.yml", src)
	if len(rows) != 1 {
		t.Fatal("assert failed: len(rows) != 1")
	}
	if !(rows[0].Rule == "gha-script-injection" && rows[0].Line == 6) {
		t.Fatal("assert failed: !(rows[0].Rule == \"gha-script-injection\" && rows[0].Line == 6)")
	}
}
