package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type PtArgs struct {
	Urls   []string
	Repo   string
	Format string
	Full   bool
	Since  int
	Last   *int
	Width  int
	Color  bool
	Ascii  bool
	Out    *string
	Serve  bool
	Port   uint16
	Limit  int
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *PtArgs) SetDefaults() {
	v.Format = "text"
	v.Width = 80
	v.Port = 8765
	v.Limit = 30
}

func ptFlag(opt *PtArgs, key string, show bool) bool {
	if key == "--json" {
		opt.Format = "json"
		return true
	}
	if key == "--full" {
		opt.Full = true
		return true
	}
	if !strings.HasPrefix(key, "-") && (!show || len(opt.Urls) == 0) {
		opt.Urls = append(opt.Urls, key)
		return true
	}
	if show {
		return false
	}
	switch key {
	case "--frames":
		opt.Format = "frames"
	case "--color":
		opt.Color = true
	case "--ascii":
		opt.Ascii = true
	case "--serve":
		opt.Serve = true
	default:
		return false
	}
	return true
}

func ptRenderOption(opt *PtArgs, key, value string) error {
	switch key {
	case "--format":
		opt.Format = rt.AsciiLower(value)
	case "--last":
		n, _ := rt.ParseCount(value)
		if n == 0 {
			return UsageError{Message: "--last must be >= 1"}
		}
		opt.Last = new(n)
	case "--width":
		v, err := rt.ParseCount(value)
		if err != nil {
			v = 80
		}
		opt.Width = v
	case "--out":
		opt.Out = new(value)
	case "--port":
		port, err := rt.ParseCount(value)
		if err != nil {
			port = 8765
		}
		if port <= 65535 {
			opt.Port = uint16(port)
		} else {
			opt.Port = 8765
		}
	case "--limit":
		n2, err := rt.ParseCount(value)
		if err != nil {
			n2 = 30
		}
		if n2 < 1 {
			opt.Limit = 1
		} else if n2 > 100 {
			opt.Limit = 100
		} else {
			opt.Limit = n2
		}
	default:
		return UsageError{Message: "unknown argument " + simDebug(key)}
	}
	return nil
}

func ptValidateRender(opt PtArgs) error {
	if !ciIn([]string{"text", "frames", "json", "html"}, opt.Format) {
		return UsageError{Message: "--format must be one of text, frames, json, html (got " + simDebug(opt.Format) + ")"}
	}
	if opt.Color && opt.Ascii {
		return UsageError{Message: "--color or --ascii, not both"}
	}
	if opt.Width < 60 {
		return UsageError{Message: "--width is at least 60"}
	}
	return nil
}

func ptArgs(args []string, frames, show bool) (PtArgs, error) {
	opt := PtArgs{Format: "text", Width: 80, Port: 8765, Limit: 30}
	if frames {
		opt.Format = "frames"
	}
	var number *int
	hasRepo := false
	i := 0
	for i < len(args) {
		key := args[i]
		i++
		if ptFlag(&opt, key, show) {
			continue
		}
		if i == len(args) || show && key != "--since" {
			return PtArgs{}, UsageError{Message: "unknown argument " + simDebug(key)}
		}
		value := args[i]
		i++
		switch key {
		case "--since":
			v, _ := rt.ParseCount(value)
			opt.Since = v
		case "--pr":
			index := 0
			for index < len(value) && value[index] == 35 {
				index++
			}
			number = rt.Try(rt.ParseCount(value[index:])).Option()
		case "--repo":
			opt.Repo = value
			hasRepo = true
		default:
			if err := ptRenderOption(&opt, key, value); err != nil {
				return PtArgs{}, err
			}
		}
	}
	if err := ptResolveThreads(&opt, show, hasRepo, number); err != nil {
		return PtArgs{}, err
	}
	return opt, nil
}

func ptResolveThreads(opt *PtArgs, show, withRepo bool, number *int) error {
	hasRepo := withRepo
	if show {
		if len(opt.Urls) == 0 {
			return UsageError{Message: "give a GitHub PR or issue URL"}
		}
		if ptURL(opt.Urls[0]) == nil {
			return UsageError{Message: "give a GitHub PR or issue URL, e.g. https://github.com/owner/repo/pull/12"}
		}
		return nil
	}
	if err := ptValidateRender(*opt); err != nil {
		return err
	}
	if hasRepo && number != nil {
		opt.Urls = append(opt.Urls, "https://github.com/"+opt.Repo+"/pull/"+strconv.Itoa(*number))
		opt.Repo = ""
		hasRepo = false
	}
	if len(opt.Urls) == 0 && !hasRepo {
		return UsageError{Message: "give thread URLs, --pr N --repo owner/name, or --repo owner/name"}
	}
	if hasRepo && !ptRepo(opt.Repo) {
		return UsageError{Message: "--repo takes owner/repo"}
	}
	for _, url := range opt.Urls {
		if ptURL(url) == nil {
			return UsageError{Message: "not a GitHub PR or issue URL: " + url}
		}
	}
	return nil
}
