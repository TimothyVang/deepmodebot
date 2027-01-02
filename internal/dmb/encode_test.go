package dmb

import (
	"testing"
)

func Test_Encode_EncodeScopesCodecsAndFiltersToIndividualFFmpegOutputs(t *testing.T) {
	js := `spawn('ffmpeg', ['-i','in.mp4','frame.png']);
ffmpeg.exec(['-i','in.mov','-pix_fmt','yuv420p','one.mp4','two.mp4']);
exec('ffmpeg -i raw.wav -c:a aac -af loudnorm one.m4a');
execFile('ffmpeg',['-i','in.mov','-c:v','copy','-c:a','aac','two.mov']);
spawn('ffmpeg', ['-i', 'video.mp4', '-c', 'copy', 'backup.mp4']);`
	outputs := encodeEncodes(js)
	if len(outputs) != 6 {
		t.Fatal("assert failed: len(outputs) != 6")
	}
	for i := range len(outputs) {
		if !(outputs[i].MissingYuv420p == (i == 2)) {
			t.Fatal("assert failed: !(outputs[i].MissingYuv420p == (i == 2))")
		}
		if !(outputs[i].UnnormalizedAudio == (i == 4)) {
			t.Fatal("assert failed: !(outputs[i].UnnormalizedAudio == (i == 4))")
		}
	}
	if craftLine(craftLines(js), outputs[4].Offset) != 4 {
		t.Fatal("assert failed: craftLine(craftLines(js), outputs[4].Offset) != 4")
	}
}

func Test_Encode_EncodeSkipsQuotedExamplesAndPythonComments(t *testing.T) {
	py := `"""from manim import *
random.random()"""
# subprocess.run(['ffmpeg', '-c:v', 'libx264', 'fake.mp4'])
subprocess.run(['FFMPEG.EXE', '-i', 'clip#1.png', 'live.mp4']) # yuv420p`
	outputs := encodeEncodes(craftPythonSource(py))
	if !(len(outputs) == 1 && outputs[0].MissingYuv420p) {
		t.Fatal("assert failed: !(len(outputs) == 1 && outputs[0].MissingYuv420p)")
	}
	if craftLine(craftLines(py), outputs[0].Offset) != 4 {
		t.Fatal("assert failed: craftLine(craftLines(py), outputs[0].Offset) != 4")
	}
	if len(encodeEncodes("\"exec('ffmpeg clip.mp4')\"")) != 0 {
		t.Fatal("assert failed: len(encodeEncodes(\"\\\"exec('ffmpeg clip.mp4')\\\"\")) != 0")
	}
	if len(encodeEncodes("ffmpeg.run('-an','-c:v','libx264','-pix_fmt','yuv420p','out.mov')")) != 1 {
		t.Fatal("assert failed: len(encodeEncodes(\"ffmpeg.run('-an','-c:v','libx264','-pix_fmt','yuv420p','out.mov')\")) != 1")
	}
}
