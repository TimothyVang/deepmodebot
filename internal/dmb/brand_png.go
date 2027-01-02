package dmb

import (
	"encoding/binary"
	"hash/adler32"
	"hash/crc32"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// The 128 8x8 glyphs from native/data/font8x8_basic.hex.
// Bundled so preview generation works outside the repository.
const fontHex string = "000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000183c3c1818001800363600000000000036367f367f3636000c3e031e301f0c00006333180c6663001c361c6e3b336e000606030000000000180c0606060c1800060c1818180c060000663cff3c660000000c0c3f0c0c000000000000000c0c060000003f0000000000000000000c0c006030180c060301003e63737b6f673e000c0e0c0c0c0c3f001e33301c06333f001e33301c30331e00383c36337f3078003f031f3030331e001c06031f33331e003f3330180c0c0c001e33331e33331e001e33333e30180e00000c0c00000c0c00000c0c00000c0c06180c0603060c180000003f00003f0000060c1830180c06001e3330180c000c003e637b7b7b031e000c1e33333f3333003f66663e66663f003c66030303663c001f36666666361f007f46161e16467f007f46161e16060f003c66030373667c003333333f333333001e0c0c0c0c0c1e007830303033331e006766361e366667000f06060646667f0063777f7f6b63630063676f7b736363001c36636363361c003f66663e06060f001e3333333b1e38003f66663e366667001e33070e38331e003f2d0c0c0c0c1e003333333333333f0033333333331e0c006363636b7f7763006363361c1c3663003333331e0c0c1e007f6331184c667f001e06060606061e0003060c18306040001e18181818181e00081c36630000000000000000000000ff0c0c18000000000000001e303e336e000706063e66663b0000001e3303331e003830303e33336e0000001e333f031e001c36060f06060f0000006e33333e301f0706366e666667000c000e0c0c0c1e00300030303033331e070666361e3667000e0c0c0c0c0c1e000000337f7f6b630000001f333333330000001e3333331e0000003b66663e060f00006e33333e307800003b6e66060f0000003e031e301f00080c3e0c0c2c18000000333333336e0000003333331e0c000000636b7f7f3600000063361c36630000003333333e301f00003f190c263f00380c0c070c0c38001818180018181800070c0c380c0c07006e3b0000000000000000000000000000"

const brandWidth int = 1280

const brandHeight int = 640

// PNG filter byte 0 precedes each row of RGB pixels.
const brandStride int = 3841

func brandRgb(hexValue string) []byte {
	i := 0
	for i < len(hexValue) && hexValue[i] == 35 {
		i++
	}
	if len(hexValue)-i != 6 {
		return []byte{0, 0, 0}
	}
	rgb, err := rt.HexDecode(hexValue[i:])
	if err != nil {
		return []byte{0, 0, 0}
	}
	return []byte{rgb[0], rgb[1], rgb[2]}
}

func brandPngChunk(png *[]byte, kind string, payload []byte) {
	*png = binary.BigEndian.AppendUint32(*png, uint32(len(payload)))
	start := len(*png)
	*png = append(*png, kind...)
	*png = append(*png, payload...)
	crc := crc32.ChecksumIEEE((*png)[start:])
	*png = binary.BigEndian.AppendUint32(*png, crc)
}

// Store uncompressed DEFLATE blocks to keep the bytes reproducible.
func brandZlib(raw []byte) []byte {
	stream := []byte(nil)
	stream = append(stream, 0x78)
	stream = append(stream, 0x01)
	start := 0
	for start < len(raw) {
		n := min(len(raw)-start, 65535)
		var v byte
		if start+n == len(raw) {
			v = 1
		} else {
			v = 0
		}
		stream = append(stream, v)
		stream = binary.LittleEndian.AppendUint16(stream, uint16(n))
		stream = binary.LittleEndian.AppendUint16(stream, uint16(65535-n))
		stream = append(stream, raw[start:start+n]...)
		start += n
	}
	stream = binary.BigEndian.AppendUint32(stream, adler32.Checksum(raw))
	return stream
}

func brandEncodePng(width, height uint32, raw []byte) []byte {
	png := []byte(nil)
	png = append(png, 137)
	png = append(png, "PNG\r\n\x1a\n"...)
	header := []byte(nil)
	header = binary.BigEndian.AppendUint32(header, width)
	header = binary.BigEndian.AppendUint32(header, height)
	header = append(header, []byte{8, 2, 0, 0, 0}...)
	brandPngChunk(&png, "IHDR", header)
	compressed := brandZlib(raw)
	brandPngChunk(&png, "IDAT", compressed)
	brandPngChunk(&png, "IEND", []byte{})
	return png
}

type BrandBox struct {
	X      int
	Y      int
	Width  int
	Height int
}

func brandFill(raw *[]byte, rect BrandBox, rgb []byte) {
	right := min(rect.X+rect.Width, brandWidth)
	bottom := min(rect.Y+rect.Height, brandHeight)
	for y := rect.Y; y < bottom; y++ {
		row := y*brandStride + 1
		for x := rect.X; x < right; x++ {
			i := row + x*3
			(*raw)[i] = rgb[0]
			(*raw)[i+1] = rgb[1]
			(*raw)[i+2] = rgb[2]
		}
	}
}

type BrandCanvas struct {
	Raw  []byte
	Font []byte
}

func brandText(canvas *BrandCanvas, origin rt.Tuple2[int, int], text string, scale int, rgb []byte) {
	x0, y0 := origin.A, origin.B
	x := x0
	for ch := range rt.Chars(text) {
		if x >= brandWidth {
			break
		}
		var code int
		if ch < 128 {
			code = int(ch)
		} else {
			code = 63
		}
		for row := range 8 {
			bits := canvas.Font[code*8+row]
			for bit := range 8 {
				if bits%2 != 0 {
					rect := BrandBox{X: x + bit*scale, Y: y0 + row*scale, Width: scale, Height: scale}
					brandFill(&canvas.Raw, rect, rgb)
				}
				bits = bits / 2
			}
		}
		x += 8 * scale
	}
}

func brandPixels(brand BrandSpec, ownRun bool) []byte {
	font, _ := rt.HexDecode(fontHex)
	if len(font) != 1024 {
		panic("assert failed: len(font) != 1024")
	}
	canvas := BrandCanvas{Raw: rt.Filled[byte](brandStride*brandHeight, 0), Font: font}
	background := BrandBox{X: 0, Y: 0, Width: brandWidth, Height: brandHeight}
	brandFill(&canvas.Raw, background, brandRgb(brand.Colors.Background))
	amber := brandRgb(roleAmber)
	accents := [][]byte{brandRgb(brand.Colors.Accent), brandRgb(roleSky), brandRgb(roleReviewer), amber, brandRgb(roleAuthor)}
	for i := range 5 {
		rect := BrandBox{X: 64 + i*52, Y: 70, Width: 40, Height: 8}
		brandFill(&canvas.Raw, rect, accents[i])
	}
	panel := BrandBox{X: 64, Y: 498, Width: 1152, Height: 86}
	brandFill(&canvas.Raw, panel, brandRgb(brand.Colors.Surface))
	text := brandRgb(brand.Colors.Text)
	brandText(&canvas, rt.Tuple2[int, int]{A: 64, B: 130}, brand.Name, 7, text)
	brandText(&canvas, rt.Tuple2[int, int]{A: 64, B: 220}, brand.Tagline, 3, text)
	brandText(&canvas, rt.Tuple2[int, int]{A: 64, B: 280}, "Open source (MIT). Runs on your machine and your own subscription.", 2, brandRgb(brand.Colors.Muted))
	var login string
	if ownRun {
		login = rt.AsciiLower(rt.Split(brand.Repo, "/")[0])
	} else {
		login = "<login>"
	}
	brandText(&canvas, rt.Tuple2[int, int]{A: 100, B: 518}, brand.Slug+"-"+login+"[bot]", 2, text)
	var summary string
	if ownRun {
		summary = "Panel PASS 2/3 - Merged squash - PR #19"
	} else {
		summary = "Panel PASS 2/3 - required checks green - squash merged"
	}
	brandText(&canvas, rt.Tuple2[int, int]{A: 100, B: 548}, summary, 2, amber)
	return canvas.Raw
}

func brandPng(h *Host, brand BrandSpec, path string, ownRun bool) (string, error) {
	parent, _ := rt.ParentPathIn(rt.HostFlavor(), path)
	if !(parent == "") {
		if err := h.Fs.MakeDirAll(parent); err != nil {
			failure := err.(sys.IoError)
			return "", DbError{Message: "failed creating " + parent + ": " + gateMapError(failure.Kind)}
		}
	}
	raw := brandPixels(brand, ownRun)
	png := brandEncodePng(uint32(brandWidth), uint32(brandHeight), raw)
	if err := h.Fs.WriteAtomic(path, png); err != nil {
		failure := err.(sys.IoError)
		return "", DbError{Message: "failed writing " + path + ": " + gateMapError(failure.Kind)}
	}
	return path, nil
}
