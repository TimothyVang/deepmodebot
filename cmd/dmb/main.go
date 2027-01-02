// Command dmb is the deepmodebot command line. It also answers to the names deepmode, dmb-net, dmb-gate and dmb-studio.
package main

import (
	"os"

	"github.com/TimothyVang/deepmodebot/internal/dmb"
)

func main() { os.Exit(dmb.Main()) }
