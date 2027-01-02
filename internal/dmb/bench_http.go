package dmb

import (
	"math"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type BenchEndpoint struct {
	Host string
	Port uint16
	Path string
}

func benchURL(url string) (BenchEndpoint, error) {
	quoted := simDebug(url)
	if !strings.HasPrefix(url, "http://") {
		return BenchEndpoint{}, UsageError{Message: "only http:// local benchmark URLs are supported (got " + quoted + ")"}
	}
	raw := url[7:len(url)]
	end, ok := rt.Find(raw, "/")
	if !ok {
		end = len(raw)
	}
	authority := raw[:end]
	var path string
	if end == len(raw) {
		path = "/"
	} else {
		path = raw[end:len(raw)]
	}
	split := len(authority)
	if strings.HasPrefix(authority, "[") {
		closeValue, ok2 := rt.Find(authority, "]")
		if !ok2 {
			return BenchEndpoint{}, UsageError{Message: "unclosed IPv6 bracket in " + quoted}
		}
		split = closeValue + 1
		if split < len(authority) && authority[split] != 58 {
			return BenchEndpoint{}, UsageError{Message: "invalid host/port in " + quoted}
		}
	} else {
		for i := range len(authority) {
			if authority[i] == 58 {
				split = i
			}
		}
	}
	var port uint16 = 80
	if split < len(authority) {
		v, err := rt.ParseUint(authority[split+1:len(authority)], uint16(math.MaxUint16))
		if err != nil {
			return BenchEndpoint{}, UsageError{Message: "invalid port in " + quoted}
		}
		port = v
	}
	return BenchEndpoint{Host: authority[:split], Port: port, Path: path}, nil
}

type BenchFrame struct {
	Status   uint16
	Close    bool
	Length   *int
	Chunked  bool
	Trailers bool
	Offset   int
}

func benchParseHeader(state *BenchFrame, data []byte) (bool, error) {
	found := httpEnd(data, 0, true)
	if found == nil {
		return false, nil
	}
	end := *found
	head, err := rt.Text(data[:end])
	if err != nil {
		return false, UsageError{Message: "invalid HTTP header"}
	}
	lines := rt.Lines(head)
	v, _ := rt.At(lines, 0)
	status, _ := rt.At(rt.Fields(v), 1)
	v2, err := rt.ParseUint(status, uint16(math.MaxUint16))
	if err != nil {
		return false, UsageError{Message: "invalid HTTP status"}
	}
	state.Status = v2
	for _, line := range lines {
		at, ok3 := rt.Find(line, ":")
		if !ok3 {
			continue
		}
		key := rt.AsciiLower(rt.Trim(line[:at]))
		value := rt.AsciiLower(rt.Trim(line[at+1 : len(line)]))
		if key == "content-length" {
			state.Length = rt.Try(rt.ParseCount(value)).Option()
		}
		if key == "transfer-encoding" {
			state.Chunked = strings.Contains(value, "chunked")
		}
		if key == "connection" {
			state.Close = strings.Contains(value, "close")
		}
	}
	state.Offset = end + 4
	return true, nil
}

func benchResponse(state *BenchFrame, data []byte, eof bool) (bool, error) {
	if state.Offset == 0 {
		v, err := benchParseHeader(state, data)
		if err != nil {
			return false, err
		}
		if !v {
			return false, nil
		}
	}
	if !state.Chunked {
		if state.Length != nil {
			n := *state.Length
			return len(data)-state.Offset >= n, nil
		}
		return !state.Close || eof, nil
	}
	for {
		found := httpEnd(data, state.Offset, false)
		if found == nil {
			return false, nil
		}
		next := *found
		if state.Trailers {
			if next == state.Offset {
				return true, nil
			}
			state.Offset = next + 2
			continue
		}
		found2 := httpChunkLen(data[state.Offset:next])
		if found2 == nil {
			return false, UsageError{Message: "invalid HTTP chunk"}
		}
		n := *found2
		if n == 0 {
			state.Trailers = true
			state.Offset = next + 2
			continue
		}
		if len(data)-next < n+4 {
			return false, nil
		}
		state.Offset = next + n + 4
	}
}

func benchExchange(h *Host, fd *sys.File, request string) *rt.Tuple2[uint16, bool] {
	if err := h.Net.Send(fd, []byte(request)); err != nil {
		return nil
	}
	frame := BenchFrame{}
	buf := []byte(nil)
	last := h.Clock.Now()
	for {
		n, err := h.Net.RecvUpto(fd, &buf, 65536)
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.WouldBlock {
				if h.Clock.Now()-last > 5000000000 {
					return nil
				}
				h.Clock.Sleep(time.Duration(1) * time.Millisecond)
				continue
			}
			if _, ok := err.(sys.IoError); ok {
				return nil
			}
		}
		last = h.Clock.Now()
		v, err := benchResponse(&frame, buf, n == 0)
		if err != nil {
			return nil
		}
		if v {
			return new(rt.Tuple2[uint16, bool]{A: frame.Status, B: frame.Close})
		}
		if n == 0 || len(buf) > httpBodyLimit {
			return nil
		}
	}
}

type BenchSample struct {
	Times  []int
	Errors int
}

