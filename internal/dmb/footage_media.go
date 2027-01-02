package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Reads recordings with FFmpeg, as a stream, so that a long one needs no more memory than a short one.
type FootageRecording struct {
	Picture FootagePicture
	Sound   FootageSound
}

func footageNothing(rate float64) FootageRecording {
	return FootageRecording{Picture: footagePicture(rate), Sound: FootageSound{Level: []float64{}, Cut: []bool{}}}
}

func footageFind(h *Host, name string) (string, error) {
	found := harnessPath(h, name)
	if found == "" {
		return "", UsageError{Message: name + " is needed and is not on the PATH"}
	}
	return found, nil
}

func footageTool(h *Host, name string, args []string) (sys.Command, error) {
	v, err := footageFind(h, name)
	if err != nil {
		return sys.Command{}, err
	}
	cmd := sys.NewCommand(v)
	cmd.Args = slices.Clone(args)
	return cmd, nil
}

// Runs a tool to its end: whether it worked, what it printed, and what it complained about.
func footageRun(h *Host, cmd sys.Command) (bool, string, string) {
	output, err := h.Process.Run(cmd)
	if err != nil {
		switch failure := err.(type) {
		case sys.Nonzero:
			return false, failure.Output.Stdout, rt.Trim(failure.Output.Stderr)
		case sys.IoError:
			return false, "", gateMapError(failure.Kind)
		default:
			panic("unreachable")
		}
	}
	return true, output.Stdout, ""
}

func footageRate(line string) *float64 {
	if !strings.HasPrefix(line, "video,") {
		return nil
	}
	parts := rt.Split(strings.Trim(rt.Trim(line), ","), "/")
	if len(parts) != 2 {
		return nil
	}
	frames, err := rt.ParseFloat(parts[0][len("video,"):len(parts[0])])
	if err != nil {
		return nil
	}
	seconds, err := rt.ParseFloat(parts[1])
	if err != nil {
		return nil
	}
	rate := frames / seconds
	if rt.IsFinite(rate) && rate > 0.0 {
		return new(rate)
	}
	return nil
}

// Frames per second, and whether there is sound.
func footageAbout(h *Host, file string) (float64, bool, error) {
	cmd, err := footageTool(h, "ffprobe", []string{"-v", "error", "-show_entries", "stream=codec_type,avg_frame_rate", "-of", "csv=p=0", file})
	if err != nil {
		return 0, false, err
	}
	ok, out, errValue := footageRun(h, cmd)
	if !ok {
		return 0, false, UsageError{Message: "cannot read " + file + ": " + errValue}
	}
	var rate float64
	hasSound := false
	for _, line := range rt.Lines(out) {
		if strings.HasPrefix(line, "audio") {
			hasSound = true
		}
		if rate == 0.0 {
			rate = rt.Or(footageRate(line), 0.0)
		}
	}
	if rate == 0.0 {
		return 0, false, UsageError{Message: file + " has no moving picture"}
	}
	return rate, hasSound, nil
}

// Measures the frames (`seen`) or the sound that FFmpeg decodes, and fails if FFmpeg does.
func footageDecode(h *Host, ffmpeg string, args []string, into *FootageRecording, seen bool) error {
	var size int
	if seen {
		size = footageWidth * footageHeight
	} else {
		size = 4 * footageStep
	}
	all := []string{"-v", "error", "-nostdin"}
	for _, arg := range args {
		all = append(all, arg)
	}
	all = append(all, "-")
	cmd := sys.NewCommand(ffmpeg)
	cmd.Args = all
	opts := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Capture, Stderr: sys.Discard, OwnGroup: false, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, opts)
	if err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: "cannot start ffmpeg: " + gateMapError(failure.Kind)}
	}
	data := []byte(nil)
	for {
		n, _ := child.ReadStdout(&data)
		if n == 0 {
			break
		}
		if len(data) < size {
			continue
		}
		used := 0
		for len(data)-used >= size {
			piece := data[used : used+size]
			if seen {
				footagePush(&into.Picture, piece)
			} else {
				footageHear(&into.Sound, piece)
			}
			used += size
		}
		rest := []byte(nil)
		rest = append(rest, data[used:len(data)]...)
		data = rest
	}
	ended, err := child.Wait()
	if err != nil {
		ended = sys.Exit{}
	}
	if ended.Exited() && ended.Number == 0 {
		return nil
	}
	return UsageError{Message: "ffmpeg could not decode the recording"}
}

