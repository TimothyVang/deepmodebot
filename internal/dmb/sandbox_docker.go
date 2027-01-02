package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Only issue commands against the local daemon and an already installed image.
// In particular, an inherited Docker context must not redirect a workspace bind.
func boxDockerCommand(h *Host, args []string) (sys.Command, error) {
	found := routeExecutable(h, "docker")
	if found == nil {
		return sys.Command{}, DbError{Message: "docker not found on PATH for Tier-2 sandbox"}
	}
	program := *found
	windows := sys.Target() == sys.Windows
	if windows && !strings.HasSuffix(rt.AsciiLower(program), ".exe") {
		return sys.Command{}, DbError{Message: "docker.exe required for Tier-2 sandbox"}
	}
	cmd := sys.NewCommand(program)
	var v string
	if windows {
		v = "npipe:////./pipe/docker_engine"
	} else {
		v = "unix:///var/run/docker.sock"
	}
	cmd.Args = []string{"--host", v}
	for _, arg := range args {
		cmd.Args = append(cmd.Args, arg)
	}
	cmd.TimeoutNs = 120000000000
	cmd.Env = new(sandboxEnvironment(h))
	return cmd, nil
}

func boxDockerArgs(name, path string) ([]string, error) {
	if !boxValidName(name) || path == "" || strings.Contains(path, "\n") || strings.Contains(path, "\r") {
		return nil, DbError{Message: "invalid Docker sandbox workspace"}
	}
	// A colon other than a Windows drive separator changes Docker's -v syntax.
	if strings.Contains(path, ":") && !(sys.Target() == sys.Windows && len(path) > 2 && path[1] == 58 && !strings.Contains(path[2:len(path)], ":")) {
		return nil, DbError{Message: "invalid Docker sandbox mount"}
	}
	return []string{"run", "-d", "--rm", "--pull=never", "--cap-drop=ALL", "--security-opt=no-new-privileges:true", "--pids-limit=256", "--memory=2g", "--name", "dmb-sb-" + name, "-v", path + ":/workspace", "-w", "/workspace", "node:24-slim", "sleep", "3600"}, nil
}

func boxContainerID(id string) bool {
	if len(id) != 64 {
		return false
	}
	for _, b := range []byte(id) {
		if !(b >= 48 && b <= 57) && !(b >= 97 && b <= 102) {
			return false
		}
	}
	return true
}

func boxDockerCreate(h *Host, parent string, target, name string) (LiveSandbox, error) {
	v, err := boxDockerArgs(name, target)
	if err != nil {
		return LiveSandbox{}, err
	}
	cmd, err := boxDockerCommand(h, v)
	if err != nil {
		return LiveSandbox{}, err
	}
	if err := h.Fs.CreateDirMode(target, 448); err != nil {
		return LiveSandbox{}, DbError{Message: "mkdir sandbox dir: " + target}
	}
	path, err := sandboxRepo(h, parent, target)
	if err != nil {
		return LiveSandbox{}, err
	}
	if !sameWorkspace(path, target) {
		return LiveSandbox{}, DbError{Message: "sandbox directory changed"}
	}
	output, err := h.Process.Run(cmd)
	if err != nil {
		switch failure := err.(type) {
		case sys.Nonzero:
			detail := failure.Output.Stdout + failure.Output.Stderr
			return LiveSandbox{}, DbError{Message: "docker run failed: " + rt.Trim(detail)}
		case sys.IoError:
			return LiveSandbox{}, DbError{Message: "docker run failed: cannot execute docker"}
		default:
			panic("unreachable")
		}
	}
	id := rt.Trim(output.Stdout)
	if !boxContainerID(id) {
		return LiveSandbox{}, DbError{Message: "docker run failed: invalid container ID"}
	}
	return LiveSandbox{RootPath: path, BaseCommit: "", ContainerID: id}, nil
}

func boxDockerExec(id, command string) ([]string, error) {
	if !boxContainerID(id) {
		return nil, DbError{Message: "missing or invalid sandbox container ID"}
	}
	return []string{"exec", id, "sh", "-c", command}, nil
}

// A live registry entry or a failed creation owns the ID, never a persisted path.
func boxDockerRemove(h *Host, id string) {
	if !boxContainerID(id) {
		return
	}
	cmd, err := boxDockerCommand(h, []string{"rm", "-f", id})
	if err != nil {
		return
	}
	if _, err := h.Process.Run(cmd); err != nil {
		return
	}
}
