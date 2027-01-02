package dmb

import (
	"strings"
	"testing"
)

func Test_WorldCLI_AWorldNameCannotCarryShellText(t *testing.T) {
	fine := []string{"default", "cart-3", "a.b_c"}
	wrong := []string{"", "-x", ".x", "a b", "a;b", "a$b", strings.Repeat("x", 65)}
	for _, name := range fine {
		if !worldNameFits(name) {
			t.Fatal("assert failed: !worldNameFits(name)")
		}
	}
	for _, name2 := range wrong {
		if worldNameFits(name2) {
			t.Fatal("assert failed: worldNameFits(name2)")
		}
	}
}
