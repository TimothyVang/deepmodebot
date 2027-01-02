package sys

import (
	"slices"
	"testing"
)

func TestChildEnvKeepsTheLastEntry(t *testing.T) {
	got := childEnv([]string{"AA=1", "ZZ=first", "bb=low", "AA=2", "BB=up", "cc=", "Cc=x", "=C:=C:\\dir"})
	want := []string{"=C:=C:\\dir", "AA=2", "BB=up", "Cc=x", "ZZ=first"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
