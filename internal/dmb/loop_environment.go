package dmb

func loopEnvironmentNote(code, output string) string {
	rule := compileRule(`(?i)EPERM[^\n]*listen|listen EPERM|operation not permitted[^\n]*(?:bind|listen|socket)|loopback bind denied|PermissionError:\s*\[(?:Errno 1|WinError 10013)\]`)
	var reason string
	if code == "78" {
		reason = "it exited 78, which reports an environment error"
	} else if code == "127" {
		reason = "it exited 127, so a command was not found"
	} else if findRule(rule, output, 0) != nil {
		reason = "the system refused to open a local port"
	} else {
		return ""
	}
	return "The last check failed because of its environment, not necessarily the code: " + reason + ". Repair the setup or use an installed equivalent before editing product code, and never weaken the check.\n"
}
