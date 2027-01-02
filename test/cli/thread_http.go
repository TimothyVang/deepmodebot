package main

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func threadResponse(raw string) (LocalRequest, error) {
	parts := rt.SplitN(raw, "\r\n\r\n", 2)
	if err := require(len(parts) == 2, "incomplete arena response"); err != nil {
		return LocalRequest{}, err
	}
	lines := rt.Split(parts[0], "\r\n")
	status := rt.Split(lines[0], " ")
	if err := require(len(status) >= 2 && strings.HasPrefix(status[0], "HTTP/"), "malformed arena status"); err != nil {
		return LocalRequest{}, err
	}
	message := LocalRequest{Method: "GET", Target: status[1], Headers: []string{}, Body: parts[1]}
	end := len(lines)
	for i := 1; i < end; i++ {
		message.Headers = append(message.Headers, lines[i])
	}
	if found := localHeader(message, "content-length"); found != nil {
		if err := require(*found == strconv.Itoa(len(message.Body)), "incorrect arena content length"); err != nil {
			return LocalRequest{}, err
		}
	}
	return message, nil
}

func threadGet(h *Host, c *ThreadCase, port uint16, path string, host, status string) (jsonx.Value, error) {
	addr, err := sys.ParseSocket("127.0.0.1:" + strconv.Itoa(int(port)))
	if err != nil {
		return jsonx.Value{}, Failure{Message: "invalid arena address"}
	}
	fd, err := h.Net.Connect(addr, new(sys.Timespec{Sec: 5, Nsec: 0}))
	if err != nil {
		return jsonx.Value{}, err
	}
	defer func() {
		h.Net.CloseQuiet(fd)
	}()
	request := "GET " + path + " HTTP/1.1\r\nHost: " + host + ":" + strconv.Itoa(int(port)) + "\r\nConnection: close\r\n\r\n"
	if err := h.Net.Send(fd, []byte(request)); err != nil {
		return jsonx.Value{}, err
	}
	if err := h.Net.SetNonblocking(fd, true); err != nil {
		return jsonx.Value{}, err
	}
	deadline := h.Clock.Now() + 5000000000
	bytesValue := []byte(nil)
	for {
		if err := require(h.Clock.Now() < deadline && len(bytesValue) < 8388608, "arena request timed out or too large"); err != nil {
			return jsonx.Value{}, err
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
				return jsonx.Value{}, sys.IoError{Kind: failure2.Kind, Path: failure2.Path}
			}
		}
		if n == 0 {
			break
		}
	}
	wire, err := rt.Text(bytesValue)
	if err != nil {
		return jsonx.Value{}, Failure{Message: "invalid arena response bytes"}
	}
	response, err := threadResponse(wire)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(response.Target == status, path+" expected "+status+", received "+response.Target); err != nil {
		return jsonx.Value{}, err
	}
	cache := localHeader(response, "cache-control")
	if status == "200" {
		if err := require(rt.Equal(cache, new("no-store")), "arena response cache policy"); err != nil {
			return jsonx.Value{}, err
		}
	}
	v, err := parse(jsonx.Encode(localHeader(response, "content-type")))
	if err != nil {
		return jsonx.Value{}, err
	}
	c.Records = append(c.Records, v)
	v2, err := parse(jsonx.Encode(cache))
	if err != nil {
		return jsonx.Value{}, err
	}
	c.Records = append(c.Records, v2)
	body, err := threadNormalize(response.Body)
	if err != nil {
		return jsonx.Value{}, err
	}
	var output jsonx.Value
	if path == "/api/threads" && status == "200" {
		v3, err := parse(body)
		if err != nil {
			return jsonx.Value{}, err
		}
		output = v3
	} else {
		v3, err := parse(jsonx.Encode(body))
		if err != nil {
			return jsonx.Value{}, err
		}
		output = v3
	}
	c.Records = append(c.Records, output)
	return output, nil
}

func threadLoopback(h *Host, c *ThreadCase) error {
	if err := threadCheck(h, *c); err != nil {
		return err
	}
	listener, err := localListener(h)
	if err != nil {
		return err
	}
	port, err := h.Net.LocalPort(listener)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			h.Net.CloseQuiet(listener)
			return sys.IoError{Kind: failure.Kind, Path: failure.Path}
		default:
			panic("unreachable")
		}
	}
	h.Net.CloseQuiet(listener)
	cmd := sys.NewCommand(c.Exe)
	cmd.Args = []string{"arena-tui", threadPr, "--serve", "--port", strconv.Itoa(int(port))}
	cmd.Env = new(slices.Clone(c.Local.Env))
	cmd.Cwd = c.Local.Repo
	opts := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, opts)
	if err != nil {
		return err
	}
	child.CloseStdin()
	out := []byte(nil)
	errValue := []byte(nil)
	deadline := h.Clock.Now() + 12000000000
	if err := func() error {
		for {
			done, err := readPipe(child, &out, false, 10000000)
			if err != nil {
				return err
			}
			if _, err := readPipe(child, &errValue, true, 0); err != nil {
				return err
			}
			text := rt.Lossy(out)
			if done || h.Clock.Now() >= deadline {
				return Failure{Message: "arena startup failed: " + text + " " + rt.Lossy(errValue)}
			}
			if strings.Contains(text, "http://127.0.0.1:"+strconv.Itoa(int(port))+"/") {
				v, err := parse(jsonx.Encode(rt.Replace(text, strconv.Itoa(int(port)), "<port>")))
				if err != nil {
					return err
				}
				c.Records = append(c.Records, v)
				break
			}
		}
		initial, err := threadGet(h, c, port, "/", "127.0.0.1", "200")
		if err != nil {
			return err
		}
		v, err := threadGet(h, c, port, "/index.html", "localhost", "200")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v, initial), "index differs from root"); err != nil {
			return err
		}
		if _, err := threadGet(h, c, port, "/", "example.invalid", "403"); err != nil {
			return err
		}
		if _, err := threadGet(h, c, port, "/api/threads", "example.invalid", "403"); err != nil {
			return err
		}
		if err := threadRefresh(h, c.Local.Repo); err != nil {
			return err
		}
		v2, err := threadGet(h, c, port, "/", "127.0.0.1", "200")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v2, initial), "viewer changed before API refresh"); err != nil {
			return err
		}
		latest, err := threadGet(h, c, port, "/api/threads", "localhost", "200")
		if err != nil {
			return err
		}
		v3, err := field(latest, "live")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v3.AsBool(), new(true)), "expected live thread payload"); err != nil {
			return err
		}
		v4, err := firstOf(latest, "threads")
		if err != nil {
			return err
		}
		v5, err := field(v4, "title")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v5.AsString(), new("New title after refresh")), "stale API response"); err != nil {
			return err
		}
		page, err := threadGet(h, c, port, "/", "127.0.0.1", "200")
		if err != nil {
			return err
		}
		if err := require(strings.Contains(rt.Or(page.AsString(), ""), "New title after refresh"), "stale viewer after refresh"); err != nil {
			return err
		}
		return nil
	}(); err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			child.Abort()
			return sys.IoError{Kind: failure.Kind, Path: failure.Path}
		case Failure:
			child.Abort()
			return Failure{Message: failure.Message}
		default:
			panic("unreachable")
		}
	}
	child.Abort()
	return nil
}
