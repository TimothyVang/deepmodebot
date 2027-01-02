package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type EncodeOutput struct {
	Offset            int
	MissingYuv420p    bool
	UnnormalizedAudio bool
}

type EncodeOptions struct {
	Video       *string
	Audio       *string
	AudioRate   bool
	PixelFormat string
	Normalized  bool
	NoVideo     bool
	NoAudio     bool
}

func encodeSet(options *EncodeOptions, flag, value string) {
	switch flag {
	case "-c", "-codec":
		options.Video = new(value)
		options.Audio = new(value)
	case "-vcodec", "-c:v", "-codec:v", "-c:v:0":
		options.Video = new(value)
	case "-acodec", "-c:a", "-codec:a", "-c:a:0":
		options.Audio = new(value)
	case "-b:a":
		options.AudioRate = true
	case "-pix_fmt", "-pix_fmt:v":
		options.PixelFormat = value
	case "-af", "-filter:a", "-filter_complex":
		options.Normalized = strings.Contains(value, "loudnorm") || strings.Contains(value, "ebur128")
	default:
	}
}

func encodeOutput(options EncodeOptions, offset int, name string) EncodeOutput {
	var video bool
	if options.Video != nil {
		switch *options.Video {
		case "libx264", "libx265", "h264_nvenc", "hevc_nvenc", "libopenh264", "h264", "hevc":
			video = true
		default:
			video = false
		}
	} else {
		video = strings.HasSuffix(name, ".mp4") || strings.HasSuffix(name, ".mov")
	}
	audio := !rt.Equal(options.Audio, new("copy")) && (options.Audio != nil || options.AudioRate)
	return EncodeOutput{
		Offset:            offset,
		MissingYuv420p:    video && !options.NoVideo && options.PixelFormat != "yuv420p",
		UnnormalizedAudio: audio && !options.NoAudio && !options.Normalized,
	}
}

func encodeUnquote(raw string) string {
	s := rt.Trim(raw)
	i := 0
	end := len(s)
	for i < end && slopQuote(s[i]) {
		i++
	}
	for end > i && slopQuote(s[end-1]) {
		end--
	}
	return s[i:end]
}

func encodeArray(s string) *string {
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		return new(s[1 : len(s)-1])
	}
	return nil
}

func encodeExecutable(s string) bool {
	parts := rt.Split(rt.Replace(encodeUnquote(s), "\\", "/"), "/")
	name := rt.AsciiLower(parts[len(parts)-1])
	return name == "ffmpeg" || name == "ffmpeg.exe"
}

// Input boundaries and completed outputs both reset FFmpeg's per-file options.
func encodeOutputArg(options *EncodeOptions, offset int, token string, args []string, i *int, out *[]EncodeOutput) {
	if strings.HasPrefix(token, "-") && token != "-" {
		if *i < len(args) {
			encodeSet(options, token, args[*i])
			*i++
		}
	} else {
		*out = append(*out, encodeOutput(*options, offset, token))
		*options = EncodeOptions{}
	}
}

func encodeParseOutputs(offset int, tokens []string, out *[]EncodeOutput) {
	options := EncodeOptions{}
	var args []string
	for _, raw := range tokens {
		token := encodeUnquote(raw)
		if !(token == "") {
			args = append(args, token)
		}
	}
	i := 0
	for i < len(args) {
		token := args[i]
		i++
		switch token {
		case "-i":
			i++
			options = EncodeOptions{}
		case "-y", "-n", "-hide_banner", "-nostdin", "-shortest", "-re", "-stats", "-nostats", "-bitexact":
		case "-vn":
			options.NoVideo = true
		case "-an":
			options.NoAudio = true
		default:
			encodeOutputArg(&options, offset, token, args, &i, out)
		}
	}
}

func encodeInvocation(call CraftCall, wasm bool, out *[]EncodeOutput) {
	args := craftArguments(call.Body)
	if len(args) == 0 {
		return
	}
	first := args[0]
	if found := encodeArray(first); found != nil {
		argv := craftArguments(*found)
		if wasm {
			encodeParseOutputs(call.Offset, argv, out)
		} else if !(len(argv) == 0) && encodeExecutable(argv[0]) {
			encodeParseOutputs(call.Offset, slices.Clone(argv[1:len(argv)]), out)
		}
	} else if encodeExecutable(first) {
		v, _ := rt.At(args, 1)
		if found2 := encodeArray(v); found2 != nil {
			encodeParseOutputs(call.Offset, craftArguments(*found2), out)
		}
	} else if wasm {
		encodeParseOutputs(call.Offset, args, out)
	} else {
		var words []string
		for _, hit := range craftHits(encodeUnquote(first), compileRule(`"[^"]*"|'[^']*'|[^\s]+`)) {
			words = append(words, hit.Groups[0])
		}
		if !(len(words) == 0) && encodeExecutable(words[0]) {
			encodeParseOutputs(call.Offset, slices.Clone(words[1:len(words)]), out)
		}
	}
}

func encodeMentionsFfmpeg(text string) bool {
	return strings.Contains(rt.AsciiLower(text), "ffmpeg")
}

func encodeEncodes(text string) []EncodeOutput {
	var out []EncodeOutput
	if !encodeMentionsFfmpeg(text) {
		return out
	}
	call := compileRule(`\b(?:ffmpeg\.(?:exec|run)|spawn(?:Sync)?|exec(?:File)?(?:Sync)?|Popen|run|check_call|check_output|call|system)\s*\(`)
	for _, found := range craftCallBodies(text, call) {
		encodeInvocation(found, strings.HasPrefix(text[found.Offset:len(text)], "ffmpeg."), &out)
	}
	return out
}
