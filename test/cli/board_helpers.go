package main

import (
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Keep execution, Git metadata and evidence inside the disposable workspace.
func boardFixture(h *Host, base, label string) (GitFixture, error) {
	v, err := fixture(h, base, label)
	if err != nil {
		return GitFixture{}, err
	}
	local, err := gitFixture(h, v)
	if err != nil {
		return GitFixture{}, err
	}
	if sys.Target() != sys.Windows {
		if err := fixtureTool(h, "/bin/sh", join(join(local.Home, "bin"), "sh")); err != nil {
			return GitFixture{}, err
		}
	}
	db := join(local.Home, "studio.sqlite")
	trees := join(local.Home, "worktrees")
	if err := h.Fs.WriteText(join(local.Home, "runtime.json"), "{\"db_path\":"+jsonx.Encode(db)+",\"worktrees_dir\":"+jsonx.Encode(trees)+`,"default_sandbox":"local","allowed_harnesses":["claude"],"harness_priority":["claude"],"max_iterations":1,"enable_blinded_judge":false}`); err != nil {
		return GitFixture{}, err
	}
	return local, nil
}

func boardRun(h *Host, local GitFixture, exe string, args []string, status byte) (Ran, error) {
	result, err := isolatedRun(h, exe, args, local.Repo, local.Env, 30000000000)
	if err != nil {
		return Ran{}, err
	}
	if err := require(result.Status == status, exe+" "+jsonx.Encode(args)+": expected "+strconv.Itoa(int(status))+", got "+strconv.Itoa(int(result.Status))+" "+result.Err+" "+result.Out); err != nil {
		return Ran{}, err
	}
	return result, nil
}

func inputRun(h *Host, local GitFixture, exe string, args []string, input string, timeout int) (Ran, error) {
	cmd := sys.NewCommand(exe)
	cmd.Cwd = local.Repo
	cmd.Env = new(slices.Clone(local.Env))
	cmd.Args = slices.Clone(args)
	v, err := captureInput(h, cmd, []byte(input), timeout)
	if err != nil {
		return Ran{}, err
	}
	return v, nil
}
