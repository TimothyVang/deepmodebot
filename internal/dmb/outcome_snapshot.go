package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type OutcomeSkills struct {
	Commit  string
	Prefix  string
	Archive []byte
	Command string
}

func workflowGit(h *Host, root string, args []string) ([]byte, error) {
	op, ok := rt.At(args, 0)
	if !ok {
		return nil, UsageError{Message: "expected a git operation"}
	}
	cmd := sys.NewCommand(rt.Or(doctorTool(h, "git"), "git"))
	cmd.Cwd = root
	cmd.Args = slices.Clone(args)
	out, err := f2pCapture(h, cmd)
	if err != nil {
		failure := err.(sys.IoError)
		return nil, UsageError{Message: "git " + op + ": " + gateMapError(failure.Kind)}
	}
	if out.Status != sys.ExitCode(0) {
		detail := rt.Trim(rt.Lossy(out.Stderr))
		return nil, UsageError{Message: "git " + op + ": " + detail}
	}
	var bytesValue []byte
	for _, byteValue := range out.Stdout {
		bytesValue = append(bytesValue, byteValue)
	}
	return bytesValue, nil
}

func outcomeGitText(bytesValue []byte) (string, error) {
	text, err := rt.Text(bytesValue)
	if err != nil {
		return "", UsageError{Message: promptUTF8Error(bytesValue)}
	}
	return rt.Replace(rt.Replace(text, "\r\n", "\n"), "\r", "\n"), nil
}

func outcomeSnapshotBrand(brand jsonx.Value) (string, string, error) {
	plugin := rt.Or(hookString(brand, "slug"), "")
	command := rt.Or(hookString(brand, "commandName"), "")
	if !outcomeSlug(plugin) || !outcomeSlug(command) {
		return "", "", UsageError{Message: "snapshot brand must name a safe plugin and command"}
	}
	return plugin, command, nil
}

func outcomeCommandBody(body string) string {
	if strings.HasPrefix(body, "---\n") {
		v, v2 := rt.Find(body[4:], "\n---\n")
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			return outcomeTrim(body[result.Value+9:])
		}
	}
	return outcomeTrim(body)
}

func outcomeSnapshot(h *Host, root, reference string, tar bool) (OutcomeSkills, error) {
	revision, err := workflowGit(h, root, []string{"rev-parse", "--verify", "--end-of-options", reference + "^{commit}"})
	if err != nil {
		return OutcomeSkills{}, err
	}
	v, err := outcomeGitText(revision)
	if err != nil {
		return OutcomeSkills{}, err
	}
	commit := rt.Trim(v)
	v2, err := workflowGit(h, root, []string{"show", commit + ":brand/brand.json"})
	if err != nil {
		return OutcomeSkills{}, err
	}
	text, err := outcomeGitText(v2)
	if err != nil {
		return OutcomeSkills{}, err
	}
	brand, err := jsonx.Parse(text)
	if err != nil {
		bad := err.(jsonx.Bad)
		return OutcomeSkills{}, UsageError{Message: guardJSONError(text, bad)}
	}
	plugin, name, err := outcomeSnapshotBrand(brand)
	if err != nil {
		return OutcomeSkills{}, err
	}
	path := commit + ":plugins/" + plugin + "/skills"
	var archive []byte
	if tar {
		v3, err := workflowGit(h, root, []string{"archive", "--mtime=2000-01-01T00:00:00Z", path})
		if err != nil {
			return OutcomeSkills{}, err
		}
		archive = v3
	} else {
		v3, err := workflowGit(h, root, []string{"archive", "--format=zip", "-0", path})
		if err != nil {
			return OutcomeSkills{}, err
		}
		archive = v3
	}
	v4, err := workflowGit(h, root, []string{"show", commit + ":plugins/" + plugin + "/commands/" + name + ".md"})
	if err != nil {
		return OutcomeSkills{}, err
	}
	body, err := outcomeGitText(v4)
	if err != nil {
		return OutcomeSkills{}, err
	}
	return OutcomeSkills{Commit: commit, Prefix: "", Archive: archive, Command: outcomeCommandBody(body)}, nil
}

func impactSkillSnapshot(h *Host, root string, args []string) (jsonx.Value, error) {
	if len(args) != 1 {
		return jsonx.Value{}, UsageError{Message: "expected a skill snapshot REF"}
	}
	snapshotValue, err := outcomeSnapshot(h, root, args[0], true)
	if err != nil {
		return jsonx.Value{}, err
	}
	archive := rt.Base64Encode(snapshotValue.Archive, rt.Base64Standard)
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "ref", B: cockpitStr(snapshotValue.Commit)}, rt.Tuple2[string, jsonx.Value]{A: "archive", B: cockpitStr(archive)}, rt.Tuple2[string, jsonx.Value]{A: "body", B: cockpitStr(snapshotValue.Command)}}), nil
}
