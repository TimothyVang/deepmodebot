package dmb

import (
	"math"
	"testing"
)

func Test_Footage_FootageFindsStillsBlackAndSingleWrongFrames(t *testing.T) {
	if len(footagePictureFaults(footageScene(90, footageMoving), 1.0)) != 0 {
		t.Fatal("assert failed: len(footagePictureFaults(footageScene(90, footageMoving), 1.0)) != 0")
	}
	still := footagePictureFaults(footageScene(60, func(_ int, at int) byte { return byte(at%200 + 20) }), 1.0)
	if !(len(still) == 1 && still[0].Kind == "freeze") {
		t.Fatal("assert failed: !(len(still) == 1 && still[0].Kind == \"freeze\")")
	}
	black := footagePictureFaults(footageScene(60, func(_ int, _ int) byte { return 4 }), 1.0)
	if !(len(black) == 1 && black[0].Kind == "black") {
		t.Fatal("assert failed: !(len(black) == 1 && black[0].Kind == \"black\")")
	}
	flash := footagePictureFaults(footageScene(40, func(frame int, at2 int) byte {
		if frame == 20 {
			return 250
		}
		return byte(100 + at2%30)
	}), 5.0)
	if !(len(flash) == 1 && flash[0].Kind == "flash") {
		t.Fatal("assert failed: !(len(flash) == 1 && flash[0].Kind == \"flash\")")
	}
	if !(math.Abs(flash[0].Start-20.0/30.0) < 0.001) {
		t.Fatal("assert failed: !(math.Abs(flash[0].Start - 20.0 / 30.0) < 0.001)")
	}
}

func Test_Footage_FootageTellsBlinkingFromMoving(t *testing.T) {
	blinking := footagePictureFaults(footageScene(60, func(frame int, at int) byte {
		if at/160 < 9 && at%160 < 8 && frame%4 < 2 {
			return 200
		}
		return 50
	}), 9.0)
	if !(len(blinking) == 1 && blinking[0].Kind == "flicker") {
		t.Fatal("assert failed: !(len(blinking) == 1 && blinking[0].Kind == \"flicker\")")
	}
	if blinking[0].Detail != "blinks at 0 to 5% across, 0 to 10% down" {
		t.Fatalf("%s", "assert failed: blinking[0].Detail != \"blinks at 0 to 5% across, 0 to 10% down\"")
	}
	hopping := footagePictureFaults(footageScene(60, func(frame2 int, at2 int) byte {
		column := at2 % 160 / 8
		if at2/160 < 9 {
			var v int
			if frame2%4 < 2 {
				v = 0
			} else {
				v = 2
			}
			if column == v {
				return 200
			}
		}
		return 50
	}), 9.0)
	if len(hopping) != 0 {
		t.Fatal("assert failed: len(hopping) != 0")
	}
}

func Test_Footage_FootageHearsSilenceAndClipping(t *testing.T) {
	sound := FootageSound{Level: []float64{}, Cut: []bool{}}
	for at := range 400 {
		var v float64
		if at < 200 {
			v = 0.5
		} else {
			v = 0.0
		}
		sound.Level = append(sound.Level, v)
		sound.Cut = append(sound.Cut, at >= 10 && at < 20)
	}
	found := footageSoundFaults(sound, 1.0, 5.0)
	if len(found) != 2 {
		t.Fatal("assert failed: len(found) != 2")
	}
	if !(found[0].Kind == "clipping" && found[0].Detail == "the wave is cut off in 10 moments, at up to -6 dB") {
		t.Fatal("assert failed: !(found[0].Kind == \"clipping\" && found[0].Detail == \"the wave is cut off in 10 moments, at up to -6 dB\")")
	}
	if !(found[1].Kind == "silence" && found[1].Start == 2.0 && found[1].End == 5.0) {
		t.Fatal("assert failed: !(found[1].Kind == \"silence\" && found[1].Start == 2.0 && found[1].End == 5.0)")
	}
}

func Test_Footage_AFaultTheGoodFootageHasTooIsExpected(t *testing.T) {
	left := footageNew([]FootageFault{footageDark(1.2, 2.3), footageDark(1.2, 4.0), footageDark(7.0, 7.5)}, []FootageFault{footageDark(1.0, 2.0)})
	if !(len(left) == 2 && left[0].End == 4.0) {
		t.Fatal("assert failed: !(len(left) == 2 && left[0].End == 4.0)")
	}
}
