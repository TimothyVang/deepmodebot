package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ChartMarks_StatechartMarksExcludeFramedOutputAndRequireTheExactRunTag(t *testing.T) {
	mark := `<<"chart", <<2>>, {"Bad"}>>`
	input := mark + "\n@!@!@STARTMSG 2132:1 @!@!@\n" + mark + "\n@!@!@ENDMSG 2132 @!@!@\n"
	input += ("<<\"chart2\", <<3>>, {\"Bad\"}>>\nx " + mark + "\n")
	marks, err := chartReadMarks(chartMessages(input), "chart")
	if err != nil {
		t.Fatal(err)
	}
	v2 := simJSON(marks)
	v, err := jsonx.Parse(`[{"values":[2],"broken":["Bad"]}]`)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != simJSON(v) {
		t.Fatal("assert failed: v2 != simJSON(v)")
	}
}

func Test_ChartMarks_StatechartMarksPreserveNestedAndMultilineValuesAndQuotedSeparators(t *testing.T) {
	input := `<< "tag",
  <<constructor, "λ,>>", {1, 2}>>,
  {"First", "Second"} >>
`
	marks, err := chartReadMarks(chartMessages(input), "tag")
	if err != nil {
		t.Fatal(err)
	}
	expected, err := jsonx.Parse(`[{"values":[{"kind":"model","name":"constructor"},"λ,>>",{"kind":"set","members":[1,2]}],"broken":["First","Second"]}]`)
	if err != nil {
		t.Fatal(err)
	}
	if simJSON(marks) != simJSON(expected) {
		t.Fatal("assert failed: simJSON(marks) != simJSON(expected)")
	}
}

func Test_ChartMarks_StatechartRejectsMalformedAndInterruptedTaggedMarks(t *testing.T) {
	for _, body := range []string{"[x |-> 1, y |-> 2], {\"Inv\"}", "1", "<<1>>, <<\"Inv\">>", "<<1>>, {1}", "<<1>>, {\"Inv\"}, 2"} {
		text := "<<\"chart\", " + body + ">>\n"
		result := rt.Try(chartReadMarks(chartMessages(text), "chart"))
		if result.Err == nil {
			if !false {
				t.Fatal("assert failed: !false")
			}
			continue
		}
		errValue := result.Err.(UsageError)
		if errValue.Message != chartBadMark(text).Message {
			t.Fatal("assert failed: errValue.Message != chartBadMark(text).Message")
		}
	}
	cut := `<<"chart",
  <<1, 2>>,
`
	result := rt.Try(chartReadMarks(chartMessages(cut), "chart"))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	errValue := result.Err.(UsageError)
	if !strings.HasSuffix(errValue.Message, "which rules it breaks:\n"+cut) {
		t.Fatal("assert failed: !strings.HasSuffix(errValue.Message, \"which rules it breaks:\\n\" + cut)")
	}
}
