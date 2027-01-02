package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func outcomeWriteRuntimeConfig(h *Host, directory, model string) error {
	dest, err := workflowInside(h, directory, "runtime.yml")
	if err != nil {
		return err
	}
	if !wsIsDir(h, directory) {
		return UsageError{Message: "missing run directory: " + directory}
	}
	quoted := rt.Replace(cqJSONAscii(model), "\x7f", "\\u007f")
	var config strings.Builder
	config.WriteString(`retry:
  modelFallback: false
  fallbackChains: {}
prewalk:
  enabled: false
task:
  perCallModel: false
  agentModelOverrides:
`)
	for _, agent := range []string{"task", "scout", "reviewer", "security-reviewer", "sonic"} {
		config.WriteString("    " + agent + ": " + quoted + "\n")
	}
	if err := boardReplace(h, dest, workflowLocalText(config.String()), 384); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: dest + ": " + gateMapError(failure.Kind)}
	}
	return nil
}

func outcomeRuntimeConfig(h *Host, root string, args []string) (string, error) {
	if len(args) != 1 {
		return "", UsageError{Message: "expected RUN_DIRECTORY and a JSON model string on stdin"}
	}
	directory, err := workflowInside(h, root, args[0])
	if err != nil {
		return "", err
	}
	packet, err := controlPacket(h)
	if err != nil {
		failure := err.(UsageError)
		return "", UsageError{Message: "invalid model string: " + failure.Message}
	}
	found := packet.AsString()
	if found == nil {
		return "", UsageError{Message: "invalid model string: expected a string"}
	}
	model := *found
	if err := outcomeWriteRuntimeConfig(h, directory, model); err != nil {
		return "", err
	}
	return "", nil
}

func outcomeImageID(image string) bool {
	return strings.HasPrefix(image, "sha256:") && e2eHex64(image[7:])
}

func outcomeImageIdentity(image, raw string) (string, error) {
	info, err := jsonx.Parse(raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return "", UsageError{Message: guardJSONError(raw, bad)}
	}
	identity := boardDisplay(info, "Id", "")
	if !outcomeImageID(identity) || boardDisplay(info, "Os", "") != "linux" {
		return "", UsageError{Message: "a local Linux image with a full sha256 ID is required"}
	}
	if outcomeImageID(image) && identity != image {
		return "", UsageError{Message: "image identity mismatch"}
	}
	return identity + "\n", nil
}

func outcomeLocalImage(h *Host, root string, args []string) (string, error) {
	if len(args) != 1 {
		return "", UsageError{Message: "expected IMAGE"}
	}
	cmd := sys.NewCommand("docker")
	cmd.Cwd = root
	cmd.Args = []string{"image", "inspect", "--format", "{{json .}}", "--", args[0]}
	options := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: "Docker image inspection: " + gateMapError(failure.Kind)}
	}
	out, errValue, err := boardPipes(h, child, h.Clock.Now()+30000000000, false)
	if err != nil {
		failure := err.(sys.IoError)
		child.Abort()
		if failure.Kind == sys.TimedOut {
			return "", UsageError{Message: "Docker image inspection timed out"}
		}
		return "", UsageError{Message: "Docker image inspection: " + gateMapError(failure.Kind)}
	}
	status, err := child.CloseExit()
	if err != nil {
		return "", UsageError{Message: "Docker image inspection failed"}
	}
	if status.Exited() && status.Number == 0 {
		v, err := outcomeImageIdentity(args[0], out)
		if err != nil {
			return "", err
		}
		return v, nil
	}
	return "", UsageError{Message: "Docker image inspection: " + rt.Trim(errValue)}
}
