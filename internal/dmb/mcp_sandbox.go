package dmb

import (
	"math"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type ForkOrigin struct {
	ForkedFromCheckpoint string `json:"forked_from_checkpoint,required"`
	ForkedFromThread     string `json:"forked_from_thread,required"`
}

func forkSource(db int, source, checkpoint string) (LiveThread, error) {
	// Match the Studio fallback to current values for an unknown checkpoint.
	sql := "SELECT t.assistant_id,t.harness,t.model,t.repo_root,coalesce(c.values_json,t.values_json) FROM threads t LEFT JOIN checkpoints c ON c.thread_id=t.thread_id AND c.checkpoint_id=?2 AND ?2<>'' WHERE t.thread_id=?1"
	stmt, err := prepareBound(db, sql, []Param{ParamText{source}, ParamText{checkpoint}})
	if err != nil {
		return LiveThread{}, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return LiveThread{}, err
	}
	if !v {
		return LiveThread{}, DbError{Message: "source thread \"" + source + "\" not found"}
	}
	return LiveThread{
		ID:        source,
		Assistant: columnText(stmt, 0),
		Harness:   columnText(stmt, 1),
		Model:     columnText(stmt, 2),
		Repo:      columnText(stmt, 3),
		Values:    columnText(stmt, 4),
		Dir:       "",
		Base:      "",
	}, nil
}

func mcpFork(h *Host, db int, args jsonx.Value, root, tier string) (string, LiveSandbox, error) {
	source := streamString(args, []string{"thread_id"})
	checkpoint := streamString(args, []string{"checkpoint_id"})
	row, err := forkSource(db, source, checkpoint)
	if err != nil {
		return "", LiveSandbox{}, err
	}
	if tier != "ssh" && rt.Trim(root) == "" {
		return "", LiveSandbox{}, DbError{Message: "no repo_root configured on server"}
	}
	var repo string
	if tier == "ssh" {
		repo = rt.Trim(row.Repo)
	} else {
		var v string
		if row.Repo == "" {
			v = "."
		} else {
			v = row.Repo
		}
		v2, err := sandboxRepo(h, root, v)
		if err != nil {
			return "", LiveSandbox{}, err
		}
		repo = v2
	}
	harness := streamString(args, []string{"harness"})
	model := streamString(args, []string{"model"})
	if harness == "" {
		harness = row.Harness
	}
	if harness == "" {
		harness = "auto"
	}
	if model == "" {
		model = row.Model
	}
	var assistant string
	if row.Assistant == "" {
		assistant = "deepmode-worker"
	} else {
		assistant = row.Assistant
	}
	id, err := liveID(db)
	if err != nil {
		return "", LiveSandbox{}, err
	}
	sandbox, err := createSandbox(h, repo, tier, id)
	if err != nil {
		return "", LiveSandbox{}, err
	}
	metadata := jsonx.Encode(ForkOrigin{ForkedFromCheckpoint: checkpoint, ForkedFromThread: source})
	stamp := liveStamp(h)
	if err := executeBound(db, "INSERT INTO threads(thread_id,assistant_id,harness,model,repo_root,worktree_path,base_commit,metadata_json,values_json,created_at,updated_at) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?10)", []Param{ParamText{id}, ParamText{assistant}, ParamText{harness}, ParamText{model}, ParamText{repo}, ParamText{sandbox.RootPath}, ParamText{sandbox.BaseCommit}, ParamText{metadata}, ParamText{row.Values}, ParamText{stamp}}); err != nil {
		errValue := err.(DbError)
		boxDockerRemove(h, sandbox.ContainerID)
		return "", LiveSandbox{}, errValue
	}
	return id, sandbox, nil
}

type SandboxResult struct {
	ExitCode int32  `json:"exit_code,required"`
	Stderr   string `json:"stderr,required"`
	Stdout   string `json:"stdout"`
	Success  bool   `json:"success"`
}

// Sandbox commands always strip subscription keys, regardless of harness configuration.
func sandboxEnvironment(h *Host) []string {
	var env []string
	for _, pair := range h.Env.Entries() {
		key, err := rt.Text(pair.Key)
		if err != nil {
			continue
		}
		if childScrub(key, true) || ciIn([]string{"dmb_secret_proxy", "dmb_secret_proxy_token"}, rt.AsciiLower(key)) {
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

func boxCommand(h *Host, ws StudioWorkspace, command string) (sys.Command, error) {
	blocked := checkCommand(command, fenceRules())
	if !(len(blocked) == 0) {
		reasons := strings.Join(blocked, "; ")
		return sys.Command{}, DbError{Message: "command blocked by guard: " + reasons}
	}
	if ws.Tier == "ssh" {
		v, err := sshCommand(h, ws, command)
		if err != nil {
			return sys.Command{}, err
		}
		return v, nil
	}
	if ws.Tier == "docker" {
		v2, err := boxDockerExec(ws.ContainerID, command)
		if err != nil {
			return sys.Command{}, err
		}
		v3, err := boxDockerCommand(h, v2)
		if err != nil {
			return sys.Command{}, err
		}
		return v3, nil
	}
	if ws.Tier != "local" && ws.Tier != "worktree" || !(ws.ContainerID == "") || !(ws.SshHost == "") {
		return sys.Command{}, DbError{Message: "invalid sandbox tier"}
	}
	dir := ws.Dir
	cwd, err := sandboxRepo(h, "", dir)
	if err != nil {
		return sys.Command{}, err
	}
	if fenceCase(cwd) != fenceCase(dir) {
		return sys.Command{}, DbError{Message: "sandbox directory changed"}
	}
	windows := sys.Target() == sys.Windows
	var shell string
	if windows {
		shell = nativeJoin(rt.Or(h.Env.Var("SystemRoot"), "C:\\Windows"), "System32/cmd.exe")
	} else {
		shell = "/bin/sh"
	}
	var cmd sys.Command
	if windows {
		cmd = sys.WindowsShell(shell, command)
	} else {
		cmd = sys.NewCommand(shell)
	}
	cmd.Cwd = cwd
	if !windows {
		cmd.Args = []string{"-c", command}
	}
	return cmd, nil
}

func mcpExec(h *Host, ws StudioWorkspace, command string, timeout int) (string, error) {
	cmd, err := boxCommand(h, ws, command)
	if err != nil {
		return "", err
	}
	env := sandboxEnvironment(h)
	if !(ws.ProxyToken == "") {
		if ws.ProxyPort == 0 {
			return "", DbError{Message: "sandbox proxy unavailable"}
		}
		env = append(env, "DMB_SECRET_PROXY=http://127.0.0.1:"+strconv.Itoa(int(ws.ProxyPort)))
		env = append(env, "DMB_SECRET_PROXY_TOKEN="+ws.ProxyToken)
	}
	cmd.Env = new(env)
	if timeout == 0 {
		cmd.TimeoutNs = 120000000000
	} else if timeout > 18446744073 {
		cmd.TimeoutNs = math.MaxInt
	} else {
		cmd.TimeoutNs = timeout * 1000000000
	}
	out, err := h.Process.Run(cmd)
	if err != nil {
		if failure, ok := err.(sys.Nonzero); ok {
			out = failure.Output
		} else {
			if failure2, ok2 := err.(sys.IoError); ok2 && failure2.Kind == sys.TimedOut {
				return jsonx.Encode(SandboxResult{ExitCode: 124, Stderr: "command timed out"}), nil
			}
			if _, ok := err.(sys.IoError); ok {
				return jsonx.Encode(SandboxResult{ExitCode: 1, Stderr: "could not execute " + cmd.Program}), nil
			}
		}
	}
	var code int32
	if out.Status.Exited() {
		code = int32(out.Status.Number)
	} else {
		code = 1
	}
	return jsonx.Encode(SandboxResult{ExitCode: code, Stderr: out.Stderr, Stdout: out.Stdout, Success: code == 0}), nil
}
