package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// The session map owns the descriptors between ticks. Remove the session before
// taking ownership, and retire both sockets on completion, expiry or shutdown.
func oauthClose(h *Host, s *PvLogin) {
	if s.Listener >= 0 {
		h.Net.CloseQuiet(sys.FileNumber(s.Listener))
		s.Listener = -1
	}
	if s.Client >= 0 {
		h.Net.CloseQuiet(sys.FileNumber(s.Client))
		s.Client = -1
	}
	s.Input = ""
}

func oauthCloseAll(h *Host, logins *PvLogins) {
	ids := slices.Clone(logins.Sessions.Keys())
	for _, id := range ids {
		found := logins.Sessions.Remove(id)
		if found == nil {
			continue
		}
		s := *found
		oauthClose(h, &s)
	}
}

func oauthFinish(h *Host, s *PvLogin, errorValue string) {
	oauthClose(h, s)
	s.DeviceCode = ""
	s.Verifier = ""
	s.State = ""
	var v string
	if errorValue == "" {
		v = "complete"
	} else {
		v = "error"
	}
	s.Public = tourPut(s.Public, "status", cockpitStr(v))
	if !(errorValue == "") {
		s.Public = tourPut(s.Public, "error", cockpitStr(errorValue))
	}
}

func oauthAccept(h *Host, s *PvLogin) {
	listener := sys.FileNumber(s.Listener)
	result := rt.Try(h.Net.AcceptNonblocking(listener))
	s.Listener = listener.Number()
	if result.Err == nil {
		s.Client = result.Value.Number()
		s.Accepted = h.Clock.Now()
		s.Input = ""
	}
}

func oauthCallbackResponse(h *Host, db int, s *PvLogin) HttpResponse {
	if !strings.HasPrefix(s.Input, "GET ") || !ghbSetupUnique(s.Input) {
		return ghbSetupHTML(400, "Invalid request")
	}
	subject := pvCallback(s.Input, s.Path, s.State)
	switch kind := subject.(type) {
	case PvCallbackNotFound:
		return ghbSetupHTML(404, "Not found")
	case PvCallbackBadRequest:
		return ghbSetupHTML(400, "Invalid callback")
	case PvCallbackError:
		oauthFinish(h, s, "authorization declined")
		return ghbSetupHTML(400, "Authorization declined")
	case PvCallbackCode:
		if err := oauthExchange(h, db, s.Rule, OAuthGrant{State: s.State, Verifier: s.Verifier, Redirect: s.Redirect, Code: kind.Value}); err != nil {
			failure := err.(DbError)
			oauthFinish(h, s, failure.Message)
			return ghbSetupHTML(500, "Login failed")
		}
		oauthFinish(h, s, "")
		return ghbSetupHTML(200, "Login successful. You can close this window.")
	default:
		panic("unreachable")
	}
}

func oauthCallbackTick(h *Host, db int, s *PvLogin) {
	if s.Client < 0 {
		oauthAccept(h, s)
	}
	if s.Client < 0 {
		return
	}
	fd := sys.FileNumber(s.Client)
	s.Client = -1
	if h.Clock.Now()-s.Accepted > 5000000000 {
		h.Net.CloseQuiet(fd)
		return
	}
	buf := []byte(nil)
	n, err := h.Net.RecvUpto(fd, &buf, 8192)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.WouldBlock {
			s.Client = fd.Number()
			return
		}
		if _, ok := err.(sys.IoError); ok {
			h.Net.CloseQuiet(fd)
			return
		}
	}
	if n == 0 || len(s.Input)+n > 32768 {
		h.Net.CloseQuiet(fd)
		return
	}
	part, err := rt.Text(buf)
	if err != nil {
		h.Net.CloseQuiet(fd)
		return
	}
	s.Input += part
	if !strings.Contains(s.Input, "\r\n\r\n") {
		s.Client = fd.Number()
		return
	}
	response := httpWire(oauthCallbackResponse(h, db, s), "", false, false)
	_ = h.Net.Send(fd, response)
	h.Net.CloseQuiet(fd)
}

func oauthPending(h *Host, db int, s *PvLogin, age int) {
	if age >= 600 {
		var v string
		if s.DeviceCode == "" {
			v = "oauth login timed out"
		} else {
			v = "device authorization timed out"
		}
		oauthFinish(h, s, v)
	} else if s.Listener >= 0 {
		oauthCallbackTick(h, db, s)
	} else if !(s.DeviceCode == "") && h.Clock.Now() >= s.NextPoll {
		subject := rt.Try(oauthDevicePoll(h, db, s))
		if subject.Err == nil {
			if subject.Value {
				oauthFinish(h, s, "")
			}
		} else {
			errValue := subject.Err.(DbError)
			oauthFinish(h, s, errValue.Message)
		}
	}
}

func oauthTick(h *Host, server *StudioMcp) {
	ids := slices.Clone(server.Logins.Sessions.Keys())
	for _, id := range ids {
		found := server.Logins.Sessions.Remove(id)
		if found == nil {
			continue
		}
		s := *found
		age := (h.Clock.Now() - s.Start) / 1000000000
		if age >= 900 {
			oauthClose(h, &s)
			continue
		}
		if boardDisplay(s.Public, "status", "") == "pending" {
			oauthPending(h, server.DB, &s, age)
		}
		server.Logins.Sessions.Insert(id, s)
	}
}
