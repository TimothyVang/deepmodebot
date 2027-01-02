package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const footageUsage string = `Usage: dmb footage RECORDING [OPTIONS]

Finds faults that only show over time in a recording of a running program: a frozen or black
picture, flicker, single wrong frames, silence and clipped sound. Needs FFmpeg.

  --good RECORDING   A known good recording of the same scene. What it has at the same time is expected
  --allow KINDS      Faults that are fine here, separated by commas:
                     freeze, black, flicker, flash, silence, clipping, mute
  --freeze SECONDS   How long the picture may stand still (default: 2)
  --silence SECONDS  How long it may be silent (default: 3)
  --look DIR         Save the frames to look at, and a picture of the sound, into DIR.
                     A flicker is saved as eight frames in a row
  --json             Print the result as JSON

Flicker can be meant: pulsing effects blink too. Compare with --good, or look at the saved frames.

Ends with 0 when there is no fault, 1 when there is one, and 2 when it cannot tell.`

type FootageOptions struct {
	Recording string
	Good      string
	Allow     []string
	Freeze    float64
	Silence   float64
	Look      string
	JSON      bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *FootageOptions) SetDefaults() {
	v.Freeze = 2.0
	v.Silence = 3.0
}

type FootageMoment struct {
	At     float64
	What   string
	InARow bool
}

type FootageReport struct {
	Faults    []FootageFault `json:"faults,required"`
	Look      []string       `json:"look,required"`
	OK        bool           `json:"ok,required"`
	Recording string         `json:"recording,required"`
	Seconds   float64        `json:"seconds,required"`
}

func footageLength(flag, text string) (float64, error) {
	seconds, _ := rt.ParseFloat(text)
	if !rt.IsFinite(seconds) || seconds <= 0.0 {
		return 0, UsageError{Message: flag + " needs a number of seconds"}
	}
	return seconds, nil
}

func footageAllowed(list string) ([]string, error) {
	var out []string
	for _, part := range rt.Split(list, ",") {
		name := rt.Trim(part)
		if footageRank(name) == len(footageKinds()) {
			return nil, UsageError{Message: "there is no fault called " + name}
		}
		out = append(out, name)
	}
	return out, nil
}

func footageOptions(args []string) (FootageOptions, error) {
	out := FootageOptions{Allow: []string{}, Freeze: 2.0, Silence: 3.0}
	at := 0
	for at < len(args) {
		arg := args[at]
		at++
		if arg == "--json" {
			out.JSON = true
			continue
		}
		if ciIn([]string{"--good", "--allow", "--freeze", "--silence", "--look"}, arg) {
			if at == len(args) || strings.HasPrefix(args[at], "--") {
				return FootageOptions{}, UsageError{Message: arg + " needs a value"}
			}
			value := args[at]
			at++
			switch arg {
			case "--good":
				out.Good = value
			case "--allow":
				v, err := footageAllowed(value)
				if err != nil {
					return FootageOptions{}, err
				}
				out.Allow = v
			case "--freeze":
				v2, err := footageLength(arg, value)
				if err != nil {
					return FootageOptions{}, err
				}
				out.Freeze = v2
			case "--silence":
				v3, err := footageLength(arg, value)
				if err != nil {
					return FootageOptions{}, err
				}
				out.Silence = v3
			default:
				out.Look = value
			}
			continue
		}
		if strings.HasPrefix(arg, "-") || !(out.Recording == "") {
			return FootageOptions{}, UsageError{Message: "unexpected argument " + arg}
		}
		out.Recording = arg
	}
	if out.Recording == "" {
		return FootageOptions{}, UsageError{Message: "name a recording"}
	}
	return out, nil
}

func footageFaults(recording FootageRecording, options FootageOptions) []FootageFault {
	length := footageSeconds(recording.Picture)
	found := footagePictureFaults(recording.Picture, options.Freeze)
	if len(recording.Sound.Level) == 0 {
		found = append(found, FootageFault{Kind: "mute", Start: 0.0, End: length, Detail: "the recording has no sound"})
	} else {
		for _, fault := range footageSoundFaults(recording.Sound, options.Silence, length) {
			found = append(found, fault)
		}
	}
	var out []FootageFault
	for _, fault2 := range found {
		if !ciIn(options.Allow, fault2.Kind) {
			out = append(out, fault2)
		}
	}
	return out
}