func footageWatch(h *Host, ffmpeg, file string, rate float64) (FootagePicture, error) {
	into := footageNothing(rate)
	filter := "fps=" + rt.ShowFloat(rate) + ",scale=" + strconv.Itoa(footageWidth) + ":" + strconv.Itoa(footageHeight) + ":flags=area,format=gray"
	if err := footageDecode(h, ffmpeg, []string{"-i", file, "-map", "0:v:0", "-vf", filter, "-f", "rawvideo"}, &into, true); err != nil {
		return FootagePicture{}, err
	}
	if into.Picture.Frames == 0 {
		return FootagePicture{}, UsageError{Message: file + " has no frames"}
	}
	return into.Picture, nil
}

func footageListen(h *Host, ffmpeg, file string) (FootageSound, error) {
	into := footageNothing(1.0)
	if err := footageDecode(h, ffmpeg, []string{"-i", file, "-map", "0:a:0", "-ac", "1", "-ar", "48000", "-f", "f32le"}, &into, false); err != nil {
		return FootageSound{}, err
	}
	return into.Sound, nil
}

// `sound` stays empty when the recording has none.
func footageHalf(h *Host, ffmpeg, file string, rate float64, hasSound bool, half int) rt.Result[FootageRecording, error] {
	heard := half == 1
	whole := footageNothing(rate)
	if heard && !hasSound {
		return rt.Result[FootageRecording, error]{Value: whole}
	}
	if heard {
		subject := rt.Try(footageListen(h, ffmpeg, file))
		if subject.Err == nil {
			whole.Sound = subject.Value
		} else {
			e := subject.Err.(UsageError)
			return rt.Result[FootageRecording, error]{Err: e}
		}
	} else {
		subject := rt.Try(footageWatch(h, ffmpeg, file, rate))
		if subject.Err == nil {
			whole.Picture = subject.Value
		} else {
			e := subject.Err.(UsageError)
			return rt.Result[FootageRecording, error]{Err: e}
		}
	}
	return rt.Result[FootageRecording, error]{Value: whole}
}

func footageRead(h *Host, file string) (FootageRecording, error) {
	rate, hasSound, err := footageAbout(h, file)
	if err != nil {
		return FootageRecording{}, err
	}
	ffmpeg, err := footageFind(h, "ffmpeg")
	if err != nil {
		return FootageRecording{}, err
	}
	halves := rt.ForN(h.Tasks, 2, 2, func(half int) rt.Result[FootageRecording, error] {
		return footageHalf(h, ffmpeg, file, rate, hasSound, half)
	})
	sound, ok := rt.Pop(&halves)
	if !ok {
		return FootageRecording{}, UsageError{Message: "cannot hear " + file}
	}
	picture, ok2 := rt.Pop(&halves)
	if !ok2 {
		return FootageRecording{}, UsageError{Message: "cannot see " + file}
	}
	if picture.Err != nil {
		return FootageRecording{}, picture.Err
	}
	if sound.Err != nil {
		return FootageRecording{}, sound.Err
	}
	return FootageRecording{Picture: picture.Value.Picture, Sound: sound.Value.Sound}, nil
}

// Saves the frame at `seconds` as a picture, or eight frames in a row side by side.
func footageSaveFrame(h *Host, file string, seconds float64, inARow bool, to string) error {
	var filter string
	if inARow {
		filter = "select='lt(n,8)',scale=480:-2,tile=4x2"
	} else {
		filter = "null"
	}
	at := rt.Fixed(seconds, 3)
	v, err := footageTool(h, "ffmpeg", []string{"-v", "error", "-nostdin", "-y", "-ss", at, "-i", file, "-frames:v", "1", "-vf", filter, to})
	if err != nil {
		return err
	}
	ok, _, errValue := footageRun(h, v)
	if ok && fileExists(h, to) {
		return nil
	}
	return UsageError{Message: "cannot save the frame at " + rt.Fixed(seconds, 1) + " s: " + errValue}
}

// Draws the sound as a picture: time across, pitch up.
func footageSaveSound(h *Host, file, to string) error {
	v, err := footageTool(h, "ffmpeg", []string{"-v", "error", "-nostdin", "-y", "-i", file, "-lavfi", "showspectrumpic=s=1200x400:legend=1", to})
	if err != nil {
		return err
	}
	ok, _, errValue := footageRun(h, v)
	if !ok {
		return UsageError{Message: "cannot draw the sound: " + errValue}
	}
	return nil
}
