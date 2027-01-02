package dmb

import (
	"testing"
)

func Test_ImpactCompress_SkillCompactionPreservesMetadataCodeGuardedTextAndLineEndings(t *testing.T) {
	head := `---
| a | b |
---
~~~
| a | b |
~~~
| Do not | edit |

`
	result := impactCompact(head + "Again\r\n\r\nAgain\r\n\r\n| a | b |\r\n")
	if result.Text != head+"Again\r\n\r\n\r\n| a|b |\r\n" {
		t.Fatal("assert failed: result.Text != head + \"Again\\r\\n\\r\\n\\r\\n| a|b |\\r\\n\"")
	}
	if !(len(result.Removed) == 1 && len(result.Replacements) == 1) {
		t.Fatal("assert failed: !(len(result.Removed) == 1 && len(result.Replacements) == 1)")
	}
	for _, line := range []string{"must work", "1. test", "- item", "a@example.com", "https://x", "Only this", "[x]"} {
		text := line + "\n\n" + line + "\n"
		if impactCompact(text).Text != text {
			t.Fatal("assert failed: impactCompact(text).Text != text")
		}
	}
}
