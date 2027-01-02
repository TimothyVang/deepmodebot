package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ReviewRuntimeCapture_ReviewRuntimeNormalizesLineEndingsWhileKeepingRawCaptureFiles(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/run"); err != nil {
		t.Fatal(err)
	}
	if err := workflowWriteNew(h, "/run/stdout.txt", []byte("a\r\nb\rc")); err != nil {
		t.Fatal(err)
	}
	v, err := rvStreamText(h, "/run/stdout.txt")
	if err != nil {
		t.Fatal(err)
	}
	if v != "a\nb\nc" {
		t.Fatal("assert failed: v != \"a\\nb\\nc\"")
	}
	v2, err := h.Fs.ReadText("/run/stdout.txt")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "a\r\nb\rc" {
		t.Fatal("assert failed: v2 != \"a\\r\\nb\\rc\"")
	}
}
