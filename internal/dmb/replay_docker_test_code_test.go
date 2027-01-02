package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ReplayDockerTest_ReplayUsesAPinnedLocalImageAndPassesTestFilenamesAsIndividualArguments(t *testing.T) {
	image := "sha256:" + strings.Repeat("b", 64)
	request := ReplayRequest{
		Project: "<candidate>",
		Oracle:  "<oracle>",
		Image:   image,
		Timeout: 600,
		Tests:   []string{"test one.js", ".acceptance/test.js"},
	}
	if err := replayRequestCheck(request); err != nil {
		t.Fatal(err)
	}
	args := replayDockerArgs(request.Project, request.Oracle, "<fresh>", request)
	if !(len(args) == 34 && args[0] == "create" && args[2] == "<fresh>") {
		t.Fatal("assert failed: !(len(args) == 34 && args[0] == \"create\" && args[2] == \"<fresh>\")")
	}
	if args[4] != "dmb.replay.project=aaaefb65facc31d49290d0210bf8c51f2535c54055dd981facc7aa99f6033c06" {
		t.Fatal("assert failed: args[4] != \"dmb.replay.project=aaaefb65facc31d49290d0210bf8c51f2535c54055dd981facc7aa99f6033c06\"")
	}
	if !(args[5] == "--pull=never" && args[6] == "--network=none" && args[7] == "--read-only") {
		t.Fatal("assert failed: !(args[5] == \"--pull=never\" && args[6] == \"--network=none\" && args[7] == \"--read-only\")")
	}
	if !(args[8] == "--cap-drop=ALL" && args[9] == "--security-opt=no-new-privileges") {
		t.Fatal("assert failed: !(args[8] == \"--cap-drop=ALL\" && args[9] == \"--security-opt=no-new-privileges\")")
	}
	if !(args[10] == "--user=65534:65534" && args[11] == "--pids-limit=64") {
		t.Fatal("assert failed: !(args[10] == \"--user=65534:65534\" && args[11] == \"--pids-limit=64\")")
	}
	if !(args[12] == "--memory=512m" && args[13] == "--memory-swap=512m" && args[14] == "--cpus=1") {
		t.Fatal("assert failed: !(args[12] == \"--memory=512m\" && args[13] == \"--memory-swap=512m\" && args[14] == \"--cpus=1\")")
	}
	if !(args[15] == "--log-driver=none" && args[16] == "--ulimit=nofile=256:256" && args[17] == "--ulimit=core=0") {
		t.Fatal("assert failed: !(args[15] == \"--log-driver=none\" && args[16] == \"--ulimit=nofile=256:256\" && args[17] == \"--ulimit=core=0\")")
	}
	if args[18] != "--tmpfs=/work:rw,nosuid,nodev,size=128m,mode=1777" {
		t.Fatal("assert failed: args[18] != \"--tmpfs=/work:rw,nosuid,nodev,size=128m,mode=1777\"")
	}
	if args[19] != "--tmpfs=/tmp:rw,noexec,nosuid,nodev,size=32m,mode=1777" {
		t.Fatal("assert failed: args[19] != \"--tmpfs=/tmp:rw,noexec,nosuid,nodev,size=32m,mode=1777\"")
	}
	if args[21] != "type=bind,source=<candidate>,target=/base,readonly" {
		t.Fatal("assert failed: args[21] != \"type=bind,source=<candidate>,target=/base,readonly\"")
	}
	if args[23] != "type=bind,source=<oracle>,target=/work/.acceptance,readonly" {
		t.Fatal("assert failed: args[23] != \"type=bind,source=<oracle>,target=/work/.acceptance,readonly\"")
	}
	if !(args[24] == "--workdir=/work" && args[25] == "--env=HOME=/tmp" && args[26] == "--env=NODE_OPTIONS=") {
		t.Fatal("assert failed: !(args[24] == \"--workdir=/work\" && args[25] == \"--env=HOME=/tmp\" && args[26] == \"--env=NODE_OPTIONS=\")")
	}
	if !(args[27] == "--entrypoint=/bin/sh" && args[28] == image) {
		t.Fatal("assert failed: !(args[27] == \"--entrypoint=/bin/sh\" && args[28] == image)")
	}
	if !(args[29] == "-c" && strings.HasSuffix(args[30], "-- \"$@\"") && args[31] == "replay") {
		t.Fatal("assert failed: !(args[29] == \"-c\" && strings.HasSuffix(args[30], \"-- \\\"$@\\\"\") && args[31] == \"replay\")")
	}
	if !(args[32] == "test one.js" && args[33] == ".acceptance/test.js") {
		t.Fatal("assert failed: !(args[32] == \"test one.js\" && args[33] == \".acceptance/test.js\")")
	}
	request.Timeout = 601
	if rt.TryUnit(replayRequestCheck(request)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(replayRequestCheck(request)).Err == nil")
	}
	request.Timeout = 1
	request.Tests = []string{}
	result := rt.TryUnit(replayRequestCheck(request))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "explicit test files are required") {
		t.Fatal("assert failed: !(ok && failure.Message == \"explicit test files are required\")")
	}
}

