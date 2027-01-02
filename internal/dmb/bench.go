package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const benchUsage string = "http --url URL [--concurrency N] [--duration SECONDS] [--warmup SECONDS] [--gzip] [--json] | cmd [--runs N] [--warmup N] [--max-peak-mb MB] [--json] [--] COMMAND [ARG...]"

func benchMs(times []int, percent int) float64 {
	if len(times) == 0 {
		return 0.0
	}
	var index int
	if percent == 0 {
		index = 0
	} else {
		index = (len(times)*percent - 1) / 100
	}
	return float64((times[index]+500)/1000) / 1000.0
}

func benchOne(value float64) float64 {
	return float64(int(value*10.0+0.5)) / 10.0
}

func benchDisplay(n float64) string {
	s := rt.ShowFloat(n)
	if strings.HasSuffix(s, ".0") {
		return s[:len(s)-2]
	}
	return s
}

func benchSettings(h *Host, args []string, end int, runs, warmup *int, limit *float64) bool {
	i := 0
	for i < end {
		key := args[i]
		i++
		if key == "--json" {
			continue
		}
		value := args[i]
		i++
		if key == "--runs" {
			v, err := rt.ParseCount(value)
			if err != nil {
				v = *runs
			}
			*runs = v
		}
		if key == "--warmup" {
			v2, err := rt.ParseCount(value)
			if err != nil {
				v2 = *warmup
			}
			*warmup = v2
		}
		if key == "--max-peak-mb" {
			v3, _ := rt.ParseFloat(value)
			*limit = v3
			if !rt.IsFinite(*limit) || *limit <= 0.0 {
				h.Stdio.Eprintln("bench cmd: --max-peak-mb needs a positive number, got '" + value + "'")
				return false
			}
		}
	}
	return true
}

func benchCmd(h *Host, args []string) (byte, error) {
	values := []string{"--runs", "--warmup", "--max-peak-mb"}
	end := 0
	for end < len(args) && strings.HasPrefix(args[end], "-") && args[end] != "--" {
		value := slices.Contains(values, args[end])
		end++
		if value && end < len(args) && !strings.HasPrefix(args[end], "-") {
			end++
		}
	}
	opts := slices.Clone(args[0:end])
	v, err := gateUsage(h, "bench cmd", opts, benchUsage, []string{"--json"}, values)
	if err != nil {
		return 0, err
	}
	if v != nil {
		return *v, nil
	}
	runs := 10
	warmup := 2
	var limit float64
	if !benchSettings(h, args, end, &runs, &warmup, &limit) {
		return 2, nil
	}
	if end < len(args) && args[end] == "--" {
		end++
	}
	if end == len(args) {
		h.Stdio.Eprintln("bench cmd: a command is required after --")
		return 2, nil
	}
	argv := slices.Clone(args[end:len(args)])
	for range warmup {
		benchMeasure(h, argv)
	}
	var times []int
	peak := 0
	errorsValue := 0
	for range runs {
		start := h.Clock.Now()
		ok, bytesValue := benchMeasure(h, argv)
		times = append(times, h.Clock.Now()-start)
		if !ok {
			errorsValue++
		}
		if bytesValue > peak {
			peak = bytesValue
		}
	}
	rt.Sort(times)
	minValue := benchMs(times, 0)
	p50 := benchMs(times, 50)
	p95 := benchMs(times, 95)
	maxValue := benchMs(times, 100)
	mb := float64(peak) / 1048576.0
	shown := benchOne(mb)
	if slices.Contains(opts, "--json") {
		rulesPrint(h, `{"mode":"cmd","runs":`+strconv.Itoa(runs)+",\"errors\":"+strconv.Itoa(errorsValue)+",\"min_ms\":"+rt.ShowFloat(minValue)+",\"p50_ms\":"+rt.ShowFloat(p50)+",\"p95_ms\":"+rt.ShowFloat(p95)+",\"max_ms\":"+rt.ShowFloat(maxValue)+",\"peak_mb\":"+rt.ShowFloat(shown)+"}")
	} else {
		rulesPrint(h, "CMD runs="+strconv.Itoa(runs)+" min="+benchDisplay(minValue)+"ms p50="+benchDisplay(p50)+"ms p95="+benchDisplay(p95)+"ms max="+benchDisplay(maxValue)+"ms peak="+benchDisplay(shown)+"MB errors="+strconv.Itoa(errorsValue))
	}
	if limit > 0.0 && mb > limit {
		h.Stdio.Eprintln("bench cmd: peak memory " + ciDuration(mb, true) + "MB is over the " + benchDisplay(limit) + "MB budget")
		return 1, nil
	}
	if errorsValue > 0 {
		return 1, nil
	}
	return 0, nil
}

func benchCLI(h *Host, args []string) (byte, error) {
	if len(args) == 0 {
		h.Stdio.Eprintln("Usage: dmb-gate bench <http|cmd> ...")
		return 2, nil
	}
	sub := args[0]
	if sub == "cmd" {
		v, err := benchCmd(h, slices.Clone(args[1:len(args)]))
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	if sub == "http" {
		v2, err := benchHTTP(h, slices.Clone(args[1:len(args)]))
		if err != nil {
			return 0, err
		}
		return v2, nil
	}
	if len(args) == 1 && ciIn([]string{"-h", "--help", "help"}, sub) {
		rulesPrint(h, "Usage: dmb gate bench "+benchUsage)
		return 0, nil
	}
	h.Stdio.Eprintln("dmb-gate bench: unknown subcommand '" + sub + "' (expected http or cmd)")
	return 2, nil
}