func footageMomentOrder(a, b FootageMoment) int {
	if a.At < b.At {
		return -1
	}
	if a.At > b.At {
		return 1
	}
	return 0
}

// The frames worth a look: one place in each fault, and some spread over the whole recording.
// Blinking cannot be seen in a single frame, so it is shown as eight in a row.
func footageMoments(faults []FootageFault, seconds float64) []FootageMoment {
	var out []FootageMoment
	for _, fault := range faults {
		if footageRank(fault.Kind) >= footageRank("silence") || len(out) == 20 {
			continue
		}
		inARow := fault.Kind == "flicker" || fault.Kind == "flash"
		var at float64
		if inARow {
			at = max(fault.Start-0.05, 0.0)
		} else {
			at = (fault.Start + fault.End) / 2.0
		}
		out = append(out, FootageMoment{At: at, What: fault.Kind, InARow: inARow})
	}
	for n := range 6 {
		out = append(out, FootageMoment{At: seconds * (float64(n) + 0.5) / 6.0, What: "overview", InARow: false})
	}
	slices.SortStableFunc(out, footageMomentOrder)
	return out
}

func footageSave(h *Host, options FootageOptions, faults []FootageFault, recording FootageRecording) ([]string, error) {
	var saved []string
	if err := h.Fs.MakeDirAll(options.Look); err != nil {
		failure := err.(sys.IoError)
		return nil, UsageError{Message: options.Look + ": " + gateMapError(failure.Kind)}
	}
	for _, moment := range footageMoments(faults, footageSeconds(recording.Picture)) {
		at := rt.Fixed(moment.At, 2)
		zeros := strings.Repeat("0", 7-min(len(at), 7))
		file := nativeJoin(options.Look, zeros+at+"s-"+moment.What+".png")
		if err := footageSaveFrame(h, options.Recording, moment.At, moment.InARow, file); err != nil {
			return nil, err
		}
		saved = append(saved, rt.Replace(file, "\\", "/"))
	}
	if !(len(recording.Sound.Level) == 0) {
		file := nativeJoin(options.Look, "sound.png")
		if err := footageSaveSound(h, options.Recording, file); err != nil {
			return nil, err
		}
		saved = append(saved, rt.Replace(file, "\\", "/"))
	}
	return saved, nil
}

func footageExamine(h *Host, options FootageOptions) (bool, error) {
	recording, err := footageRead(h, options.Recording)
	if err != nil {
		return false, err
	}
	found := footageFaults(recording, options)
	if !(options.Good == "") {
		v, err := footageRead(h, options.Good)
		if err != nil {
			return false, err
		}
		found = footageNew(found, footageFaults(v, options))
	}
	var saved []string
	if options.Look == "" {
		saved = []string{}
	} else {
		v2, err := footageSave(h, options, found, recording)
		if err != nil {
			return false, err
		}
		saved = v2
	}
	seconds := footageSeconds(recording.Picture)
	ok := len(found) == 0
	if options.JSON {
		rulesPrint(h, jsonx.Encode(FootageReport{Faults: found, Look: saved, OK: ok, Recording: options.Recording, Seconds: seconds}))
		return ok, nil
	}
	for _, fault := range found {
		start := outcomeJudgePad(rt.Fixed(fault.Start, 2), 7, true)
		rulesPrint(h, start+" to "+rt.Fixed(fault.End, 2)+" s  "+fault.Kind+": "+fault.Detail)
	}
	var count string
	if ok {
		count = "no fault"
	} else if len(found) == 1 {
		count = "1 fault"
	} else {
		count = strconv.Itoa(len(found)) + " faults"
	}
	rulesPrint(h, options.Recording+": "+count+" in "+rt.Fixed(seconds, 1)+" s")
	for _, file := range saved {
		rulesPrint(h, "  look at "+file)
	}
	return ok, nil
}

func footageCLI(h *Host, args []string) byte {
	if ciIn(args, "--help") || ciIn(args, "-h") {
		rulesPrint(h, footageUsage)
		return 0
	}
	options, err := footageOptions(args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("footage: " + failure.Message + "\n" + footageUsage)
		return 2
	}
	ok, err := footageExamine(h, options)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("footage: " + failure.Message)
		return 2
	}
	if ok {
		return 0
	}
	return 1
}
