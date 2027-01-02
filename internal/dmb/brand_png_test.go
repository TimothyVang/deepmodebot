package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_BrandPng_BrandPreviewRGBAcceptsSixHexDigitsWithOptionalLeadingHashes(t *testing.T) {
	if !rt.Equal(brandRgb("#aBcDeF"), []byte{171, 205, 239}) {
		t.Fatal("assert failed: !rt.Equal(brandRgb(\"#aBcDeF\"), []byte{171, 205, 239})")
	}
	if !rt.Equal(brandRgb("##0180ff"), []byte{1, 128, 255}) {
		t.Fatal("assert failed: !rt.Equal(brandRgb(\"##0180ff\"), []byte{1, 128, 255})")
	}
	if !rt.Equal(brandRgb("f00"), []byte{0, 0, 0}) {
		t.Fatal("assert failed: !rt.Equal(brandRgb(\"f00\"), []byte{0, 0, 0})")
	}
	if !rt.Equal(brandRgb("zz0000"), []byte{0, 0, 0}) {
		t.Fatal("assert failed: !rt.Equal(brandRgb(\"zz0000\"), []byte{0, 0, 0})")
	}
}

func Test_BrandPng_BrandPNGHasDeterministicIHDRStoredIDATAndIENDChecksums(t *testing.T) {
	png := brandEncodePng(1, 1, []byte{0, 1, 2, 3})
	expected := []byte{137, 80, 78, 71, 13, 10, 26, 10, 0, 0, 0, 13, 73, 72, 68, 82, 0, 0, 0, 1, 0, 0, 0, 1, 8, 2, 0, 0, 0, 144, 119, 83, 222, 0, 0, 0, 15, 73, 68, 65, 84, 120, 1, 1, 4, 0, 251, 255, 0, 1, 2, 3, 0, 14, 0, 7, 45, 162, 51, 236, 0, 0, 0, 0, 73, 69, 78, 68, 174, 66, 96, 130}
	if len(png) != len(expected) {
		t.Fatal("assert failed: len(png) != len(expected)")
	}
	for i := range len(expected) {
		if png[i] != expected[i] {
			t.Fatal("assert failed: png[i] != expected[i]")
		}
	}
}

func Test_BrandPng_BrandPNGSplitsAStoredBlockAt65535Bytes(t *testing.T) {
	raw := rt.Filled[byte](65536, 0)
	stream := brandZlib(raw)
	data := stream
	if !(data[2] == 0 && zip16(data, 3) == 65535 && zip16(data, 5) == 0) {
		t.Fatal("assert failed: !(data[2] == 0 && zip16(data, 3) == 65535 && zip16(data, 5) == 0)")
	}
	if !(data[65542] == 1 && zip16(data, 65543) == 1 && zip16(data, 65545) == 65534) {
		t.Fatal("assert failed: !(data[65542] == 1 && zip16(data, 65543) == 1 && zip16(data, 65545) == 65534)")
	}
	if len(data) != 65552 {
		t.Fatal("assert failed: len(data) != 65552")
	}
}

func Test_BrandPng_BrandFontHasLeastSignificantBitFirstRowsAndSubstitutesOneGlyphPerNonASCIICharacter(t *testing.T) {
	font, err := rt.HexDecode(fontHex)
	if err != nil {
		t.Fatal(err)
	}
	canvas := BrandCanvas{Raw: rt.Filled[byte](brandStride*8, 0), Font: font}
	brandText(&canvas, rt.Tuple2[int, int]{A: 0, B: 0}, "Aé?", 1, []byte{255, 130, 0})
	if !(canvas.Raw[0] == 0 && canvas.Raw[1] == 0 && canvas.Raw[7] == 255 && canvas.Raw[8] == 130) {
		t.Fatal("assert failed: !(canvas.Raw[0] == 0 && canvas.Raw[1] == 0 && canvas.Raw[7] == 255 && canvas.Raw[8] == 130)")
	}
	for row := range 8 {
		start := row*brandStride + 25
		for i := range 24 {
			if canvas.Raw[start+i] != canvas.Raw[start+24+i] {
				t.Fatal("assert failed: canvas.Raw[start + i] != canvas.Raw[start + 24 + i]")
			}
		}
	}
	brandText(&canvas, rt.Tuple2[int, int]{A: 1279, B: 0}, "XX", 1, []byte{255, 255, 255})
	if canvas.Raw[brandStride] != 0 {
		t.Fatal("assert failed: canvas.Raw[brandStride] != 0")
	}
}
