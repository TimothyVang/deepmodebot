package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Provider metadata contains login endpoints. Resolve it relative to the running
// distribution or an explicit installation, never the caller's working directory.
func assetsMatch(h *Host, dir string) bool {
	if !rt.IsAbsolute(dir) || !installPackageValid(h, dir) {
		return false
	}
	raw, err := h.Fs.ReadText(nativeJoin(dir, "package.json"))
	if err != nil {
		return false
	}
	pkg, err := jsonx.Parse(raw)
	if err != nil {
		return false
	}
	return boardDisplay(pkg, "name", "") == "deepmodebot" && boardDisplay(pkg, "version", "") == dmbVersion
}

func assetsRoot(h *Host) *string {
	path, _ := studioExecutable(h)
	for !(path == "") {
		dir, err := rt.ParentPathIn(rt.HostFlavor(), path)
		if err != nil {
			break
		}
		if dir == path {
			break
		}
		if assetsMatch(h, dir) {
			return new(dir)
		}
		path = dir
	}
	for _, name := range []string{"DMB_PACKAGE_ROOT", "DMB_DEEPMODE_ROOT", "DEEPMODE_REPO_ROOT"} {
		found := h.Env.Var(name)
		if found == nil {
			continue
		}
		dir := *found
		if assetsMatch(h, dir) {
			return new(wsReal(h, dir))
		}
	}
	found := installReadState(h).PkgRoot
	if found == nil {
		return nil
	}
	dir := *found
	if assetsMatch(h, dir) {
		return new(wsReal(h, dir))
	}
	return nil
}

func packageAsset(h *Host, rel string) (string, error) {
	found := assetsRoot(h)
	if found == nil {
		return "", DbError{Message: "cannot locate Deepmode package for " + rel}
	}
	root := *found
	v, err := h.Fs.ReadText(nativeJoin(root, rel))
	if err != nil {
		return "", DbError{Message: "cannot locate package asset " + rel}
	}
	return v, nil
}
