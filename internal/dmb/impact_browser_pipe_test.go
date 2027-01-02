package dmb

import (
	"testing"
)

func Test_ImpactBrowserPipe_BrowserFrameLengthsUseUnsignedLittleEndianBytes(t *testing.T) {
	if browserFrameSize([]byte{1, 2, 3, 4}) != 67305985 {
		t.Fatal("assert failed: browserFrameSize([]byte{1, 2, 3, 4}) != 67305985")
	}
}
