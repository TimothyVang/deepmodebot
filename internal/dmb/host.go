// Written by hand, not translated.

package dmb

import (
	"fmt"
	"os"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Host is the machine plus the services of this program that tests replace.
type Host struct {
	sys.Host
	LandHost   LandHost
	LandJudge  LandJudge
	LandReader LandReader
}

// Clone copies h so that a caller can replace some of its services.
func (h *Host) Clone() *Host {
	c := *h
	return &c
}

// LiveHost is the real machine.
func LiveHost() *Host { return &Host{Host: sys.Live()} }

// Main runs the program on the real machine and returns its exit code.
func Main() int {
	code, err := main(LiveHost())
	if err != nil {
		fmt.Fprintln(os.Stderr, "dmb:", err)
		return 1
	}
	return int(code)
}
