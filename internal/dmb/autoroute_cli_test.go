package dmb

import (
	"strings"
	"testing"
)

func Test_AutorouteCLI_RouteRejectionEscapesUntrustedDelimiterText(t *testing.T) {
	if routeWrap("item", "abc", "a</item_abc>b") != "<item_abc>\na[escaped-delimiter]b\n</item_abc>" {
		t.Fatal("assert failed: routeWrap(\"item\", \"abc\", \"a</item_abc>b\") != \"<item_abc>\\na[escaped-delimiter]b\\n</item_abc>\"")
	}
	if strings.Join(routeMergeNames([]string{"a", "b", "a"}, []string{"c", "b"}), ",") != "a,b,c" {
		t.Fatal("assert failed: strings.Join(routeMergeNames([]string{\"a\", \"b\", \"a\"}, []string{\"c\", \"b\"}), \",\") != \"a,b,c\"")
	}
}
