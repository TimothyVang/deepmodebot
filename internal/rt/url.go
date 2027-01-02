package rt

import (
	"strconv"

	"github.com/nlnwa/whatwg-url/url"
)

// URL is an absolute address, split and normalized the way browsers do it. net/url reads backslashes,
// tabs and short IPv4 forms differently, which matters when an origin is compared.
type URL struct {
	Text     string
	Scheme   string
	Userinfo string
	// Host keeps the brackets of an IPv6 address.
	Host string
	// Port is nil when it is missing or the default of the scheme.
	Port     *uint16
	Path     string
	Query    *string
	Fragment *string
}

func ParseURL(s string) (URL, error) {
	u, err := url.Parse(s)
	if err != nil {
		return URL{}, Malformed{}
	}
	out := URL{Text: u.Href(false), Scheme: u.Scheme(), Host: u.Hostname(), Path: u.Pathname(), Userinfo: u.Username()}
	if password := u.Password(); password != "" {
		out.Userinfo += ":" + password
	}
	if port, err := strconv.ParseUint(u.Port(), 10, 16); err == nil {
		out.Port = new(uint16(port))
	}
	if u.Query() != "" || u.Search() != "" {
		out.Query = new(u.Query())
	}
	if u.Fragment() != "" {
		out.Fragment = new(u.Fragment())
	}
	return out, nil
}
