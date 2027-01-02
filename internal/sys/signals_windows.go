package sys

import (
	"os"
	"syscall"
)

// signalNumbers holds what a Windows console can send. Go reports Ctrl+Break as an interrupt too.
var signalNumbers = map[Signal]os.Signal{
	SigInt: os.Interrupt, SigTerm: syscall.SIGTERM, SigHup: syscall.SIGHUP, SigQuit: syscall.SIGQUIT,
}
