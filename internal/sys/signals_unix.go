//go:build unix

package sys

import (
	"os"
	"syscall"
)

var signalNumbers = map[Signal]os.Signal{
	SigInt: syscall.SIGINT, SigTerm: syscall.SIGTERM, SigHup: syscall.SIGHUP,
	SigQuit: syscall.SIGQUIT, SigUsr1: syscall.SIGUSR1, SigUsr2: syscall.SIGUSR2,
}
