package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_LoadCLI_LoadRunExplainsWhatIsMissing(t *testing.T) {
	ok, err := loadRequest([]string{"--cores", "3", "--who", "tests", "--land", "--", "npm", "test"}, 32)
	if err != nil {
		t.Fatal(err)
	}
	if !(ok.Cores == 3 && ok.Who == "tests" && ok.Kind == loadLanding && len(ok.Command) == 2) {
		t.Fatal("assert failed: !(ok.Cores == 3 && ok.Who == \"tests\" && ok.Kind == loadLanding && len(ok.Command) == 2)")
	}
	v, err := loadRequest([]string{"--", "cargo"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if v.Cores != 1 {
		t.Fatal("assert failed: v.Cores != 1")
	}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "npm test", B: "put -- before the command to run"}, rt.Tuple2[string, string]{A: "--", B: "name a command to run after --"}, rt.Tuple2[string, string]{A: "--who -- x", B: "--who needs a value"}, rt.Tuple2[string, string]{A: "--cores 0 -- x", B: "--cores must be a whole number above 0"}, rt.Tuple2[string, string]{A: "--land --alone -- x", B: "unexpected argument --alone"}} {
		said := ""
		if _, err := loadRequest(rt.Split(item.A, " "), 32); err != nil {
			failure := err.(UsageError)
			said = failure.Message
			continue
		}
		if said != item.B {
			t.Fatal("assert failed: said != item.B")
		}
	}
}
