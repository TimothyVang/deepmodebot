package dmb

import (
	"testing"
)

func Test_TrendingNet_TrendingSearchEncodesTheQueryAndNormalizesOrganizations(t *testing.T) {
	if trendingForm("topic:c++ stars:>100") != "topic%3Ac%2B%2B+stars%3A%3E100" {
		t.Fatalf("%s", "assert failed: trendingForm(\"topic:c++ stars:>100\") != \"topic%3Ac%2B%2B+stars%3A%3E100\"")
	}
	if trendingOrg("https://github.com/orgs/Example/repositories") != "Example" {
		t.Fatal("assert failed: trendingOrg(\"https://github.com/orgs/Example/repositories\") != \"Example\"")
	}
}
