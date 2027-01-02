package dmb

import (
	"strconv"
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func validWatch(args []string) bool {
	if len(args) != 6 || args[2] != "-R" || args[4] != "--head" {
		return false
	}
	v, _ := rt.ParseCount(args[1])
	if v == 0 || len(args[5]) != 40 {
		return false
	}
	for _, b := range []byte(args[5]) {
		if !rt.IsASCIIHexDigit(b) {
			return false
		}
	}
	parts := rt.Split(args[3], "/")
	if len(parts) != 2 {
		return false
	}
	for _, part := range parts {
		if part == "" || strings.HasPrefix(part, "-") {
			return false
		}
		for _, b2 := range []byte(part) {
			if !rt.IsASCIIAlnum(b2) && b2 != 46 && b2 != 95 && b2 != 45 {
				return false
			}
		}
	}
	return true
}

type Checks interface{ isChecks() }

type ChecksWaiting struct{}
type ChecksFinished struct{ Value string }
type ChecksBlocked struct{ Value string }

func (ChecksWaiting) isChecks()  {}
func (ChecksFinished) isChecks() {}
func (ChecksBlocked) isChecks()  {}

func checkState(json, head string, elapsed int) (Checks, error) {
	item := jsonx.NewCursor([]byte(json))
	v, err := item.StringOr("headRefOid", "")
	if err != nil {
		return nil, err
	}
	if v != head {
		return ChecksBlocked{"PR head changed or unavailable. Review the new head."}, nil
	}
	state, err := item.StringOr("state", "")
	if err != nil {
		return nil, err
	}
	if state != "OPEN" {
		return ChecksBlocked{"PR is no longer open (" + jsonx.Encode(state) + ")"}, nil
	}
	pending := false
	var failures []string
	count := 0
	v2, err := item.OptField("statusCheckRollup")
	if err != nil {
		return nil, err
	}
	if v2 != nil {
		checks := *v2
		for {
			v3, err := checks.Next()
			if err != nil {
				return nil, err
			}
			if v3 == nil {
				break
			}
			count++
			status, err := v3.StringOr("conclusion", "")
			if err != nil {
				return nil, err
			}
			if status == "" {
				v4, err := v3.StringOr("state", "PENDING")
				if err != nil {
					return nil, err
				}
				status = v4
			}
			switch status {
			case "SUCCESS", "NEUTRAL", "SKIPPED":
			case "PENDING", "EXPECTED":
				pending = true
			default:
				v5, err := v3.StringOr("context", "check")
				if err != nil {
					return nil, err
				}
				name, err := v3.StringOr("name", v5)
				if err != nil {
					return nil, err
				}
				v6, err := v3.StringOr("targetUrl", "")
				if err != nil {
					return nil, err
				}
				link, err := v3.StringOr("detailsUrl", v6)
				if err != nil {
					return nil, err
				}
				failures = append(failures, name+" "+status+" "+link)
			}
		}
	}
	if !(len(failures) == 0) {
		return ChecksBlocked{strings.Join(failures, "\n")}, nil
	}
	if count == 0 && elapsed >= 90 {
		return ChecksBlocked{"No checks reported within 90s. Verify the repository's required checks."}, nil
	}
	if pending || count == 0 {
		return ChecksWaiting{}, nil
	}
	return ChecksFinished{strconv.Itoa(count) + " reported checks finished without failures. Confirm required contexts before merge."}, nil
}

func waitChecks(h *Host, args []string) Checks {
	command := sys.NewCommand("gh")
	command.Args = []string{"pr", "view", args[1], "-R", args[3], "--json", "headRefOid,state,statusCheckRollup"}
	head := rt.AsciiLower(args[5])
	start := h.Clock.Now()
	errorsValue := 0
	var delay int64 = 5
	for {
		if h.Clock.Now()-start >= 3600000000000 {
			return ChecksBlocked{"Checks still pending after one hour. Resume watching the same head."}
		}
		errorValue := ""
		result, err := func() (*sys.Output, error) {
			v, err := h.Process.Run(command)
			if err != nil {
				return nil, err
			}
			return new(v), nil
		}()
		if err != nil {
			switch failure := err.(type) {
			case sys.Nonzero:
				errorValue = rt.Trim(failure.Output.Stderr)
				result = nil
			case sys.IoError:
				errorValue = "Cannot start gh"
				result = nil
			}
		}
		if result != nil {
			errorsValue = 0
			elapsed := (h.Clock.Now() - start) / 1000000000
			verdict, err := checkState(rt.Trim(result.Stdout), head, elapsed)
			if err != nil {
				verdict = ChecksBlocked{"Invalid gh JSON"}
			}
			is := false
			if _, ok := verdict.(ChecksWaiting); ok {
				is = true
			}
			if !is {
				return verdict
			}
		} else {
			errorsValue++
			if errorsValue == 3 {
				return ChecksBlocked{"gh pr view failed after three attempts: " + errorValue}
			}
		}
		h.Clock.Sleep(time.Duration(delay) * time.Second)
		delay = min(delay*2, 45)
	}
}

func watchPr(h *Host, args []string) (byte, error) {
	if !validWatch(args) {
		h.Stdio.Eprintln("Usage: dmb watch-pr <number> -R owner/repo --head <40-character SHA>")
		if len(args) == 2 && args[1] == "--help" {
			return 0, nil
		}
		return 2, nil
	}
	label := args[3] + "#" + args[1] + " " + args[5]
	subject := waitChecks(h, args)
	switch kind := subject.(type) {
	case ChecksFinished:
		if err := h.Stdio.Write([]byte(label + ": " + kind.Value + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	case ChecksBlocked:
		h.Stdio.Eprintln(label + ": " + kind.Value)
		return 1, nil
	case ChecksWaiting:
		return 1, nil
	default:
		panic("unreachable")
	}
}
