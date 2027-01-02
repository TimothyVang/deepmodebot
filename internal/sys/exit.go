package sys

// Exit codes that stand for a signal on Windows, which has none.
const (
	// killedCode ends a child that ran too long or was aborted.
	killedCode = 0xC0000009
	// signalCode plus the number of a signal ends a process that Kill was called on.
	signalCode = 0xE0424C00
)

// windowsExit turns an exit code of Windows into the signal or the code that Unix would report.
func windowsExit(code uint32) Exit {
	switch {
	case code == 0xC000013A:
		return ExitSignal(2)
	case code == 0xC000001D:
		return ExitSignal(4)
	case code == 0x80000003:
		return ExitSignal(5)
	case code == 0xC0000409, code == 0xC0000374:
		return ExitSignal(6)
	case code >= 0xC000008E && code <= 0xC0000095:
		return ExitSignal(8)
	case code == killedCode:
		return ExitSignal(9)
	case code == 0xC0000005, code == 0xC00000FD:
		return ExitSignal(11)
	case code > signalCode && code <= signalCode+255:
		return ExitSignal(byte(code - signalCode))
	case code > 255 && byte(code) == 0:
		return ExitCode(1)
	}
	return ExitCode(byte(code))
}
