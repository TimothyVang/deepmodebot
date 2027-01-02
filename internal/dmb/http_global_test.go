package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HTTPGlobal_GlobalSSEPreservesEventBoundariesAndSeparatesTheWaitResponseAcrossSplitReads(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
	raw := `event: updates
data: {"text":"🙂"}

event: end
data: {}

`
	payload := raw + "200\n{}"
	bytesValue := []byte(payload)
	for cut := range len(raw) + 1 {
		state := EventDecoder{Partial: []byte(nil)}
		var frames []string
		if globalDecode(h, &state, "th", "id", bytesValue[:cut], &frames) != cut {
			t.Fatal("assert failed: globalDecode(h, &state, \"th\", \"id\", bytesValue[:cut], &frames) != cut")
		}
		if globalDecode(h, &state, "th", "id", bytesValue[cut:len(bytesValue)], &frames) != len(raw)-cut {
			t.Fatal("assert failed: globalDecode(h, &state, \"th\", \"id\", bytesValue[cut:len(bytesValue)], &frames) != len(raw) - cut")
		}
		if !(len(frames) == 2 && strings.Contains(frames[0], `"text":"🙂"`) && strings.HasPrefix(frames[1], "event: end\n")) {
			t.Fatal("assert failed: !(len(frames) == 2 && strings.Contains(frames[0], `\"text\":\"🙂\"`) && strings.HasPrefix(frames[1], \"event: end\\n\"))")
		}
	}
}
