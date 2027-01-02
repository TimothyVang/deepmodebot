package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_SandboxSsh_SSHSandboxOptInIsExplicitAndIndependentOfRepositoryConfig(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	h.Fs = sys.NewMemFs()
	h.Process = sys.TestProcess()
	h.Env.Set("DEEPMODEBOT_HOME", "/home")
	if err := h.Fs.MakeDirAll("/home"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/home/.deepmodebot.json", "{\"allow_ssh_sandbox\":true}"); err != nil {
		t.Fatal(err)
	}
	if rt.Try(sshSandbox(h, "example.invalid", "demo")).Err == nil {
		t.Fatal("assert failed: rt.Try(sshSandbox(h, \"example.invalid\", \"demo\")).Err == nil")
	}
	if err := h.Fs.WriteText("/home/runtime.json", `{"allow_ssh_sandbox":"yes"}`); err != nil {
		t.Fatal(err)
	}
	if sshAllowed(h) {
		t.Fatal("assert failed: sshAllowed(h)")
	}
	if err := h.Fs.WriteText("/home/runtime.json", "{\"allow_ssh_sandbox\":true}"); err != nil {
		t.Fatal(err)
	}
	if !sshAllowed(h) {
		t.Fatal("assert failed: !sshAllowed(h)")
	}
	h.Env.Set("DMB_SSH_SANDBOX_HOST", " dev@example.invalid ")
	sb, err := sshSandbox(h, "", "demo")
	if err != nil {
		t.Fatal(err)
	}
	if !(sb.SshHost == "dev@example.invalid" && sb.RootPath == "/tmp/dmb-sandboxes/demo") {
		t.Fatal("assert failed: !(sb.SshHost == \"dev@example.invalid\" && sb.RootPath == \"/tmp/dmb-sandboxes/demo\")")
	}
	h.Env.Set("DEEPMODEBOT_HOME", ".")
	if sshAllowed(h) {
		t.Fatal("assert failed: sshAllowed(h)")
	}
	h.Env.Set("DEEPMODE_STUDIO_ALLOW_SSH", " YeS ")
	if !sshAllowed(h) {
		t.Fatal("assert failed: !sshAllowed(h)")
	}
	for _, target := range []string{":dir", "-not-a-host", "a@@b", "a@-b", "host:", "host:-dir", "host:a\nb", "a b", "user@"} {
		if rt.Try(sshPrepare(h, target, "demo")).Err == nil {
			t.Fatal("assert failed: rt.Try(sshPrepare(h, target, \"demo\")).Err == nil")
		}
	}
	if rt.Try(sshPrepare(h, "host", "../bad")).Err == nil {
		t.Fatal("assert failed: rt.Try(sshPrepare(h, \"host\", \"../bad\")).Err == nil")
	}
}

func Test_SandboxSsh_SSHSandboxBuildsANoninteractiveCommandAndRechecksPermissionBeforeUse(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	h.Fs = sys.NewMemFs()
	h.Env.Set("DEEPMODE_STUDIO_ALLOW_SSH", "1")
	sb, err := sshPrepare(h, "dev@build.invalid:/repo's dir:src", "demo")
	if err != nil {
		t.Fatal(err)
	}
	ws := StudioWorkspace{
		ID:      "id",
		Name:    "demo",
		Tier:    "ssh",
		Thread:  "",
		Repo:    "",
		Base:    "",
		Created: "",
		SshHost: sb.SshHost,
		Dir:     sb.RootPath,
	}
	cmd, err := sshCommand(h, ws, "printf 'hello'")
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(cmd.Args, []string{"-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "-o", "StrictHostKeyChecking=yes", "-o", "ForwardAgent=no", "-o", "ClearAllForwardings=yes", "--", "dev@build.invalid", `mkdir -p '/repo'"'"'s dir:src' && cd '/repo'"'"'s dir:src' && sh -c 'printf '"'"'hello'"'"''`}) {
		t.Fatal("assert failed: !rt.Equal(cmd.Args, []string{\"-o\", \"BatchMode=yes\", \"-o\", \"ConnectTimeout=10\", \"-o\", \"StrictHostKeyChecking=yes\", \"-o\", \"ForwardAgent=no\", \"-o\", \"ClearAllForwardings=yes\", \"--\", \"dev@build.invalid\", `mkdir -p '/repo'\"'\"'s dir:src' && cd '/repo'\"'\"'s dir:src' && sh -c 'printf '\"'\"'hello'\"'\"''`})")
	}
	h.Env.Set("DEEPMODE_STUDIO_ALLOW_SSH", "false")
	if rt.Try(sshCommand(h, ws, "pwd")).Err == nil {
		t.Fatal("assert failed: rt.Try(sshCommand(h, ws, \"pwd\")).Err == nil")
	}
}
