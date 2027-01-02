package dmb

import (
	"math"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type DeviceChallenge struct {
	UserCode     string
	DeviceCode   string
	Instructions string
	Uri          string
	Interval     int
}

func devicePath(paths jsonx.Value, key, fallback string) string {
	name := boardDisplay(paths, key, "")
	if name == "" {
		return fallback
	}
	return name
}

func deviceChallenge(login, body jsonx.Value) DeviceChallenge {
	paths, _ := login.Get("response")
	user := pvStringPath(body, devicePath(paths, "userCode", "user_code"))
	code := pvStringPath(body, devicePath(paths, "deviceCode", "device_code"))
	uri := pvStringPath(body, devicePath(paths, "verificationUriComplete", "verification_uri_complete"))
	if uri == "" {
		uri = pvStringPath(body, devicePath(paths, "verificationUri", "verification_uri"))
	}
	seconds := pvF64Path(body, devicePath(paths, "interval", "interval"))
	var interval int
	if seconds < 2.0 {
		interval = 5
	} else if seconds >= float64(math.MaxInt) {
		interval = math.MaxInt
	} else {
		interval = int(seconds)
	}
	var vars rt.Map[string, string]
	vars.Insert("user_code", user)
	return DeviceChallenge{
		UserCode:     user,
		DeviceCode:   code,
		Uri:          uri,
		Interval:     interval,
		Instructions: pvTemplate(boardDisplay(login, "instructions", ""), vars),
	}
}

func deviceNext(now, seconds int) int {
	if seconds > (math.MaxInt-now)/1000000000 {
		return math.MaxInt
	}
	return now + seconds*1000000000
}

func deviceParameters(h *Host, login jsonx.Value, device *string) (rt.Map[string, string], rt.Map[string, string]) {
	v, _ := login.Get("clientId")
	client := oauthResolve(h, v)
	v2, _ := login.Get("baseUrl")
	base := oauthResolve(h, v2)
	end := len(base)
	for end > 0 && base[end-1] == 47 {
		end--
	}
	var vars rt.Map[string, string]
	var params rt.Map[string, string]
	vars.Insert("base", base[:end])
	vars.Insert("client_id", client)
	params.Insert("client_id", client)
	if device != nil {
		vars.Insert("device_code", *device)
		params.Insert("device_code", *device)
		params.Insert("grant_type", "urn:ietf:params:oauth:grant-type:device_code")
	} else {
		scope := strings.Join(visualStrings(login, "scopes"), " ")
		vars.Insert("scope", scope)
		if !(scope == "") {
			params.Insert("scope", scope)
		}
	}
	return params, vars
}

func oauthDeviceStart(h *Host, s *PvLogin) (string, error) {
	login, _ := s.Rule.Get("login")
	if !login.IsObject() {
		return "", DbError{Message: "missing login rule"}
	}
	spec, _ := login.Get("device")
	ok4 := !spec.IsObject()
	if !ok4 {
		v, _ := login.Get("token")
		ok4 = !v.IsObject()
	}
	if ok4 {
		id := boardDisplay(s.Rule, "id", "")
		return "", DbError{Message: "provider \"" + id + "\" missing device/token spec"}
	}
	params, vars := deviceParameters(h, login, nil)
	v2, err := oauthPost(h, spec, params, vars)
	if err != nil {
		return "", err
	}
	challenge := deviceChallenge(login, v2)
	s.UserCode = challenge.UserCode
	s.DeviceCode = challenge.DeviceCode
	s.Instructions = challenge.Instructions
	s.Interval = challenge.Interval
	s.NextPoll = deviceNext(h.Clock.Now(), s.Interval)
	return challenge.Uri, nil
}

func deviceWait(interval int, message string, transport bool) (int, error) {
	if message == "slow_down" || transport && strings.Contains(message, "slow_down") {
		if interval > math.MaxInt-5 {
			return math.MaxInt, nil
		}
		return interval + 5, nil
	}
	if message == "authorization_pending" || transport && strings.Contains(message, "authorization_pending") {
		return interval, nil
	}
	return 0, DbError{Message: message}
}

func oauthDevicePoll(h *Host, db int, s *PvLogin) (bool, error) {
	if h.Clock.Now() < s.NextPoll {
		return false, nil
	}
	login, _ := s.Rule.Get("login")
	params, vars := deviceParameters(h, login, new(s.DeviceCode))
	v, _ := login.Get("token")
	result := rt.Try(oauthPost(h, v, params, vars))
	var message string
	if result.Err != nil {
		e := result.Err.(DbError)

		message = e.Message
	} else {
		reason := pvStringPath(result.Value, "error")
		if reason == "" {
			spec, _ := login.Get("credential")
			cred := pvMapCredential(spec, result.Value, jsonx.Value{}, h.Clock.Wall().Ns/1000000)
			target := streamString(s.Rule, []string{"storeCredentialsAs", "id"})
			if err := oauthPersist(h, db, target, "oauth", cred); err != nil {
				return false, err
			}
			return true, nil
		}
		message = reason
	}
	v2, err := deviceWait(s.Interval, message, result.Err != nil)
	if err != nil {
		return false, err
	}
	s.Interval = v2
	s.NextPoll = deviceNext(h.Clock.Now(), s.Interval)
	return false, nil
}
