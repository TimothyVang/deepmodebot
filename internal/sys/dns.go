package sys

import (
	"context"
	"errors"
	"net"
	"strings"
)

const longestHost = 253

// DNS finds the addresses of a host name.
type DNS interface {
	Resolve(host string) ([]string, error)
}

type liveDNS struct{}

func LiveDNS() DNS { return liveDNS{} }

func (liveDNS) Resolve(host string) ([]string, error) {
	if host == "" || len(host) > longestHost || strings.ContainsFunc(host, func(c rune) bool { return c <= ' ' || c == 127 }) {
		return nil, DnsError{DnsInvalidHost, host}
	}
	found, err := net.DefaultResolver.LookupHost(context.Background(), host)
	if err != nil {
		if e, ok := errors.AsType[*net.DNSError](err); ok {
			switch {
			case e.IsNotFound:
				return nil, DnsError{DnsNotFound, host}
			case e.IsTemporary, e.IsTimeout:
				return nil, DnsError{DnsTemporary, host}
			}
		}
		return nil, DnsError{DnsPlatform, host}
	}
	var out []string
	seen := map[string]bool{}
	for _, one := range found {
		if !seen[one] {
			seen[one] = true
			out = append(out, one)
		}
	}
	return out, nil
}
