package dmb

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const reviewedConfigEnv = "DMB_REVIEWED_CONFIG_SHA256"
const reviewedCIPath = ".deepmodebot/ci.yml"
const reviewedPolicyPath = ".deepmodebot/policy.xml"
const reviewedConfigMaxBytes = 1 << 20

func reviewedConfigPath(path string) bool {
	return path == reviewedCIPath || path == reviewedPolicyPath
}

func reviewedConfigHash(bytes []byte, expected string) bool {
	digest := sha256.Sum256(bytes)
	return expected == hex.EncodeToString(digest[:])
}

func reviewedConfigFile(h *Host, root, rel, hash string) bool {
	path := nativeJoin(root, rel)
	meta, err := h.Fs.Lstat(path)
	if err != nil || meta.Kind != sys.KindFile || meta.Len > reviewedConfigMaxBytes {
		return false
	}
	raw, err := h.Fs.Read(path)
	return err == nil && len(raw) <= reviewedConfigMaxBytes && reviewedConfigHash(raw, hash)
}

func reviewedConfigMatches(h *Host, root, baseline, approval string) bool {
	pins := strings.Split(approval, ":")
	if len(pins) != 3 || baseline == "" || !reviewedConfigFile(h, root, reviewedCIPath, pins[1]) ||
		!reviewedConfigFile(h, root, reviewedPolicyPath, pins[2]) {
		return false
	}
	cmd := sys.NewCommand("git")
	cmd.Cwd = root
	cmd.Args = []string{"--no-optional-locks", "-c", "core.quotePath=false", "--literal-pathspecs",
		"diff", "--binary", "--full-index", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames",
		"--no-relative", "--src-prefix=a/", "--dst-prefix=b/", "--diff-algorithm=myers", "--no-indent-heuristic",
		"-U0", baseline, "--", reviewedCIPath, reviewedPolicyPath}
	out, err := h.Process.RunBytes(cmd, reviewedConfigMaxBytes)
	return err == nil && !out.Truncated && out.Status == sys.ExitCode(0) && reviewedConfigHash(out.Stdout, pins[0])
}
