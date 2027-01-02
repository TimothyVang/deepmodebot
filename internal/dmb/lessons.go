package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type Lesson struct {
	ID           string   `json:"id,required"`
	Domain       string   `json:"domain,required"`
	Tactic       string   `json:"tactic,required"`
	Title        string   `json:"title,required"`
	Technique    string   `json:"technique,required"`
	CommandHint  string   `json:"command_hint,required"`
	Verification string   `json:"verification,required"`
	Tags         []string `json:"tags,required"`
}

type LessonHits struct {
	Count   int      `json:"count,required"`
	Lessons []Lesson `json:"lessons,required"`
}

const lessonLimit int = 10

func lessonsPath(h *Host) string {
	override := rt.Trim(rt.Or(h.Env.Var("DMB_LESSONS_PATH"), ""))
	if !(override == "") {
		return override
	}
	return nativeJoin(deepmodebotHome(h), "lessons/red_team_lessons.jsonl")
}

func lessonsParse(raw string) ([]Lesson, error) {
	var out []Lesson
	number := 0
	for _, line := range rt.Lines(raw) {
		number++
		text := rt.Trim(line)
		if text == "" {
			continue
		}
		v, err := jsonx.Decode[Lesson](text)
		if err != nil {
			bad := err.(jsonx.Bad)
			return nil, UsageError{Message: "invalid lesson JSON at line " + strconv.Itoa(number) + ": " + guardJSONError(text, bad)}
		}
		out = append(out, v)
	}
	return out, nil
}

func lessonsLoad(h *Host, path string) ([]Lesson, error) {
	raw, err := h.Fs.ReadText(path)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			return nil, UsageError{Message: "failed to read lessons from " + path + ": " + gateMapError(failure.Kind) + ". Put the file there, or set DMB_LESSONS_PATH."}
		default:
			return nil, UsageError{Message: "failed to read lessons from " + path + ": stream did not contain valid UTF-8. Put the file there, or set DMB_LESSONS_PATH."}
		}
	}
	v, err := lessonsParse(raw)
	if err != nil {
		return nil, err
	}
	return v, nil
}

func lessonsSearch(lessons []Lesson, query, domain string) []Lesson {
	terms := rt.Fields(rt.AsciiLower(query))
	wanted := rt.AsciiLower(domain)
	var hits []Lesson
	for _, row := range lessons {
		if len(hits) >= lessonLimit {
			break
		}
		if !(wanted == "") && rt.AsciiLower(row.Domain) != wanted {
			continue
		}
		tags := strings.Join(row.Tags, " ")
		text := rt.AsciiLower(row.ID + " " + row.Domain + " " + row.Tactic + " " + row.Title + " " + row.Technique + " " + row.CommandHint + " " + tags)
		var missing bool
		found := false
		for _, term := range terms {
			if !strings.Contains(text, term) {
				missing = true
				found = true
				break
			}
		}
		if !found {
			missing = false
		}
		if !missing {
			hits = append(hits, rt.Clone(row))
		}
	}
	return hits
}

func lessonsStats(lessons []Lesson) string {
	var counts rt.Map[string, int]
	var names []string
	for _, row := range lessons {
		old, _ := counts.Get(row.Domain)
		if old == 0 {
			names = append(names, row.Domain)
		}
		counts.Insert(row.Domain, old+1)
	}
	rt.Sort(names)
	var fields []string
	for _, name := range names {
		v2 := jsonx.Encode(name)
		v, _ := counts.Get(name)
		fields = append(fields, v2+":"+strconv.Itoa(v))
	}
	return "{\"domains\":{" + strings.Join(fields, ",") + "},\"total\":" + strconv.Itoa(len(lessons)) + "}"
}

func lessonsDomain(args []string) string {
	for i := range len(args) {
		if args[i] == "--domain" {
			v, _ := rt.At(args, i+1)
			return v
		}
	}
	return ""
}

func lessonsReport(h *Host, args []string) (string, error) {
	command, ok := rt.At(args, 0)
	if !ok {
		command = "stats"
	}
	if command == "rpc-probe" {
		v, err := lessonsProbe(h)
		if err != nil {
			return "", err
		}
		return v, nil
	}
	rows, err := lessonsLoad(h, lessonsPath(h))
	if err != nil {
		return "", err
	}
	if command == "stats" {
		return lessonsStats(rows), nil
	}
	v2, _ := rt.At(args, 1)
	hits := lessonsSearch(rows, v2, lessonsDomain(args))
	return jsonx.Encode(LessonHits{Count: len(hits), Lessons: hits}), nil
}

func lessonsCLI(h *Host, args []string) (byte, error) {
	command, ok := rt.At(args, 0)
	if !ok {
		command = "stats"
	}
	if slices.Contains(args, "--help") || ciIn([]string{"help", "-h"}, command) {
		if err := h.Stdio.Write([]byte(lessonsUsage() + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if slices.Contains(learnCommands, command) {
		v, err := learnCLI(h, args)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	if !ciIn([]string{"stats", "search", "rpc-probe"}, command) {
		h.Stdio.Eprintln(lessonsUsage())
		return 2, nil
	}
	v2, err := lessonsPrint(h, args)
	if err != nil {
		return 0, err
	}
	return v2, nil
}

func lessonsUsage() string {
	return "Usage: dmb lessons <stats|search <query> [--domain D]|rpc-probe>\n\nLessons from your own chats:\n" + learnUsage
}

func lessonsPrint(h *Host, args []string) (byte, error) {
	report, err := lessonsReport(h, args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln(failure.Message)
		return 1, nil
	}
	if err := h.Stdio.Write([]byte(prettyJSON(report) + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}

func lessonsFixture() string {
	one := `{"id":"a","domain":"web","tactic":"","title":"Blind SSRF","technique":"","command_hint":"","verification":"","tags":["Proxy"]}`
	two := `{"id":"b","domain":"cloud","tactic":"","title":"SSRF to metadata","technique":"","command_hint":"","verification":"","tags":[]}`
	return one + "\n\n" + two + "\n"
}
