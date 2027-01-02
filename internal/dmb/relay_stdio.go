package dmb

import (
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type RelayWait struct {
	Frame    jsonx.Value
	Deadline int
	Retry    int
}

type RelayBridge struct {
	App   RelayDemo
	Port  uint16
	Token string
	Waits []RelayWait
}

func relayEmit(h *Host, reply jsonx.Value) error {
	if !reply.IsNull() {
		if err := h.Stdio.Write([]byte(reply.Encode() + "\n")); err != nil {
			return err
		}
	}
	return nil
}

func relayCall(h *Host, bridge *RelayBridge, frame jsonx.Value, deadline int) (bool, error) {
	op := boardDisplay(frame, "op", "")
	args, _ := frame.Get("args")
	var outcome rt.Result[jsonx.Value, error]
	if bridge.Port == 0 {
		outcome = rt.Try(relayDispatch(&bridge.App, op, args))
	} else {
		// A blocking remote wait would prevent this same bridge from issuing the matching action.
		if op == "waitFor" {
			if _, err := relayDispatch(&bridge.App, op, args); err != nil {
				failure := err.(UsageError)
				if err := relayEmit(h, relayReply(frame, jsonx.Value{}, failure.Message)); err != nil {
					return false, err
				}
				return true, nil
			}
			args = tourPut(args, "timeoutMs", cockpitNum(0))
		}
		outcome = rt.Try(relayRemote(h, bridge.Port, bridge.Token, op, args))
	}
	matched := false
	if outcome.Err != nil {
		if failure, ok2 := outcome.Err.(UsageError); ok2 {
			matched = true
			if err := relayEmit(h, relayReply(frame, jsonx.Value{}, failure.Message)); err != nil {
				return false, err
			}
		}
	}
	if !matched {
		if op == "waitFor" && !mcpBool(outcome.Value, "matched") && h.Clock.Now() < deadline {
			return false, nil
		}
		if err := relayEmit(h, relayReply(frame, outcome.Value, "")); err != nil {
			return false, err
		}
	}
	return true, nil
}

func relayTick(h *Host, bridge *RelayBridge) error {
	i := 0
	for i < len(bridge.Waits) {
		now := h.Clock.Now()
		if now < bridge.Waits[i].Retry && now < bridge.Waits[i].Deadline {
			i++
			continue
		}
		var frame jsonx.Value = bridge.Waits[i].Frame
		deadline := bridge.Waits[i].Deadline
		v, err := relayCall(h, bridge, frame, deadline)
		if err != nil {
			return err
		}
		if v {
			if _, ok := rt.SwapRemove(&bridge.Waits, i); !ok {
				break
			}
		} else {
			if bridge.Port == 0 {
				bridge.Waits[i].Retry = now
			} else {
				bridge.Waits[i].Retry = now + 50000000
			}
			i++
		}
	}
	return nil
}

func relayRoute(h *Host, bridge *RelayBridge, line string) error {
	frame := relayFrame(line)
	if frame.Lookup("op") == nil {
		if err := relayEmit(h, frame); err != nil {
			return err
		}
		return nil
	}
	args, _ := frame.Get("args")
	now := h.Clock.Now()
	deadline := relayDeadline(args, now)
	v, err := relayCall(h, bridge, frame, deadline)
	if err != nil {
		return err
	}
	if !v {
		if len(bridge.Waits) >= 256 {
			if err := relayEmit(h, relayReply(frame, jsonx.Value{}, "Too many pending waits")); err != nil {
				return err
			}
			return nil
		}
		bridge.Waits = append(bridge.Waits, RelayWait{Frame: frame, Deadline: deadline, Retry: now})
	}
	return nil
}

func relayReader(h *Host, queue *rt.Channel[string]) {
	reader := FrameReader{Chunk: []byte(nil)}
	for {
		next, err := nextFrame(h, &reader)
		if err != nil {
			break
		}
		if next == nil {
			break
		}
		queue.Send(next.Raw)
	}
	queue.Send("")
}

func relayConsume(h *Host, bridge *RelayBridge, queue *rt.Channel[string]) error {
	eof := false
	for !eof || !(len(bridge.Waits) == 0) {
		if err := relayTick(h, bridge); err != nil {
			return err
		}
		if eof {
			h.Clock.Sleep(time.Duration(5) * time.Millisecond)
			continue
		}
		var line string
		if len(bridge.Waits) == 0 {
			v, err := queue.Recv()
			if err != nil {
				break
			}
			line = v
		} else {
			result := queue.TryRecv()
			if result.Err != nil {
				h.Clock.Sleep(time.Duration(5) * time.Millisecond)
				continue
			}
			line = result.Value
		}
		if line == "" {
			eof = true
			continue
		}
		if err := relayRoute(h, bridge, line); err != nil {
			return err
		}
	}
	return nil
}

func relayStdio(h *Host, port uint16, token string) (byte, error) {
	bridge := RelayBridge{App: RelayDemo{Revision: 1}, Port: port, Token: token}
	queue := rt.NewChannel[string](32)
	defer func() {
		queue.Release()
	}()
	var result rt.Result[struct{}, error]
	{
		reader := rt.Start(func() { relayReader(h, queue) })
		status := rt.TryUnit(relayConsume(h, &bridge, queue))
		queue.Close()
		reader.Join()
		result = status
	}
	if result.Err != nil {
		errorValue := result.Err.(sys.IoError)
		return 0, errorValue
	}
	return 0, nil
}
