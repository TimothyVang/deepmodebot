package dmb

import (
	"math"
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Finds faults that only show over time in a recording of a running program. Vision models guess at
// these (12 models scored 49.7 to 54.1 percent on a yes or no task), so they are measured.
const footageWidth int = 160

const footageHeight int = 90

const footageAcross int = 20

const footageDown int = 10

const footageBlocks int = 200

// How much brightness changes in one step when something appears or goes away.
const footageJumpValue int = 20

type FootageFault struct {
	Detail string  `json:"detail,required"`
	End    float64 `json:"end,required"`
	Kind   string  `json:"kind,required"`
	// Seconds from the start of the recording.
	Start float64 `json:"start,required"`
}

type FootageSpan struct {
	Start int
	End   int
}

// What is kept of every frame. Whole frames would need gigabytes for a long recording.
type FootagePicture struct {
	Rate   float64
	Frames int
	// Mean brightness of each part of the picture, `FOOTAGE_BLOCKS` for each frame.
	Blocks []byte
	// Mean change since the previous frame, and since the one before it.
	Changed      []float64
	ChangedTwice []float64
	Previous     []byte
	Earlier      []byte
}

func footageKinds() []string {
	return []string{"freeze", "black", "flicker", "flash", "silence", "clipping", "mute"}
}

func footageRank(kind string) int {
	at := 0
	for _, name := range footageKinds() {
		if name == kind {
			return at
		}
		at++
	}
	return at
}

func footageOrder(a, b FootageFault) int {
	if a.Start != b.Start {
		if a.Start < b.Start {
			return -1
		}
		return 1
	}
	first := footageRank(a.Kind)
	second := footageRank(b.Kind)
	if first < second {
		return -1
	}
	if first > second {
		return 1
	}
	return 0
}

// Stretches of consecutive `true` that last at least `shortest` items.
func footageStretches(flags []bool, shortest int) []FootageSpan {
	var found []FootageSpan
	least := max(shortest, 1)
	since := 0
	open := false
	for at := range len(flags) + 1 {
		flag := at < len(flags) && flags[at]
		if flag && !open {
			since = at
		}
		if !flag && open && at-since >= least {
			found = append(found, FootageSpan{Start: since, End: at})
		}
		open = flag
	}
	return found
}

// Faults of `found` that a known good recording of the same scene does not have at that time.
func footageNew(found, good []FootageFault) []FootageFault {
	slack := 0.5
	var out []FootageFault
	for _, fault := range found {
		known := false
		for _, old := range good {
			if old.Kind == fault.Kind && old.Start-slack <= fault.Start && fault.End <= old.End+slack {
				known = true
			}
		}
		if !known {
			out = append(out, fault)
		}
	}
	return out
}

func footageGap(a, b byte) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

// A frame without one before it differs more than any real pair of frames can.
func footageDifference(a, b []byte) float64 {
	if len(a) == 0 {
		return 1000000.0
	}
	total := 0
	for at := range len(b) {
		total += footageGap(a[at], b[at])
	}
	return float64(total) / float64(len(b))
}

func footagePicture(rate float64) FootagePicture {
	return FootagePicture{
		Rate:         rate,
		Frames:       0,
		Blocks:       []byte{},
		Changed:      []float64{},
		ChangedTwice: []float64{},
		Previous:     []byte{},
		Earlier:      []byte{},
	}
}

// Adds one frame of `FOOTAGE_WIDTH` by `FOOTAGE_HEIGHT` grey values.
func footagePush(picture *FootagePicture, frame []byte) {
	picture.Changed = append(picture.Changed, footageDifference(picture.Previous, frame))
	picture.ChangedTwice = append(picture.ChangedTwice, footageDifference(picture.Earlier, frame))
	wide := footageWidth / footageAcross
	high := footageHeight / footageDown
	sums := rt.Filled[int](footageBlocks, 0)
	kept := make([]byte, 0, len(frame))
	for at := range len(frame) {
		block := at/footageWidth/high*footageAcross + at%footageWidth/wide
		sums[block] = sums[block] + int(frame[at])
		kept = append(kept, frame[at])
	}
	for _, sum := range sums {
		picture.Blocks = append(picture.Blocks, byte(sum/(wide*high)))
	}
	picture.Earlier = slices.Clone(picture.Previous)
	picture.Previous = kept
	picture.Frames++
}

func footageSeconds(picture FootagePicture) float64 {
	return float64(picture.Frames) / picture.Rate
}

func footageFrames(picture FootagePicture, seconds float64) int {
	return int(math.Ceil(seconds * picture.Rate))
}

func footageFault(picture FootagePicture, kind string, span FootageSpan, detail string) FootageFault {
	return FootageFault{Kind: kind, Start: float64(span.Start) / picture.Rate, End: float64(span.End) / picture.Rate, Detail: detail}
}

// Frames at which a brightness jumps between the same two levels, in runs of at least `fewest` jumps
// within `window` frames.
func footageBlinks(values []byte, fewest, window int) [][]int {
	same := 7
	var runs [][]int
	var run []int
	end := max(len(values), 1)
	for at := 1; at < end; at++ {
		before := values[at-1]
		after := values[at]
		if footageGap(before, after) < footageJumpValue {
			continue
		}
		goesOn := false
		if !(len(run) == 0) {
			last := run[len(run)-1]
			from := values[last-1]
			to := values[last]
			goesOn = footageGap(before, to) <= same && footageGap(after, from) <= same
			for mid := last; mid < at; mid++ {
				if footageGap(values[mid], to) > same {
					goesOn = false
				}
			}
		}
		if !goesOn {
			runs = append(runs, rt.Take(&run))
		}
		run = append(run, at)
	}
	runs = append(runs, run)
	var quick [][]int
	for _, jumps := range runs {
		end3 := max(len(jumps), fewest-1)
		for end2 := fewest - 1; end2 < end3; end2++ {
			if jumps[end2]-jumps[end2+1-fewest] <= window {
				quick = append(quick, slices.Clone(jumps))
				break
			}
		}
	}
	return quick
}

func footageJump(picture FootagePicture, at, block int) int64 {
	return int64(picture.Blocks[at*footageBlocks+block]) - int64(picture.Blocks[(at-1)*footageBlocks+block])
}

func footageNear(a int, b, reach int) bool {
	return a <= b+reach && b <= a+reach
}

// Whether the brightness that this part loses or gains goes to or comes from nearby in the same
// frame, most of the time. That is something moving. What blinks shows up nowhere else.
func footageMoves(picture FootagePicture, jumps []int, block int) bool {
	moved := 0
	for _, at := range jumps {
		up := footageJump(picture, at, block) > 0
		for other := range footageBlocks {
			if !footageNear(other%footageAcross, block%footageAcross, 6) || !footageNear(other/footageAcross, block/footageAcross, 4) {
				continue
			}
			step := footageJump(picture, at, other)
			var against int64
			if up {
				against = 0 - step
			} else {
				against = step
			}
			if against >= int64(footageJumpValue) {
				moved++
				break
			}
		}
	}
	return moved*2 > len(jumps)
}

func footageBlack(picture FootagePicture) []FootageFault {
	var dark []bool
	for at := range picture.Frames {
		all := true
		for block := range footageBlocks {
			if int(picture.Blocks[at*footageBlocks+block]) > 12 {
				all = false
			}
		}
		dark = append(dark, all)
	}
	var out []FootageFault
	for _, span := range footageStretches(dark, footageFrames(picture, 0.2)) {
		out = append(out, footageFault(picture, "black", span, "the whole picture is black"))
	}
	return out
}

func footageFreezes(picture FootagePicture, longest float64, black []FootageFault) []FootageFault {
	var still []bool
	for _, change := range picture.Changed {
		still = append(still, change <= 0.05)
	}
	var out []FootageFault
	for _, span := range footageStretches(still, footageFrames(picture, longest)) {
		freeze := footageFault(picture, "freeze", span, "nothing on the screen moves")
		hidden := false
		for _, dark := range black {
			if dark.Start <= freeze.Start+0.5 && freeze.End <= dark.End+0.5 {
				hidden = true
			}
		}
		if !hidden {
			out = append(out, freeze)
		}
	}
	return out
}

func footageFlashes(picture FootagePicture) []FootageFault {
	strong := 12.0
	var out []FootageFault
	end := max(len(picture.Changed), 2)
	for at := 2; at < end; at++ {
		there := picture.Changed[at-1]
		back := picture.Changed[at]
		across := picture.ChangedTwice[at]
		if there >= strong && back >= strong && across <= min(there, back)/4.0 {
			much := rt.Fixed(there, 0)
			out = append(out, footageFault(picture, "flash", FootageSpan{Start: at - 1, End: at}, "one frame differs by "+much+" of 255 from the frames around it"))
		}
	}
	return out
}

type FootageBlink struct {
	Start int
	End   int
	Block int
}

func footageBlinkOrder(a, b FootageBlink) int {
	if a.Start != b.Start {
		if a.Start < b.Start {
			return -1
		}
		return 1
	}
	if a.End != b.End {
		if a.End < b.End {
			return -1
		}
		return 1
	}
	if a.Block < b.Block {
		return -1
	}
	if a.Block > b.Block {
		return 1
	}
	return 0
}

func footageFlicker(picture FootagePicture) []FootageFault {
	var found []FootageBlink
	for block := range footageBlocks {
		values := make([]byte, 0, picture.Frames)
		for at := range picture.Frames {
			values = append(values, picture.Blocks[at*footageBlocks+block])
		}
		for _, run := range footageBlinks(values, 6, footageFrames(picture, 1.0)) {
			if !footageMoves(picture, run, block) {
				found = append(found, FootageBlink{Start: run[0], End: run[len(run)-1], Block: block})
			}
		}
	}
	slices.SortStableFunc(found, footageBlinkOrder)
	var out []FootageFault
	span := FootageSpan{Start: 0, End: 0}
	var blocks []int
	for _, blink := range found {
		if !(len(blocks) == 0) && blink.Start > span.End {
			out = append(out, footageFault(picture, "flicker", span, footagePlace(blocks)))
			blocks = []int{}
		}
		if len(blocks) == 0 {
			span = FootageSpan{Start: blink.Start, End: blink.End}
		} else {
			span = FootageSpan{Start: span.Start, End: max(span.End, blink.End)}
		}
		blocks = append(blocks, blink.Block)
	}
	if !(len(blocks) == 0) {
		out = append(out, footageFault(picture, "flicker", span, footagePlace(blocks)))
	}
	return out
}

// Where on the screen the parts are, in percent from the top left corner.
func footagePlace(blocks []int) string {
	left := footageAcross
	right := 0
	top := footageDown
	bottom := 0
	for _, block := range blocks {
		column := block % footageAcross
		row := block / footageAcross
		left = min(left, column)
		right = max(right, column+1)
		top = min(top, row)
		bottom = max(bottom, row+1)
	}
	return "blinks at " + strconv.Itoa(left*100/footageAcross) + " to " + strconv.Itoa(right*100/footageAcross) + "% across, " + strconv.Itoa(top*100/footageDown) + " to " + strconv.Itoa(bottom*100/footageDown) + "% down"
}

// `freeze` is how long the picture may stand still.
func footagePictureFaults(picture FootagePicture, freeze float64) []FootageFault {
	black := footageBlack(picture)
	found := footageFreezes(picture, freeze, black)
	for _, fault := range footageFlicker(picture) {
		found = append(found, fault)
	}
	for _, fault2 := range footageFlashes(picture) {
		found = append(found, fault2)
	}
	for _, fault3 := range black {
		found = append(found, fault3)
	}
	slices.SortStableFunc(found, footageOrder)
	return found
}

// Samples per measured step: a hundredth of a second.
const footageStep int = 480

type FootageSound struct {
	// Loudness of each step as the root of the mean square.
	Level []float64
	// Steps in which the wave is cut off flat at the limit.
	Cut []bool
}

// Adds one step of little-endian 32-bit samples.
func footageHear(sound *FootageSound, step []byte) {
	limit := 0.999
	var square float64
	high := 0
	low := 0
	flat := false
	for at := range len(step) / 4 {
		bits := uint32(step[at*4]) | uint32(step[at*4+1])<<8 | uint32(step[at*4+2])<<16 | uint32(step[at*4+3])<<24
		sample := float64(math.Float32frombits(bits))
		square = square + sample*sample
		if sample >= limit {
			high = high + 1
		} else {
			high = 0
		}
		if sample <= 0.0-limit {
			low = low + 1
		} else {
			low = 0
		}
		if high >= 3 || low >= 3 {
			flat = true
		}
	}
	sound.Level = append(sound.Level, math.Sqrt(square/float64(len(step)/4)))
	sound.Cut = append(sound.Cut, flat)
}

// `silence` is how long it may be silent, and `length` how long the recording is. Sound that ends
// before the picture is silent from there on, and nobody hears what comes after the picture.
func footageSoundFaults(sound FootageSound, silence, length float64) []FootageFault {
	fewest := 5
	steps := int(math.Ceil(length * 100.0))
	heard := min(len(sound.Level), steps)
	var quiet []bool
	var cut []int
	loudest := 0.000001
	for at := range steps {
		quiet = append(quiet, at >= heard || sound.Level[at] <= 0.00056)
		if at >= heard {
			continue
		}
		if sound.Cut[at] {
			cut = append(cut, at)
		}
		if sound.Level[at] > loudest {
			loudest = sound.Level[at]
		}
	}
	var found []FootageFault
	for _, span := range footageStretches(quiet, int(math.Ceil(silence*100.0))) {
		found = append(found, FootageFault{Kind: "silence", Start: float64(span.Start) / 100.0, End: float64(span.End) / 100.0, Detail: "no sound"})
	}
	end2 := max(len(cut), fewest-1)
	for end := fewest - 1; end < end2; end++ {
		if cut[end]-cut[end+1-fewest] > 100 {
			continue
		}
		level := rt.Fixed(20.0*math.Log10(loudest), 0)
		found = append(found, FootageFault{
			Kind:   "clipping",
			Start:  float64(cut[0]) / 100.0,
			End:    float64(cut[len(cut)-1]+1) / 100.0,
			Detail: "the wave is cut off in " + strconv.Itoa(len(cut)) + " moments, at up to " + level + " dB",
		})
		break
	}
	slices.SortStableFunc(found, footageOrder)
	return found
}

func footageScene(frames int, paint func(int, int) byte) FootagePicture {
	picture := footagePicture(30.0)
	for frame := range frames {
		shown := []byte(nil)
		for at := range footageWidth * footageHeight {
			shown = append(shown, paint(frame, at))
		}
		footagePush(&picture, shown)
	}
	return picture
}

func footageMoving(frame, at int) byte {
	return byte(60 + (at/7+frame*3)%90)
}

func footageDark(start, end float64) FootageFault {
	return FootageFault{Kind: "black", Start: start, End: end, Detail: ""}
}
