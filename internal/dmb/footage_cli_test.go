package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_FootageCLI_FootageOptionsSayWhatIsWrong(t *testing.T) {
	ok, err := footageOptions([]string{"run.mp4", "--freeze", "4", "--allow", "mute, freeze", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	if !(ok.Recording == "run.mp4" && ok.Freeze == 4.0 && ok.Silence == 3.0 && rt.Equal(ok.Allow, []string{"mute", "freeze"}) && ok.JSON) {
		t.Fatal("assert failed: !(ok.Recording == \"run.mp4\" && ok.Freeze == 4.0 && ok.Silence == 3.0 && rt.Equal(ok.Allow, []string{\"mute\", \"freeze\"}) && ok.JSON)")
	}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "--json", B: "name a recording"}, rt.Tuple2[string, string]{A: "a.mp4 b.mp4", B: "unexpected argument b.mp4"}, rt.Tuple2[string, string]{A: "a.mp4 --good", B: "--good needs a value"}, rt.Tuple2[string, string]{A: "a.mp4 --allow blur", B: "there is no fault called blur"}, rt.Tuple2[string, string]{A: "a.mp4 --freeze 0", B: "--freeze needs a number of seconds"}} {
		said := ""
		if _, err := footageOptions(rt.Split(item.A, " ")); err != nil {
			failure := err.(UsageError)
			said = failure.Message
			continue
		}
		if said != item.B {
			t.Fatal("assert failed: said != item.B")
		}
	}
}

func Test_FootageCLI_FootageShowsEachPictureFaultAndSomeOfTheRest(t *testing.T) {
	faults := []FootageFault{FootageFault{Kind: "flash", Start: 0.02, End: 0.05, Detail: ""}, FootageFault{Kind: "freeze", Start: 4.0, End: 8.0, Detail: ""}, FootageFault{Kind: "silence", Start: 1.0, End: 9.0, Detail: ""}}
	moments := footageMoments(faults, 12.0)
	if !(len(moments) == 8 && moments[0].At == 0.0 && moments[0].InARow) {
		t.Fatal("assert failed: !(len(moments) == 8 && moments[0].At == 0.0 && moments[0].InARow)")
	}
	if !(moments[4].What == "freeze" && moments[4].At == 6.0) {
		t.Fatal("assert failed: !(moments[4].What == \"freeze\" && moments[4].At == 6.0)")
	}
}
