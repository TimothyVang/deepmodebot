package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type ChartJava struct {
	Java   string
	Jar    string
	Folder string
	Dir    string
}

type ChartOutput struct {
	Status jsonx.Value
	Stdout string
	Stderr string
	Error  string
}

func chartJavaCommand(h *Host, ctx ChartJava, tmp, mainValue string, args, jvm []string) sys.Command {
	cmd := sys.NewCommand(ctx.Java)
	cmd.Cwd = ctx.Dir
	cmd.Args = []string{"-Djava.io.tmpdir=" + tmp, "-DTLA-Library=" + ctx.Folder, "-Dstdout.encoding=UTF-8", "-Dstderr.encoding=UTF-8"}
	for _, flag := range jvm {
		cmd.Args = append(cmd.Args, flag)
	}
	cmd.Args = append(cmd.Args, "-cp")
	cmd.Args = append(cmd.Args, ctx.Jar)
	cmd.Args = append(cmd.Args, mainValue)
	for _, arg := range args {
		cmd.Args = append(cmd.Args, arg)
	}
	if sys.Target() != sys.MacOS {
		env := []string{"LC_ALL=C.UTF-8"}
		for _, pair := range h.Env.Entries() {
			key, err := rt.Text(pair.Key)
			if err != nil {
				continue
			}
			if childKey(key) == childKey("LC_ALL") {
				continue
			}
			value, err := rt.Text(pair.Value)
			if err != nil {
				continue
			}
			env = append(env, key+"="+value)
		}
		cmd.Env = new(env)
	}
	return cmd
}

func chartJavaRead(child *sys.Child, data *[]byte, stderr bool, wait int) (bool, error) {
	var read rt.Result[int, error]
	if stderr {
		read = rt.Try(child.ReadStderrWithin(data, wait))
	} else {
		read = rt.Try(child.ReadStdoutWithin(data, wait))
	}
	if read.Err == nil {
		return read.Value == 0, nil
	}
	e := read.Err.(sys.IoError)
	if e.Kind != sys.TimedOut {
		return false, e
	}
	return false, nil
}

func chartJavaDrain(child *sys.Child, out, errValue *[]byte) error {
	stdoutDone := false
	stderrDone := false
	// A timed read can also buffer the other stream. Poll both until both reach EOF.
	for !stdoutDone || !stderrDone {
		if !stdoutDone {
			v, err := chartJavaRead(child, out, false, 25000000)
			if err != nil {
				return err
			}
			stdoutDone = v
		}
		if !stderrDone {
			var v int
			if stdoutDone {
				v = 25000000
			} else {
				v = 0
			}
			v2, err := chartJavaRead(child, errValue, true, v)
			if err != nil {
				return err
			}
			stderrDone = v2
		}
	}
	return nil
}

func chartJavaCapture(h *Host, cmd sys.Command) (ChartOutput, error) {
	opts := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: false, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, opts)
	if err != nil {
		return ChartOutput{}, err
	}
	out := []byte(nil)
	errValue := []byte(nil)
	if err := chartJavaDrain(child, &out, &errValue); err != nil {
		failure := err.(sys.IoError)
		child.Abort()
		return ChartOutput{}, sys.IoError{Kind: failure.Kind, Path: failure.Path}
	}
	var status jsonx.Value
	v, err := child.CloseExit()
	if err != nil {
		return ChartOutput{}, err
	}
	if v.Exited() {
		status = cockpitNum(int(v.Number))
	} else {
		status = jsonx.Value{}
	}
	return ChartOutput{Status: status, Stdout: rt.Lossy(out), Stderr: rt.Lossy(errValue)}, nil
}

func chartJava(h *Host, ctx ChartJava, name, mainValue string, args, jvm []string) (ChartOutput, error) {
	tmp := nativeJoin(ctx.Dir, "tmp-"+name)
	if err := h.Fs.CreateDir(tmp); err != nil {
		failure := err.(sys.IoError)
		return ChartOutput{}, UsageError{Message: "Cannot create " + tmp + ": " + gateMapError(failure.Kind)}
	}
	cmd := chartJavaCommand(h, ctx, tmp, mainValue, args, jvm)
	v, err := chartJavaCapture(h, cmd)
	if err != nil {
		failure := err.(sys.IoError)
		var detail string
		if failure.Kind == sys.NotFound {
			detail = "ENOENT"
		} else {
			detail = gateMapError(failure.Kind)
		}
		return ChartOutput{Status: jsonx.Value{}, Stdout: "", Stderr: "", Error: "spawn " + ctx.Java + " " + detail}, nil
	}
	return v, nil
}
