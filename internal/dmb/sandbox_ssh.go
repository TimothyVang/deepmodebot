package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func sshAllowed(h *Host) bool {
	opt := rt.AsciiLower(rt.Trim(rt.Or(h.Env.Var("DEEPMODE_STUDIO_ALLOW_SSH"), "")))
	if ciIn([]string{"1", "true", "yes"}, opt) {
		return true
	}
	// The fallback home can be ".". A project-local file must never opt in.
	home := deepmodebotHome(h)
	if !rt.IsAbsolute(home) && !strings.HasPrefix(home, "/") {
		return false
	}
	file := nativeJoin(home, "runtime.json")
	raw, err := h.Fs.ReadRegularBoundedNofollow(file, 1048576)
	if err != nil {
		return false
	}
	text, err := rt.Text(raw)
	if err != nil {
		return false
	}
	v, err := jsonx.Parse(text)
	if err != nil {
		v = jsonx.Value{}
	}
	return mcpBool(v, "allow_ssh_sandbox")
}

func sshValidHost(host string) bool {
	if host == "" || strings.HasPrefix(host, "-") {
		return false
	}
	parts := rt.Split(host, "@")
	if len(parts) > 2 {
		return false
	}
	if len(parts) == 2 {
		if parts[0] == "" {
			return false
		}
		for _, b := range []byte(parts[0]) {
			if !rt.IsASCIIAlnum(b) && b != 46 && b != 45 && b != 95 {
				return false
			}
		}
	}
	site := parts[len(parts)-1]
	if site == "" || len(site) > 253 || !rt.IsASCIIAlnum(site[0]) {
		return false
	}
	for _, b := range []byte(site) {
		if !rt.IsASCIIAlnum(b) && b != 46 && b != 45 {
			return false
		}
	}
	return true
}

func sshValidate(host, dir string) error {
	if !sshValidHost(host) {
		return DbError{Message: "invalid ssh host \"" + host + "\""}
	}
	if dir == "" || strings.HasPrefix(dir, "-") || strings.Contains(dir, "\n") || strings.Contains(dir, "\r") || strings.Contains(dir, "\x00") {
		return DbError{Message: "invalid remote ssh directory"}
	}
	return nil
}

func sshQuote(text string) string {
	escaped := rt.Replace(text, "'", "'\"'\"'")
	return "'" + escaped + "'"
}

func sshTransport(h *Host, host, script string, seconds int) sys.Command {
	cmd := sys.NewCommand("ssh")
	cmd.Args = []string{"-o", "BatchMode=yes", "-o", "ConnectTimeout=" + strconv.Itoa(seconds), "-o", "StrictHostKeyChecking=yes", "-o", "ForwardAgent=no", "-o", "ClearAllForwardings=yes", "--", host, script}
	cmd.Env = new(sandboxEnvironment(h))
	return cmd
}

func sshPrepare(h *Host, target, name string) (LiveSandbox, error) {
	if !sshAllowed(h) {
		return LiveSandbox{}, DbError{Message: "ssh sandbox tier is disabled; set DEEPMODE_STUDIO_ALLOW_SSH=1 or allow_ssh_sandbox=true to opt in"}
	}
	if !boxValidName(name) {
		return LiveSandbox{}, DbError{Message: "invalid sandbox name \"" + name + "\""}
	}
	remote := rt.Trim(target)
	if remote == "" {
		remote = rt.Trim(rt.Or(h.Env.Var("DMB_SSH_SANDBOX_HOST"), ""))
	}
	if remote == "" {
		return LiveSandbox{}, DbError{Message: "ssh tier requires repo_root/ssh_host (e.g. spark-10686.tail48ade4.ts.net or user@host:/dir)"}
	}
	parts := rt.SplitN(remote, ":", 2)
	host := parts[0]
	dir, ok := rt.At(parts, 1)
	if !ok {
		dir = "/tmp/dmb-sandboxes/" + name
	}
	if err := sshValidate(host, dir); err != nil {
		return LiveSandbox{}, err
	}
	return LiveSandbox{RootPath: dir, BaseCommit: "", SshHost: host}, nil
}

func sshSandbox(h *Host, target, name string) (LiveSandbox, error) {
	sb, err := sshPrepare(h, target, name)
	if err != nil {
		return LiveSandbox{}, err
	}
	cmd := sshTransport(h, sb.SshHost, "mkdir -p "+sshQuote(sb.RootPath), 2)
	cmd.TimeoutNs = 3000000000
	// Creation is best effort as in Studio. Each actual invocation repeats
	// mkdir and only runs its command after both mkdir and cd succeed.
	if _, err := h.Process.Run(cmd); err != nil {
		switch err.(type) {
		case sys.IoError:
			return sb, nil
		case sys.Nonzero:
			return sb, nil
		default:
			panic("unreachable")
		}
	}
	return sb, nil
}

func sshCommand(h *Host, ws StudioWorkspace, command string) (sys.Command, error) {
	if ws.Tier != "ssh" || !sshAllowed(h) {
		return sys.Command{}, DbError{Message: "ssh sandbox tier is disabled"}
	}
	if err := sshValidate(ws.SshHost, ws.Dir); err != nil {
		return sys.Command{}, err
	}
	if strings.Contains(command, "\x00") {
		return sys.Command{}, DbError{Message: "invalid remote command"}
	}
	dir := sshQuote(ws.Dir)
	return sshTransport(h, ws.SshHost, "mkdir -p "+dir+" && cd "+dir+" && sh -c "+sshQuote(command), 10), nil
}
