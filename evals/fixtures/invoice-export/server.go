package main

import (
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type Client struct {
	Fd     *sys.File
	Start  int
	Input  []byte
	Output []byte
	Sent   int
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *Client) SetDefaults() {
	v.Input = []byte(nil)
	v.Output = []byte(nil)
}

func closeClient(h *Host, c Client) {
	h.Net.CloseQuiet(c.Fd)
}

func finished(h *Host, c *Client, db int, host string) (bool, error) {
	if h.Clock.Now()-c.Start > 15000000000 {
		return true, nil
	}
	if len(c.Output) == 0 {
		v, err := h.Net.RecvUpto(c.Fd, &c.Input, 32768)
		if err != nil {
			return false, err
		}
		if v == 0 {
			return true, nil
		}
		reply, err := request(db, host, c.Input)
		if err != nil {
			reply = new(replyError(500, "Database error"))
		}
		if reply == nil {
			return false, nil
		}
		c.Output = wire(*reply)
	}
	n, err := h.Net.SendFrom(c.Fd, c.Output, c.Sent)
	if err != nil {
		return false, err
	}
	c.Sent += n
	return n == 0 || c.Sent == len(c.Output), nil
}

func pollClients(h *Host, clients *[]Client, db int, host string) {
	i := 0
	for i < len(*clients) {
		closeValue, err := finished(h, &(*clients)[i], db, host)
		if err != nil {
			switch failure := err.(type) {
			case sys.IoError:
				closeValue = failure.Kind != sys.WouldBlock
			}
		}
		if !closeValue {
			i++
			continue
		}
		c, ok := rt.SwapRemove(clients, i)
		if !ok {
			break
		}
		closeClient(h, c)
	}
}

func serve(h *Host, db int, port uint16) (byte, error) {
	address, err := sys.ParseSocket("127.0.0.1:" + strconv.Itoa(int(port)))
	if err != nil {
		return 2, nil
	}
	listener, err := h.Net.Listen(address, sys.ListenOptions{})
	if err != nil {
		return 0, err
	}
	defer func() {
		h.Net.CloseQuiet(listener)
	}()
	if err := h.Net.SetNonblocking(listener, true); err != nil {
		return 0, err
	}
	v, err := h.Net.LocalPort(listener)
	if err != nil {
		return 0, err
	}
	host := "127.0.0.1:" + strconv.Itoa(int(v))
	if err := h.Stdio.Write([]byte("invoice-e2e listening http://" + host + "\n")); err != nil {
		return 0, err
	}
	var clients []Client
	defer func() {
		rt.Each(clients, func(c Client) { closeClient(h, c) })
	}()
	for {
		pollClients(h, &clients, db, host)
		fd, err := h.Net.AcceptNonblocking(listener)
		if err != nil {
			if failure, ok := err.(sys.IoError); ok {
				if failure.Kind == sys.WouldBlock {
					h.Clock.Sleep(time.Duration(5) * time.Millisecond)
					continue
				}
			}
			if failure2, ok2 := err.(sys.IoError); ok2 {
				return 0, sys.IoError{Kind: failure2.Kind, Path: failure2.Path}
			}
		}
		if len(clients) >= 32 {
			h.Net.CloseQuiet(fd)
			continue
		}
		clients = append(clients, Client{Fd: fd, Start: h.Clock.Now(), Input: []byte(nil), Output: []byte(nil)})
	}
}

func options(args []string) *rt.Tuple2[string, uint16] {
	db := ""
	var port uint16 = 18991
	i := 0
	for i < len(args) {
		flag := rt.SplitN(args[i], "=", 2)
		i++
		var value string
		if len(flag) == 2 {
			value = flag[1]
		} else {
			if i == len(args) {
				return nil
			}
			i++
			value = args[i-1]
		}
		subject := flag[0]
		switch subject {
		case "--database":
			db = value
		case "--port":
			v, err := rt.ParseUint(value, uint16(math.MaxUint16))
			if err != nil {
				return nil
			}
			port = v
		default:
			return nil
		}
	}
	if db == "" {
		return nil
	}
	return new(rt.Tuple2[string, uint16]{A: db, B: port})
}

func run(h *Host) (byte, error) {
	args := h.Env.Args()
	found := options(args)
	if found == nil {
		h.Stdio.Eprintln("Usage: invoice --database PATH [--port PORT] (default 18991)")
		if slices.Contains(args, "--help") || slices.Contains(args, "-h") {
			return 0, nil
		}
		return 2, nil
	}
	if result := rt.Try(rt.ParentPathIn(rt.HostFlavor(), found.A)); result.Err == nil {
		if !(result.Value == "") {
			if err := h.Fs.MakeDirAll(result.Value); err != nil {
				return 0, err
			}
		}
	}
	db, err := openDB(found.A)
	if err != nil {
		switch failure := err.(type) {
		case DbError:
			h.Stdio.Eprintln(failure.Message)
			return 1, nil
		default:
			panic("unreachable")
		}
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := initExports(db); err != nil {
		switch failure := err.(type) {
		case DbError:
			h.Stdio.Eprintln(failure.Message)
			return 1, nil
		default:
			panic("unreachable")
		}
	}
	v, err := serve(h, db, found.B)
	if err != nil {
		return 0, err
	}
	return v, nil
}
