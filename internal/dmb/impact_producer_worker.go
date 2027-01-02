package dmb

import (
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func producerEnvironment(h *Host, folder string) []string {
	env := []string{"PYTHONHASHSEED=0", "PYTHONNOUSERSITE=1", "PYTHONDONTWRITEBYTECODE=1", "TZ=UTC", "LC_ALL=C", "TEMP=" + folder, "TMP=" + folder, "TMPDIR=" + folder}
	for _, pair := range h.Env.Entries() {
		key, err := rt.Text(pair.Key)
		if err != nil {
			continue
		}
		if !ciIn([]string{"SYSTEMROOT", "WINDIR", "PATH", "HOME", "USERPROFILE"}, rt.AsciiUpper(key)) {
			continue
		}
		value, err := rt.Text(pair.Value)
		if err != nil {
			continue
		}
		env = append(env, key+"="+value)
	}
	return env
}

func producerContain() error {
	if sys.Target() == sys.Windows {
		if err := scheduleContain(8, 512); err != nil {
			return err
		}
		return nil
	}
	// POSIX CPU seconds, file bytes, and core dump bytes. Only the supervisor
	// and its child inherit these limits, never the parent CLI.
	if CiVolumesLimitResource(0, []int{10, 10}) != 0 || CiVolumesLimitResource(1, []int{1048576, 1048576}) != 0 || CiVolumesLimitResource(4, []int{0, 0}) != 0 {
		return UsageError{Message: "cannot limit producer"}
	}
	return nil
}

func producerCapture(h *Host, cmd sys.Command, input string, group bool) (string, error) {
	options := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: group, ResetSigpipe: true}
	deadline := h.Clock.Now() + 10000000000
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		return "", UsageError{Message: "ValueError"}
	}
	stdout := []byte(nil)
	stderr := []byte(nil)
	if rt.TryUnit(routePump(h, child, input, deadline, &stdout, &stderr, false, 1048576)).Err != nil {
		child.Abort()
		return "", UsageError{Message: "ValueError"}
	}
	result := rt.Try(child.CloseExit())
	if result.Err != nil {
		return "", UsageError{Message: "ValueError"}
	}
	if !result.Value.Exited() {
		return "", UsageError{Message: "ValueError"}
	}
	if result.Value.Number != 0 {
		return "", UsageError{Message: "ValueError"}
	}
	v, err := rt.Text(stdout)
	if err != nil {
		return "", UsageError{Message: "ValueError"}
	}
	return v, nil
}

func producerWorker(h *Host, folder string, args []string) (string, error) {
	if len(args) != 2 || args[0] != "--authorize" {
		return "", UsageError{Message: "PermissionError"}
	}
	if err := producerContain(); err != nil {
		return "", err
	}
	plan, err := controlPacket(h)
	if err != nil {
		return "", err
	}
	argv, err := producerCheck(h, plan, args[1])
	if err != nil {
		return "", err
	}
	cmd := sys.NewCommand(argv[0])
	cmd.Args = slices.Clone(argv[1:len(argv)])
	cmd.Cwd = boardDisplay(plan, "project", "")
	cmd.Env = new(producerEnvironment(h, folder))
	v, err := producerCapture(h, cmd, "", false)
	if err != nil {
		return "", err
	}
	return v, nil
}

func producerObserve(h *Host, row RegressionRecord, store string) (string, error) {
	if row.Producer == "" {
		return "", UsageError{Message: "ValueError"}
	}
	parent, err := rt.ParentPathIn(rt.HostFlavor(), wsReal(h, store))
	if err != nil {
		return "", UsageError{Message: "ValueError"}
	}
	v, err := f2pPathAt(h, parent, ".failure-runs")
	if err != nil {
		return "", err
	}
	dir, err := f2pTemp(h, v, "capture-")
	if err != nil {
		return "", err
	}
	defer func() {
		f2pCleanup(h, dir)
	}()
	exe, err := h.Process.SelfPath()
	if err != nil {
		return "", UsageError{Message: "OSError"}
	}
	cmd := sys.NewCommand(exe)
	cmd.Args = []string{"verify-control", "impact-producer", "--root", ".", "--authorize", row.Project}
	cmd.Cwd = dir
	cmd.Env = new(producerEnvironment(h, dir))
	result, err := producerCapture(h, cmd, row.Producer, true)
	if err != nil {
		return "", err
	}
	v2, err := regressionParse(result)
	if err != nil {
		return "", err
	}
	return regressionJSON(v2), nil
}
