package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_SandboxDocker_DockerSandboxPinsResourcesLocalImageSingleMountAndExpiry(t *testing.T) {
	args, err := boxDockerArgs("demo", "/root with space/th-one")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(args, " ") != "run -d --rm --pull=never --cap-drop=ALL --security-opt=no-new-privileges:true --pids-limit=256 --memory=2g --name dmb-sb-demo -v /root with space/th-one:/workspace -w /workspace node:24-slim sleep 3600" {
		t.Fatal("assert failed: strings.Join(args, \" \") != \"run -d --rm --pull=never --cap-drop=ALL --security-opt=no-new-privileges:true --pids-limit=256 --memory=2g --name dmb-sb-demo -v /root with space/th-one:/workspace -w /workspace node:24-slim sleep 3600\"")
	}
	if !(len(args) == 17 && args[11] == "/root with space/th-one:/workspace") {
		t.Fatal("assert failed: !(len(args) == 17 && args[11] == \"/root with space/th-one:/workspace\")")
	}
	if rt.Try(boxDockerArgs("demo", "/home/box:other")).Err == nil {
		t.Fatal("assert failed: rt.Try(boxDockerArgs(\"demo\", \"/home/box:other\")).Err == nil")
	}
	if rt.Try(boxDockerArgs("../other", "/home/box")).Err == nil {
		t.Fatal("assert failed: rt.Try(boxDockerArgs(\"../other\", \"/home/box\")).Err == nil")
	}
}

func Test_SandboxDocker_DockerExecTakesOnlyAFullContainerIDAndKeepsCommandASingleArgument(t *testing.T) {
	id := "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	for _, bad := range []string{"", "--help", "dmb-sb-demo", "abcdef", id + id} {
		if rt.Try(boxDockerExec(bad, "echo test")).Err == nil {
			t.Fatal("assert failed: rt.Try(boxDockerExec(bad, \"echo test\")).Err == nil")
		}
	}
	args, err := boxDockerExec(id, "echo 'a b'")
	if err != nil {
		t.Fatal(err)
	}
	if !(len(args) == 5 && args[0] == "exec" && args[1] == id && args[2] == "sh" && args[3] == "-c" && args[4] == "echo 'a b'") {
		t.Fatal("assert failed: !(len(args) == 5 && args[0] == \"exec\" && args[1] == id && args[2] == \"sh\" && args[3] == \"-c\" && args[4] == \"echo 'a b'\")")
	}
}