func benchWorker(h *Host, addr *netip.AddrPort, request string, record, stop int) BenchSample {
	result := BenchSample{}
	for h.Clock.Now() < stop {
		benchRequestOnce(h, addr, request, record, stop, &result)
	}
	return result
}

func benchRequestOnce(h *Host, addr *netip.AddrPort, request string, record, stop int, result *BenchSample) {
	func() {
		now := h.Clock.Now()
		var opened **sys.File
		if addr != nil {
			opened = rt.Try(h.Net.Connect(*addr, new(sys.Timespec{Sec: 5, Nsec: 0}))).Option()
		} else {
			opened = nil
		}
		if opened == nil {
			if now >= record {
				result.Errors++
			}
			h.Clock.Sleep(time.Duration(5) * time.Millisecond)
			return
		}
		defer func() {
			h.Net.CloseQuiet(*opened)
		}()
		if err := h.Net.SetNonblocking(*opened, true); err != nil {
			result.Errors++
			return
		}
		for {
			start := h.Clock.Now()
			found := benchExchange(h, *opened, request)
			if found == nil {
				if now >= record {
					result.Errors++
				}
				break
			}
			if now >= record {
				if found.A >= 400 {
					result.Errors++
				} else {
					result.Times = append(result.Times, h.Clock.Now()-start)
				}
			}
			now = h.Clock.Now()
			if found.B || now >= stop {
				break
			}
		}
	}()
}

func benchHTTP(h *Host, args []string) (byte, error) {
	v, err := gateUsage(h, "bench http", args, benchUsage, []string{"--gzip", "--json"}, []string{"--url", "--concurrency", "--duration", "--warmup"})
	if err != nil {
		return 0, err
	}
	if v != nil {
		return *v, nil
	}
	url := rt.Or(boardOption(args, "--url"), "")
	if url == "" {
		h.Stdio.Eprintln("bench http requires --url")
		return 2, nil
	}
	ep, err := benchURL(url)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("bench http error: " + failure.Message)
		return 2, nil
	}
	v2, err := rt.ParseCount(rt.Or(boardOption(args, "--concurrency"), ""))
	if err != nil {
		v2 = 16
	}
	count := max(1, v2)
	duration, err := rt.ParseFloat(rt.Or(boardOption(args, "--duration"), ""))
	if err != nil {
		duration = 3.0
	}
	warmup, err := rt.ParseFloat(rt.Or(boardOption(args, "--warmup"), ""))
	if err != nil {
		warmup = 0.5
	}
	if count > 65536 || !rt.IsFinite(duration) || !rt.IsFinite(warmup) || duration > 1e9 || warmup > 1e9 {
		h.Stdio.Eprintln("bench http: invalid benchmark size")
		return 2, nil
	}
	host := ep.Host + ":" + strconv.Itoa(int(ep.Port))
	address := parseAddress(h, host)
	var gzip string
	if slices.Contains(args, "--gzip") {
		gzip = "Accept-Encoding: gzip\r\n"
	} else {
		gzip = ""
	}
	request := "GET " + ep.Path + " HTTP/1.1\r\nHost: " + host + "\r\nConnection: keep-alive\r\n" + gzip + "\r\n"
	workers := rt.Filled[byte](count, 0)
	record := h.Clock.Now() + int(warmup*1000000000.0)
	var v3 int
	if duration < 0.01 {
		v3 = 10000000
	} else {
		v3 = int(duration * 1000000000.0)
	}
	stop := record + v3
	results := rt.ParMap(h.Tasks, workers, func(_ byte) BenchSample { return benchWorker(h, address, request, record, stop) })
	var times []int
	errorsValue := 0
	for _, row := range results {
		errorsValue += row.Errors
		for _, dt := range row.Times {
			times = append(times, dt)
		}
	}
	rt.Sort(times)
	total := len(times) + errorsValue
	v5 := float64(total)
	var v4 float64
	if duration < 0.000001 {
		v4 = 0.000001
	} else {
		v4 = duration
	}
	rps := benchOne(v5 / v4)
	p50 := benchMs(times, 50)
	p95 := benchMs(times, 95)
	p99 := benchMs(times, 99)
	maxValue := benchMs(times, 100)
	if slices.Contains(args, "--json") {
		rulesPrint(h, `{"mode":"http","url":`+jsonx.Encode(url)+",\"concurrency\":"+strconv.Itoa(count)+",\"duration_s\":"+rt.ShowFloat(duration)+",\"requests\":"+strconv.Itoa(total)+",\"errors\":"+strconv.Itoa(errorsValue)+",\"rps\":"+rt.ShowFloat(rps)+",\"p50_ms\":"+rt.ShowFloat(p50)+",\"p95_ms\":"+rt.ShowFloat(p95)+",\"p99_ms\":"+rt.ShowFloat(p99)+",\"max_ms\":"+rt.ShowFloat(maxValue)+"}")
	} else {
		rulesPrint(h, "HTTP "+url+" c="+strconv.Itoa(count)+" rps="+benchDisplay(rps)+" p50="+benchDisplay(p50)+"ms p95="+benchDisplay(p95)+"ms p99="+benchDisplay(p99)+"ms max="+benchDisplay(maxValue)+"ms errors="+strconv.Itoa(errorsValue)+"/"+strconv.Itoa(total))
	}
	if errorsValue > 0 {
		return 1, nil
	}
	return 0, nil
}
