package dmb

import (
	"testing"
)

func Test_GithubInstallCheck_GitHubInstallReadinessRequiresConfiguredAppAgentGitGhAndOpenssl(t *testing.T) {
	missing := GhbToolCheck{Name: "npm", OK: false, Detail: "missing"}
	tools := []GhbToolCheck{missing, GhbToolCheck{Name: "gh-auth", OK: false, Detail: "no login"}}
	if !ghbReady(tools, []string{"omp"}, true) {
		t.Fatal("assert failed: !ghbReady(tools, []string{\"omp\"}, true)")
	}
	if !(!ghbReady(tools, []string{}, true) && !ghbReady(tools, []string{"omp"}, false)) {
		t.Fatal("assert failed: !(!ghbReady(tools, []string{}, true) && !ghbReady(tools, []string{\"omp\"}, false))")
	}
	tools = append(tools, GhbToolCheck{Name: "openssl", OK: false, Detail: "missing"})
	if ghbReady(tools, []string{"omp"}, true) {
		t.Fatal("assert failed: ghbReady(tools, []string{\"omp\"}, true)")
	}
}
