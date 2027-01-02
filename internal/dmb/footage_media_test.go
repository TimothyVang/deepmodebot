package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_FootageMedia_FootageReadsTheFrameRate(t *testing.T) {
	if !(rt.Or(footageRate("video,60000/1001"), 0.0) > 59.9) {
		t.Fatal("assert failed: !(rt.Or(footageRate(\"video,60000/1001\"), 0.0) > 59.9)")
	}
	if rt.Or(footageRate("video,30/1,"), 0.0) != 30.0 {
		t.Fatal("assert failed: rt.Or(footageRate(\"video,30/1,\"), 0.0) != 30.0")
	}
	if footageRate("video,0/0") != nil {
		t.Fatal("assert failed: footageRate(\"video,0/0\") != nil")
	}
	if footageRate("audio,0/0") != nil {
		t.Fatal("assert failed: footageRate(\"audio,0/0\") != nil")
	}
}
