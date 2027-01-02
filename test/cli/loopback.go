package main

import (
	"slices"
	"strconv"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// The fixture handles one length-delimited request per connection. No external
// service or system proxy participates in the comparisons.
type LocalRequest struct {
	Method  string
	Target  string
	Headers []string
	Body    string
}

type LocalReply struct {
	Status  string
	Mime    string
	Headers string
	Body    string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *LocalReply) SetDefaults() {
	v.Status = "200 OK"
	v.Mime = "application/json"
}

type LocalServer struct {
	API      string
	Second   bool
	Requests []LocalRequest
}

func localListener(h *Host) (*sys.File, error) {
	addr, err := sys.ParseSocket("127.0.0.1:0")
	if err != nil {
		return nil, Failure{Message: "invalid loopback address"}
	}
	fd, err := h.Net.Listen(addr, sys.ListenOptions{})
	if err != nil {
		return nil, err
	}
	if err := h.Net.SetNonblocking(fd, true); err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			h.Net.CloseQuiet(fd)
			return nil, sys.IoError{Kind: failure.Kind, Path: failure.Path}
		default:
			panic("unreachable")
		}
	}
	return fd, nil
}

func localHeader(req LocalRequest, key string) *string {
	for _, line := range req.Headers {
		parts := rt.SplitN(line, ":", 2)
		if len(parts) == 2 && rt.AsciiLower(parts[0]) == key {
			return new(rt.Trim(parts[1]))
		}
	}
	return nil
}

func localParse(raw string) (*LocalRequest, error) {
	end, ok := rt.Find(raw, "\r\n\r\n")
	if !ok {
		return nil, nil
	}
	head := raw[:end]
	lines := rt.Split(head, "\r\n")
	parts := rt.Split(lines[0], " ")
	if err := require(len(parts) == 3, "malformed HTTP request line"); err != nil {
		return nil, err
	}
	req := LocalRequest{Method: parts[0], Target: parts[1], Headers: []string{}, Body: ""}
	end2 := len(lines)
	for i := 1; i < end2; i++ {
		req.Headers = append(req.Headers, lines[i])
	}
	if err := require(localHeader(req, "transfer-encoding") == nil, "fixture requires Content-Length"); err != nil {
		return nil, err
	}
	lenValue, err := rt.ParseCount(rt.Or(localHeader(req, "content-length"), "0"))
	if err != nil {
		return nil, Failure{Message: "invalid request length"}
	}
	size := len(raw) - end - 4
	if size < lenValue {
		return nil, nil
	}
	if err := require(size == lenValue, "unexpected data after request"); err != nil {
		return nil, err
	}
	req.Body = raw[end+4:]
	return new(req), nil
}

func localExchange(h *Host, fd *sys.File, server *LocalServer, deadline int) error {
	bytesValue := []byte(nil)
	for {
		if err := require(h.Clock.Now() < deadline && len(bytesValue) <= 8388608, "incomplete or oversized loopback request"); err != nil {
			return err
		}
		n, err := h.Net.RecvUpto(fd, &bytesValue, 65536)
		if err != nil {
			if failure, ok := err.(sys.IoError); ok {
				if failure.Kind == sys.WouldBlock {
					h.Clock.Sleep(time.Duration(1) * time.Millisecond)
					continue
				}
			}
			if failure2, ok2 := err.(sys.IoError); ok2 {
				return sys.IoError{Kind: failure2.Kind, Path: failure2.Path}
			}
		}
		if err := require(n > 0, "closed loopback request"); err != nil {
			return err
		}
		text, err := rt.Text(bytesValue)
		if err != nil {
			continue
		}
		v, err := localParse(text)
		if err != nil {
			return err
		}
		if v == nil {
			continue
		}
		req := *v
		var reply LocalReply
		switch server.API {
		case "research":
			v2, err := researchReply(req, len(server.Requests) == 0)
			if err != nil {
				return err
			}
			reply = v2
		case "media":
			reply = mediaReply(req)
		case "trending":
			status, body, err := trendingReply(req, server.Second)
			if err != nil {
				return err
			}
			reply = LocalReply{Status: status, Body: body, Mime: "application/json"}
		default:
			reply = LocalReply{Body: directReply(server.API, server.Second && len(server.Requests) == 0), Status: "200 OK", Mime: "application/json"}
		}
		server.Requests = append(server.Requests, req)
		wire := "HTTP/1.1 " + reply.Status + "\r\n" + reply.Headers + "Content-Type: " + reply.Mime + "\r\nContent-Length: " + strconv.Itoa(len(reply.Body)) + "\r\nConnection: close\r\n\r\n" + reply.Body
		if err := h.Net.Send(fd, []byte(wire)); err != nil {
			return err
		}
		return nil
	}
}

func localRun(h *Host, listener *sys.File, server *LocalServer, local GitFixture, exe string, args []string, timeout int) (Ran, error) {
	cmd := sys.NewCommand(exe)
	cmd.Args = slices.Clone(args)
	cmd.Cwd = local.Repo
	cmd.Env = new(slices.Clone(local.Env))
	opts := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	deadline := h.Clock.Now() + timeout
	child, err := h.Process.Spawn(cmd, opts)
	if err != nil {
		return Ran{}, err
	}
	child.CloseStdin()
	out := []byte(nil)
	errValue := []byte(nil)
	done := false
	errorsDone := false
	if err := func() error {
		for !done || !errorsDone {
			err := func() (err error) {
				if err := require(h.Clock.Now() < deadline, "loopback "+args[0]+" timed out"); err != nil {
					return err
				}
				if !done {
					v, err := readPipe(child, &out, false, 1000000)
					if err != nil {
						return err
					}
					done = v
				}
				if !errorsDone {
					var v2 int
					if done {
						v2 = 1000000
					} else {
						v2 = 0
					}
					v3, err := readPipe(child, &errValue, true, v2)
					if err != nil {
						return err
					}
					errorsDone = v3
				}
				fd, err := h.Net.AcceptNonblocking(listener)
				if err != nil {
					if failure, ok := err.(sys.IoError); ok {
						if failure.Kind == sys.WouldBlock {
							return nil
						}
					}
					if failure2, ok2 := err.(sys.IoError); ok2 {
						return sys.IoError{Kind: failure2.Kind, Path: failure2.Path}
					}
				}
				defer func() {
					h.Net.CloseQuiet(fd)
				}()
				if err := localExchange(h, fd, server, deadline); err != nil {
					return err
				}
				return nil
			}()
			if err != nil {
				return err
			}
		}
		now := h.Clock.Now()
		ok := now < deadline
		if ok {
			v, err := child.WaitWithin(deadline - now)
			if err != nil {
				return err
			}
			ok = v != nil
		}
		if err := require(ok, "loopback child timed out"); err != nil {
			return err
		}
		return nil
	}(); err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			child.Abort()
			return Ran{}, sys.IoError{Kind: failure.Kind, Path: failure.Path}
		case Failure:
			child.Abort()
			return Ran{}, Failure{Message: failure.Message}
		default:
			panic("unreachable")
		}
	}
	v, err := child.CloseExit()
	if err != nil {
		return Ran{}, err
	}
	if !v.Exited() {
		return Ran{}, Failure{Message: "loopback child terminated"}
	}
	return Ran{Status: v.Number, Out: rt.Lossy(out), Err: rt.Lossy(errValue)}, nil
}
