package dmb

import (
	"encoding/hex"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const replayBootstrap string = "cp -R /base/. /work/ || exit 125; exec node --test --test-reporter=tap -- \"$@\""

type ReplayRequest struct {
	Project string                 `json:"project,required"`
	Oracle  string                 `json:"oracle,required"`
	Image   string                 `json:"image,required"`
	Timeout int                    `json:"timeout,required"`
	Tests   []string               `json:"tests,required"`
	Specs   rt.Map[string, string] `json:"specs"`
}

func replayDockerArgs(project string, oracle, name string, request ReplayRequest) []string {
	label := hex.EncodeToString(rt.SHA256([]byte(jsonx.Encode(project))))
	args := []string{"create", "--name", name, "--label", "dmb.replay.project=" + label, "--pull=never", "--network=none", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--user=65534:65534", "--pids-limit=64", "--memory=512m", "--memory-swap=512m", "--cpus=1", "--log-driver=none", "--ulimit=nofile=256:256", "--ulimit=core=0", "--tmpfs=/work:rw,nosuid,nodev,size=128m,mode=1777", "--tmpfs=/tmp:rw,noexec,nosuid,nodev,size=32m,mode=1777", "--mount", "type=bind,source=" + project + ",target=/base,readonly", "--mount", "type=bind,source=" + oracle + ",target=/work/.acceptance,readonly", "--workdir=/work", "--env=HOME=/tmp", "--env=NODE_OPTIONS=", "--entrypoint=/bin/sh", request.Image, "-c", replayBootstrap, "replay"}
	for _, testFile := range request.Tests {
		args = append(args, testFile)
	}
	return args
}

func replayDescribe(h *Host, image string, tests []string) (jsonx.Value, error) {
	binaryValue, err := h.Process.SelfPath()
	if err != nil {
		failure := err.(sys.IoError)
		return jsonx.Value{}, UsageError{Message: gateMapError(failure.Kind)}
	}
	digest, err := installExecutableFingerprint(h, binaryValue)
	if err != nil {
		return jsonx.Value{}, err
	}
	request := ReplayRequest{Project: "<candidate>", Oracle: "<oracle>", Image: image, Tests: slices.Clone(tests), Timeout: 1}
	args := replayDockerArgs(request.Project, request.Oracle, "<fresh>", request)
	v, err := jsonx.Parse(jsonx.Encode(args))
	if err != nil {
		v = jsonx.Value{}
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "create", B: v}, rt.Tuple2[string, jsonx.Value]{A: "start", B: tourRows([]jsonx.Value{cockpitStr("start"), cockpitStr("--attach"), cockpitStr("<id>")})}, rt.Tuple2[string, jsonx.Value]{A: "binary_sha256", B: cockpitStr(digest)}}), nil
}

func replayRequestCheck(request ReplayRequest) error {
	if !outcomeImageID(request.Image) || request.Timeout < 1 || request.Timeout > 600 {
		return UsageError{Message: "a full local image ID and timeout between 1 and 600 are required"}
	}
	if len(request.Tests) == 0 {
		return UsageError{Message: "explicit test files are required"}
	}
	return nil
}

func replayContainer(h *Host, root string, args []string) (jsonx.Value, error) {
	packet, err := controlPacket(h)
	if err != nil {
		return jsonx.Value{}, err
	}
	request, err := jsonx.Decode[ReplayRequest](packet.Encode())
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "invalid replay request"}
	}
	if err := replayRequestCheck(request); err != nil {
		return jsonx.Value{}, err
	}
	if len(args) == 1 && args[0] == "--describe" {
		v, err := replayDescribe(h, request.Image, request.Tests)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}
	if len(args) == 0 {
		v2, err := replayExecute(h, root, request)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v2, nil
	}
	return jsonx.Value{}, UsageError{Message: "expected optional --describe and a replay request on stdin"}
}

func replayMountCheck(path string) error {
	if strings.Contains(path, ",") || strings.Contains(path, "\"") || strings.Contains(path, "\r") || strings.Contains(path, "\n") {
		return UsageError{Message: "invalid mount directory"}
	}
	return nil
}

func replayTestFiles(h *Host, project, oracle string, tests []string) error {
	for _, path := range tests {
		hidden := strings.HasPrefix(path, ".acceptance/")
		var name string
		if hidden {
			name = path[12:]
		} else {
			name = path
		}
		var dir string
		if hidden {
			dir = oracle
		} else {
			dir = project
		}
		ok := strings.HasPrefix(name, "-")
		if !ok {
			v, err := workflowInside(h, dir, name)
			if err != nil {
				return err
			}
			ok = !fileExists(h, v)
		}
		if ok {
			return UsageError{Message: "invalid replay test file: " + name}
		}
	}
	return nil
}

func replayExecute(h *Host, root string, request ReplayRequest) (jsonx.Value, error) {
	if err := replayRequestCheck(request); err != nil {
		return jsonx.Value{}, err
	}
	project, err := replayStagedDirectory(h, root, request.Project)
	if err != nil {
		return jsonx.Value{}, err
	}
	oracle, err := workflowInside(h, root, request.Oracle)
	if err != nil {
		return jsonx.Value{}, err
	}
	ok := !wsIsDir(h, project) || !wsIsDir(h, oracle)
	if !ok {
		v, _ := h.Fs.Exists(nativeJoin(project, ".acceptance"))
		ok = v
	}
	if ok {
		return jsonx.Value{}, UsageError{Message: "invalid replay input directories"}
	}
	if err := replayValidateMountTree(h, project, true); err != nil {
		return jsonx.Value{}, err
	}
	if err := replayValidateMountTree(h, oracle, false); err != nil {
		return jsonx.Value{}, err
	}
	if err := replayRestoreSpecs(h, project, request.Specs); err != nil {
		return jsonx.Value{}, err
	}
	if err := replayTestFiles(h, project, oracle, request.Tests); err != nil {
		return jsonx.Value{}, err
	}
	if err := replayMountCheck(project); err != nil {
		return jsonx.Value{}, err
	}
	if err := replayMountCheck(oracle); err != nil {
		return jsonx.Value{}, err
	}
	bytesValue, err := h.Random.Bytes(16)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "cannot generate isolated replay name"}
	}
	bytesValue[6] = bytesValue[6]&15 | 64
	bytesValue[8] = bytesValue[8]&63 | 128
	name := "dmb-replay-" + hex.EncodeToString(bytesValue)
	args := replayDockerArgs(project, oracle, name, request)
	v2, err := replayDockerRun(h, root, name, args, request.Timeout)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}
