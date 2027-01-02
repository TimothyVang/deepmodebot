// Written by hand, not translated.

package main

import (
	"os"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Host is the machine the program runs on.
type Host struct{ sys.Host }

// Clone copies h so that a caller can replace some of its services.
func (h *Host) Clone() *Host {
	c := *h
	return &c
}

func main() { os.Exit(int(runAll(&Host{Host: sys.Live()}))) }
