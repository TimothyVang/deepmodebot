package main

import (
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func isolatedEnv(h *Host, base string, home, bin string) []string {
	env := []string{"TMP=" + base, "TEMP=" + base, "TMPDIR=" + base}
	env = append(env, "PATH="+bin)
	env = append(env, "HOME="+home)
	env = append(env, "USERPROFILE="+home)
	env = append(env, "DEEPMODEBOT_HOME="+home)
	env = append(env, "DMB_STUDIO_DB="+join(home, "studio.sqlite"))
	env = append(env, "GIT_CONFIG_NOSYSTEM=1")
	env = append(env, "GIT_CONFIG_GLOBAL="+join(home, "gitconfig"))
	env = append(env, "GIT_CEILING_DIRECTORIES="+home)
	env = append(env, "GIT_TERMINAL_PROMPT=0")
	env = append(env, "LANG=C")
	if sys.Target() == sys.Windows {
		for _, name := range []string{"SystemRoot", "WINDIR"} {
			current := h.Env.Var(name)
			if current != nil {
				env = append(env, name+"="+rt.Or(current, ""))
			}
		}
		env = append(env, "APPDATA="+home)
		env = append(env, "LOCALAPPDATA="+home)
		env = append(env, "PATHEXT=.EXE")
	}
	return env
}

func isolatedRun(h *Host, exe string, args []string, repo string, env []string, timeout int) (Ran, error) {
	cmd := sys.NewCommand(exe)
	cmd.Args = slices.Clone(args)
	cmd.Cwd = repo
	cmd.Env = new(slices.Clone(env))
	cmd.TimeoutNs = timeout
	v, err := execute(h, cmd)
	if err != nil {
		return Ran{}, err
	}
	return v, nil
}

// Only fixed SQL from the test fixtures is passed to this helper.
func seed(path, sql string) error {
	name, err := sys.CString(path)
	if err != nil {
		return Failure{Message: "invalid database path"}
	}
	query, err := sys.CString(sql)
	if err != nil {
		return Failure{Message: "invalid SQL text"}
	}
	handle := rt.Filled[int](1, 0)
	opened := FixtureDbOpen(name, &handle, 6, 0)
	defer func() {
		FixtureDbClose(handle[0])
	}()
	if err := require(opened == 0, "SQLite open failed ("+strconv.Itoa(int(opened))+") at "+path); err != nil {
		return err
	}
	result := FixtureDbExec(handle[0], query, 0, 0, 0)
	if err := require(result == 0, "SQLite fixture failed ("+strconv.Itoa(int(result))+") at "+path); err != nil {
		return err
	}
	return nil
}
