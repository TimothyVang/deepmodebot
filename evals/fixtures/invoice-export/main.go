// Command invoice-export is the loopback application that the e2e evaluation drives.
package main

import (
	"fmt"
	"os"

	"github.com/TimothyVang/deepmodebot/internal/dmb"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Host is the machine the program runs on.
type Host struct{ sys.Host }

func main() {
	code, err := run(&Host{Host: sys.Live()})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(int(code))
}

var (
	SqliteOpen        = dmb.SqliteOpen
	SqliteClose       = dmb.SqliteClose
	SqliteExec        = dmb.SqliteExec
	SqliteMessage     = dmb.SqliteMessage
	SqlitePrepare     = dmb.SqlitePrepare
	SqliteStep        = dmb.SqliteStep
	SqliteFinalize    = dmb.SqliteFinalize
	SqliteText        = dmb.SqliteText
	SqliteSize        = dmb.SqliteSize
	SqliteBindText    = dmb.SqliteBindText
	SqliteBindInteger = dmb.SqliteBindInteger
	SqliteNumber      = dmb.SqliteNumber
)