func Test_ReplayDockerTest_ReplayChecksCandidateAndAcceptanceFilesOnSeparateTrees(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/project"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/oracle"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/project/visible.js", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/oracle/check.js", ""); err != nil {
		t.Fatal(err)
	}
	if err := replayTestFiles(h, "/project", "/oracle", []string{"visible.js", ".acceptance/check.js"}); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(replayTestFiles(h, "/project", "/oracle", []string{"check.js"})).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(replayTestFiles(h, \"/project\", \"/oracle\", []string{\"check.js\"})).Err == nil")
	}
	if rt.TryUnit(replayTestFiles(h, "/project", "/oracle", []string{".acceptance/-x"})).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(replayTestFiles(h, \"/project\", \"/oracle\", []string{\".acceptance/-x\"})).Err == nil")
	}
	if rt.TryUnit(replayMountCheck("/path,with,comma")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(replayMountCheck(\"/path,with,comma\")).Err == nil")
	}
}

func Test_ReplayDockerTest_ReplayRequiresAMatchingExitedStateWithoutOOMOrRuntimeErrors(t *testing.T) {
	state, err := jsonx.Parse(`{"Status":"exited","ExitCode":1,"Error":"","OOMKilled":false}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := replayDockerState(state, 1, "test failed"); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(replayDockerState(state, 0, "")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(replayDockerState(state, 0, \"\")).Err == nil")
	}
	if rt.TryUnit(replayDockerState(tourPut(state, "OOMKilled", jsonx.Bool(true)), 1, "")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(replayDockerState(tourPut(state, \"OOMKilled\", jsonx.Bool(true)), 1, \"\")).Err == nil")
	}
	if rt.TryUnit(replayDockerState(tourPut(state, "Status", cockpitStr("running")), 1, "")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(replayDockerState(tourPut(state, \"Status\", cockpitStr(\"running\")), 1, \"\")).Err == nil")
	}
	if rt.TryUnit(replayDockerState(tourPut(state, "Error", cockpitStr("unexpected")), 1, "")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(replayDockerState(tourPut(state, \"Error\", cockpitStr(\"unexpected\")), 1, \"\")).Err == nil")
	}
}

func Test_ReplayDockerTest_ReplayAllowsExactlyFourMiBPerPipe(t *testing.T) {
	stream := []byte(nil)
	block := rt.Filled[byte](65536, 120)
	for range 64 {
		if err := replayDockerChunk(&stream, block); err != nil {
			t.Fatal(err)
		}
	}
	if len(stream) != 4194304 {
		t.Fatal("assert failed: len(stream) != 4194304")
	}
	result := rt.TryUnit(replayDockerChunk(&stream, []byte("x")))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "isolated output exceeds replay limit") {
		t.Fatal("assert failed: !(ok && failure.Message == \"isolated output exceeds replay limit\")")
	}
}
