package dmb

import (
	"strings"
	"testing"
)

func Test_GrillBundle_GrillClaimWarningsPreserveTheMatchedText(t *testing.T) {
	if strings.Join(grillClaims("Always works. There are zero bugs."), ",") != "Always works,zero bugs" {
		t.Fatal("assert failed: strings.Join(grillClaims(\"Always works. There are zero bugs.\"), \",\") != \"Always works,zero bugs\"")
	}
}
