package sys

import (
	"net/netip"
	"unsafe"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// ParseSocket reads an address with its port, like 1.2.3.4:80 or [::1]:80.
func ParseSocket(s string) (netip.AddrPort, error) {
	a, err := netip.ParseAddrPort(s)
	if err != nil {
		return netip.AddrPort{}, rt.Malformed{}
	}
	return a, nil
}

// ParseAddr reads an IPv4 or IPv6 address without port or zone.
func ParseAddr(s string) (netip.Addr, error) {
	a, err := netip.ParseAddr(s)
	if err != nil || a.Zone() != "" {
		return netip.Addr{}, rt.Malformed{}
	}
	return a, nil
}

func ParseIPv4(s string) (netip.Addr, error) {
	a, err := ParseAddr(s)
	if err == nil && !a.Is4() {
		return netip.Addr{}, rt.Malformed{}
	}
	return a, err
}

func ParseIPv6(s string) (netip.Addr, error) {
	a, err := ParseAddr(s)
	if err == nil && !a.Is6() {
		return netip.Addr{}, rt.Malformed{}
	}
	return a, err
}

func SocketOf(ip string, port uint16) (netip.AddrPort, error) {
	a, err := ParseAddr(ip)
	return netip.AddrPortFrom(a, port), err
}

// Ptr reads memory that a C library owns. Address must stay valid and lie outside the Go heap.
type Ptr[T any] struct{ Address int }

func (p Ptr[T]) At(i int) T {
	var zero T
	address := uintptr(p.Address) + uintptr(i)*unsafe.Sizeof(zero)
	return **(**T)(unsafe.Pointer(&address))
}
