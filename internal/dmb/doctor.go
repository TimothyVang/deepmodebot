package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func localRepoRoot(h *Host, root string) (string, error) {
	if !(root == "") {
		v, err := realPath(h, root)
		if err != nil {
			return "", err
		}
		return v, nil
	}
	roots, err := projectRoots(h, ".")
	if err != nil {
		return "", err
	}
	return roots[0], nil
}

func doctorTool(h *Host, name string) *string {
	if sys.ExeSuffix == ".exe" {
		for _, entry := range rt.Split(rt.Or(h.Env.Var("PATH"), ""), ";") {
			dir := rt.Replace(entry, "\"", "")
			if dir == "" {
				continue
			}
			for _, suffix := range []string{".exe", ".cmd", ".bat", ".com", ""} {
				path := nativeJoin(dir, name+suffix)
				target, err := h.Fs.Resolve(path)
				if err != nil {
					continue
				}
				info, err := h.Fs.Stat(target)
				if err != nil {
					continue
				}
				if info.Kind == sys.KindFile {
					return new(path)
				}
			}
		}
	} else {
		found := sys.Which(h.Env, h.Fs, name, sys.AllowScripts)
		if !(found == nil) {
			return found
		}
	}
	if name == "dmb" {
		found2 := h.Env.Program()
		if found2 == nil {
			return nil
		}
		bytesValue := *found2
		path := rt.Lossy(bytesValue)
		parts := rt.Split(rt.Replace(path, "\\", "/"), "/")
		base := rt.AsciiLower(parts[len(parts)-1])
		if base == "dmb"+sys.ExeSuffix || base == "deepmodebot"+sys.ExeSuffix {
			v, err := h.Fs.Resolve(path)
			if err != nil {
				v = path
			}
			return new(v)
		}
	}
	return nil
}

type DoctorReport struct {
	Auth            string                  `json:"auth"`
	Engine          string                  `json:"engine,required"`
	MissingRequired []string                `json:"missing_required,required"`
	Ready           bool                    `json:"ready,required"`
	Root            string                  `json:"root,required"`
	Tools           rt.Map[string, *string] `json:"tools,required"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *DoctorReport) SetDefaults() {
	v.Auth = "checked by the model runner before any model call"
}

func bloodPackageDirs(h *Host, root string) []string {
	var dirs []string
	if fileExists(h, nativeJoin(root, "package.blood")) {
		dirs = append(dirs, "")
	}
	if fileExists(h, nativeJoin(root, "native/blood/package.blood")) {
		dirs = append(dirs, "native/blood")
	}
	return dirs
}

func doctorNodeProject(h *Host, root string) bool {
	if fileExists(h, nativeJoin(root, "package.json")) || fileExists(h, nativeJoin(root, "tsconfig.json")) {
		return true
	}
	for _, dir := range []string{root, nativeJoin(root, "test"), nativeJoin(root, "tests")} {
		for _, name := range ompEntries(h, dir) {
			for _, suffix := range []string{".js", ".mjs", ".cjs", ".ts", ".mts", ".cts", ".jsx", ".tsx"} {
				if strings.HasSuffix(name, suffix) && fileExists(h, nativeJoin(dir, name)) {
					return true
				}
			}
		}
	}
	return false
}

func doctorRequired(h *Host, root string) []string {
	tools := []string{"dmb", "git"}
	packages := bloodPackageDirs(h, root)
	if len(packages) == 0 || doctorNodeProject(h, root) || slices.Contains(packages, "native/blood") && doctorNodeProject(h, nativeJoin(root, "native/blood")) {
		tools = append(tools, "node")
	}
	if !(len(packages) == 0) {
		tools = append(tools, "blood")
	}
	if fileExists(h, nativeJoin(root, "Cargo.toml")) {
		tools = append(tools, "cargo")
	}
	return tools
}

func doctorProjectTool(h *Host, root, name string) *string {
	found := doctorTool(h, name)
	if found != nil || name != "blood" || sys.Target() != sys.Windows {
		return found
	}
	compiler := nativeJoin(root, ".scratch/bin/blood.exe")
	if fileExists(h, nativeJoin(root, "blood.cmd")) && fileExists(h, compiler) {
		return new(compiler)
	}
	return nil
}

func doctorCLI(h *Host, args []string) (byte, error) {
	root, _ := rt.At(args, 1)
	if !(len(args) == 0) && (len(args) != 2 || args[0] != "--root" || root == "" || strings.HasPrefix(root, "-")) {
		h.Stdio.Eprintln("verify-control doctor: expected [--root DIR]")
		return 2, nil
	}
	var tools rt.Map[string, *string]
	var missing []string
	project, err := localRepoRoot(h, root)
	if err != nil {
		return 0, err
	}
	for _, name := range []string{"blood", "cargo", "dmb", "gh", "git", "node", "omp"} {
		path := doctorProjectTool(h, project, name)
		tools.Insert(name, path)
	}
	for _, required := range doctorRequired(h, project) {
		v, _ := tools.Get(required)
		if v == nil {
			missing = append(missing, required)
		}
	}
	ready := len(missing) == 0
	data := DoctorReport{
		Engine:          "dmb-tools " + dmbVersion,
		Root:            project,
		MissingRequired: missing,
		Ready:           ready,
		Tools:           tools,
		Auth:            "checked by the model runner before any model call",
	}
	report := jsonx.Encode(data)
	output, err := jsonx.Pretty(report)
	if err != nil {
		output = report
	}
	if err := h.Stdio.Write([]byte(output + "\n")); err != nil {
		return 0, err
	}
	if ready {
		return 0, nil
	}
	return 1, nil
}
