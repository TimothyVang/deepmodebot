package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func httpStop(h *Host, worker HttpWorker) {
	rt.Each(worker.Sockets, h.Net.CloseQuiet)
	rt.Each(worker.Handles, (*sys.Child).Abort)
}

func httpWaitMode(mode string) bool {
	return mode == "wait" || mode == "eval" || mode == "bridge" || mode == "openai"
}

func httpWaitWire(bytesValue []byte, origin string) []byte {
	raw, _ := rt.Text(bytesValue)
	if strings.HasPrefix(raw, "200\ndata: ") {
		return httpWire(HttpResponse{ContentType: "text/event-stream", Body: raw[4:], Status: 200}, origin, false, false)
	}
	if strings.HasPrefix(raw, "200\n") || strings.HasPrefix(raw, "400\n") || strings.HasPrefix(raw, "500\n") || strings.HasPrefix(raw, "502\n") {
		var code uint16
		if strings.HasPrefix(raw, "200") {
			code = 200
		} else if strings.HasPrefix(raw, "400") {
			code = 400
		} else if strings.HasPrefix(raw, "502") {
			code = 502
		} else {
			code = 500
		}
		return httpWire(httpJSON(code, raw[4:len(raw)]), origin, false, false)
	}
	return httpWire(httpError(500, "Studio run ended without a result"), origin, false, false)
}

func httpFlush(h *Host, worker *HttpWorker) {
	if worker.Disconnected || len(worker.Buffer) == 0 {
		return
	}
	subject := rt.Try(h.Net.SendFrom(worker.Sockets[0], worker.Buffer, worker.Written))
	matched := false
	if subject.Err != nil {
		if failure, ok := subject.Err.(sys.IoError); ok && failure.Kind == sys.WouldBlock {
			matched = true
			if h.Clock.Now()-worker.LastWrite > 15000000000 {
				worker.Disconnected = true
			}
		}
	}
	if !matched {
		if subject.Err != nil {
			worker.Disconnected = true
		} else {
			worker.Written += subject.Value
			worker.LastWrite = h.Clock.Now()
			if worker.Written == len(worker.Buffer) {
				worker.Buffer = []byte(nil)
				worker.Written = 0
			}
		}
	}
}

func httpWorkerRead(h *Host, worker *HttpWorker, chunk *[]byte) bool {
	subject := rt.Try(worker.Handles[0].ReadStdoutWithin(chunk, 0))
	if subject.Err != nil {
		if failure, ok := subject.Err.(sys.IoError); ok && failure.Kind == sys.TimedOut {
			if worker.Mode == "stream" && len(worker.Buffer) == 0 && h.Clock.Now()-worker.LastWrite >= 15000000000 {
				worker.Buffer = append(worker.Buffer, ":\n\n"...)
			}
			return false
		}
	}
	if subject.Err != nil {
		return true
	}
	return subject.Value == 0
}

func httpWorkerChunk(h *Host, worker *HttpWorker, chunk []byte, events *[]string) {
	var offset int
	if httpWaitMode(worker.Mode) && worker.Mode != "wait" {
		offset = 0
	} else {
		offset = globalDecode(h, &worker.Decoder, worker.Thread, worker.ID, chunk, events)
	}
	if !worker.Disconnected && worker.Mode != "async" {
		var start int
		if worker.Mode == "stream" {
			start = 0
		} else {
			start = offset
		}
		worker.Buffer = append(worker.Buffer, chunk[start:len(chunk)]...)
		if len(worker.Buffer) > 33554432 {
			worker.Disconnected = true
		}
	}
}

func httpPollWorker(h *Host, worker *HttpWorker, events *[]string) bool {
	if len(worker.Handles) == 0 {
		if !worker.Done || worker.Mode == "async" {
			return true
		}
		httpFlush(h, worker)
		return worker.Disconnected || len(worker.Buffer) == 0
	}
	if !worker.Done {
		chunk := []byte(nil)
		eof := httpWorkerRead(h, worker, &chunk)
		if eof {
			worker.Done = true
			if worker.Mode == "async" {
				return true
			}
			if httpWaitMode(worker.Mode) {
				worker.Buffer = httpWaitWire(worker.Buffer, worker.Origin)
			}
		} else if len(chunk) > 0 && worker.Cron != "@proxy" {
			httpWorkerChunk(h, worker, chunk, events)
		}
	}
	if worker.Mode == "stream" || worker.Done {
		httpFlush(h, worker)
	}
	return worker.Done && (worker.Disconnected || len(worker.Buffer) == 0)
}

// swap_remove can reorder unrelated threads. Sequence numbers preserve FIFO
// within a thread without holding a live process for each waiting request.
func httpReady(workers []HttpWorker, index int) bool {
	for j := range len(workers) {
		if workers[j].Thread == workers[index].Thread && workers[j].Sequence < workers[index].Sequence {
			return false
		}
	}
	return true
}

func httpLaunchPending(h *Host, worker *HttpWorker) {
	found := rt.Clone(worker.Pending)
	if found == nil {
		return
	}
	job := *found
	worker.Pending = nil
	worker.LastWrite = h.Clock.Now()
	child, err := httpStartJob(h, job)
	if err != nil {
		failure := err.(DbError)
		worker.Done = true
		errorValue := httpError(500, failure.Message)
		if worker.Mode == "stream" {
			worker.Buffer = append(worker.Buffer, ("event: error\ndata: " + errorValue.Body + "\n\n")...)
		} else {
			worker.Buffer = httpWire(errorValue, worker.Origin, false, false)
		}
		return
	}
	worker.Handles = append(worker.Handles, child)
}

func httpReap(h *Host, workers *[]HttpWorker, events *[]string) {
	i := 0
	for i < len(*workers) {
		if (*workers)[i].Pending != nil {
			if !httpReady(*workers, i) {
				i++
				continue
			}
			httpLaunchPending(h, &(*workers)[i])
		}
		if !httpPollWorker(h, &(*workers)[i], events) {
			i++
			continue
		}
		worker, ok := rt.SwapRemove(workers, i)
		if !ok {
			break
		}
		httpStop(h, worker)
	}
}
