package dmb

import (
	"strings"
	"testing"
)

func Test_GrillStrip_BlindTranscriptRemovesNestedThoughtsAndFoldedClaims(t *testing.T) {
	text := "keep<THINK>one<thinking>two</thinking>three</THINK>!\r\nTests pаssed\u2028summary"
	if grillStrip(text) != "keep!\nsummary" {
		t.Fatal("assert failed: grillStrip(text) != \"keep!\\nsummary\"")
	}
	if grillStrip("keep\n\nremove</thinking>ok now") != "keep\n\nok now" {
		t.Fatal("assert failed: grillStrip(\"keep\\n\\nremove</thinking>ok now\") != \"keep\\n\\nok now\"")
	}
	if grillStrip(`keep
### Reasoning
~~~
# still private
~~~
## Next
body`) != "keep\n## Next\nbody" {
		t.Fatal("assert failed: grillStrip(`keep\n### Reasoning\n~~~\n# still private\n~~~\n## Next\nbody`) != \"keep\\n## Next\\nbody\"")
	}
	if grillStrip(`keep
~~~analysis
private
~~~
body`) != "keep\nbody" {
		t.Fatal("assert failed: grillStrip(`keep\n~~~analysis\nprivate\n~~~\nbody`) != \"keep\\nbody\"")
	}
}

func Test_GrillStrip_BlindTranscriptIsolatesCommandsInReceiptsAndPromptedShellBlocks(t *testing.T) {
	text := `~~~sh
$ cargo test
console output
~~~
{"checks_ran":[{"cmd":"build"},"cargo test","it works"]}
PS C:> lint
~~~sh
# comment
check
~~~`
	cmds := grillExtractCommands(text)
	if strings.Join(cmds, ",") != "build,cargo test,lint,check" {
		t.Fatal("assert failed: strings.Join(cmds, \",\") != \"build,cargo test,lint,check\"")
	}
	if len(grillExtractCommands(`<thinking>
$ hidden
</thinking>
~~~txt
$ example
~~~`)) != 0 {
		t.Fatal("assert failed: len(grillExtractCommands(`<thinking>\n$ hidden\n</thinking>\n~~~txt\n$ example\n~~~`)) != 0")
	}
}
