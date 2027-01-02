package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Packages whose source is in the workspace. All others come from a registry and never change.
func warmOwnPackages(lock string) []string {
	var own []string
	packages := rt.Split(lock, "[[package]]")
	end := len(packages)
	for i := 1; i < end; i++ {
		if strings.Contains(packages[i], "\nsource = ") {
			continue
		}
		named := rt.Split(packages[i], "name = \"")
		if len(named) > 1 {
			own = append(own, rt.Split(named[1], "\"")[0])
		}
	}
	return own
}

func warmFolders(h *Host, dir string) ([]string, error) {
	var found []string
	v, err := h.Fs.List(dir)
	if err != nil {
		return nil, err
	}
	for _, entry := range v {
		path := dir + "/" + entry.Name
		if jobsFolder(h, path) {
			found = append(found, path)
		}
	}
	return found, nil
}

// When Cargo last finished a program or library here, if it stores each package in its own folder.
func warmLastBuild(h *Host, target string) *int64 {
	packages, err := warmFolders(h, target+"/debug/build")
	if err != nil {
		return nil
	}
	v, ok := rt.At(packages, 0)
	if !ok {
		return nil
	}
	units, err := warmFolders(h, v)
	if err != nil {
		return nil
	}
	v2, ok2 := rt.At(units, 0)
	if !ok2 {
		return nil
	}
	if !jobsFolder(h, v2+"/fingerprint") {
		return nil
	}
	var newest *int64
	v3, err := h.Fs.List(target + "/debug")
	if err != nil {
		return nil
	}
	for _, entry := range v3 {
		info, err := h.Fs.Stat(target + "/debug/" + entry.Name)
		if err != nil {
			continue
		}
		if info.Kind == sys.KindFile && info.Modified.Ns > rt.Or(newest, -1) {
			newest = new(info.Modified.Ns)
		}
	}
	return newest
}

func warmLetGo(h *Host, held []int32) {
	for _, raw := range held {
		_ = h.Fs.Close(sys.FileNumber(raw))
	}
}

// Builds that contain the folder they were made in, or that a build script made.
func warmTied(h *Host, unit string) bool {
	open := []string{unit}
	for !(len(open) == 0) {
		dir, ok := rt.Pop(&open)
		if !ok {
			break
		}
		v, err := h.Fs.List(dir)
		if err != nil {
			continue
		}
		for _, entry := range v {
			path := dir + "/" + entry.Name
			if jobsFolder(h, path) {
				if entry.Name == "run" {
					return true
				}
				open = append(open, path)
			} else if strings.HasSuffix(entry.Name, ".d") {
				text, err := h.Fs.ReadText(path)
				if err != nil {
					return true
				}
				if strings.Contains(text, "env-dep:CARGO_MANIFEST_DIR") || strings.Contains(text, "env-dep:OUT_DIR") {
					return true
				}
			}
		}
	}
	return false
}

func warmCarry(h *Host, source, target string, shared bool) error {
	if err := h.Fs.MakeDirAll(target); err != nil {
		return err
	}
	v, err := h.Fs.List(source)
	if err != nil {
		return err
	}
	for _, entry := range v {
		old := source + "/" + entry.Name
		newValue := target + "/" + entry.Name
		if jobsFolder(h, old) {
			if err := warmCarry(h, old, newValue, shared); err != nil {
				return err
			}
			continue
		}
		if shared && rt.TryUnit(h.Fs.Link(old, newValue)).Err == nil {
			continue
		}
		if _, err := h.Fs.CopyFileWith(old, newValue, sys.CopyOptions{}); err != nil {
			return err
		}
		v3 := sys.FileTime{}
		v2, err := h.Fs.Stat(old)
		if err != nil {
			return err
		}
		if err := h.Fs.SetTimes(newValue, v3, sys.TimeAt(v2.Modified)); err != nil {
			return err
		}
	}
	return nil
}

func warmFailed(results []string) error {
	for _, message := range results {
		if !(message == "") {
			return DbError{Message: message}
		}
	}
	return nil
}

// Registry packages are linked because nothing writes to them again; the workspace's own are copied.
func warmCarryBuilds(h *Host, source, target string, own []string) error {
	var units []rt.Tuple2[string, bool]
	packages, err := warmFolders(h, source+"/debug/build")
	if err != nil {
		failure := err.(sys.IoError)
		return DbError{Message: source + ": " + gateMapError(failure.Kind)}
	}
	for _, packageValue := range packages {
		shared := !ciIn(own, rt.Split(packageValue, "/")[len(rt.Split(packageValue, "/"))-1])
		found, err := warmFolders(h, packageValue)
		if err != nil {
			failure := err.(sys.IoError)
			return DbError{Message: packageValue + ": " + gateMapError(failure.Kind)}
		}
		for _, unit := range found {
			units = append(units, rt.Tuple2[string, bool]{A: unit, B: shared})
		}
	}
	if err := warmFailed(rt.ForN(h.Tasks, len(units), 8, func(i int) string {
		pair := units[i]
		unit, shared := pair.A, pair.B
		if !shared && warmTied(h, unit) {
			return ""
		}
		subject := rt.TryUnit(warmCarry(h, unit, target+unit[len(source):len(unit)], shared))
		if subject.Err == nil {
			return ""
		}
		errValue := subject.Err.(sys.IoError)
		return unit + ": " + gateMapError(errValue.Kind)
	})); err != nil {
		return err
	}
	return nil
}

// Cargo trusts a build while no source is newer than it, so identical sources take over their timestamps.
func warmTakeTime(h *Host, old, newValue string) string {
	before, err := h.Fs.Stat(old)
	if err != nil {
		return ""
	}
	after, err := h.Fs.Stat(newValue)
	if err != nil {
		return ""
	}
	if before.Kind != sys.KindFile || after.Kind != sys.KindFile || before.Len != after.Len {
		return ""
	}
	a, err := h.Fs.Read(old)
	if err != nil {
		return ""
	}
	b, err := h.Fs.Read(newValue)
	if err != nil {
		return ""
	}
	if !rt.Equal(a, b) {
		return ""
	}
	subject := rt.TryUnit(h.Fs.SetTimes(newValue, sys.FileTime{}, sys.TimeAt(before.Modified)))
	if subject.Err == nil {
		return ""
	}
	errValue := subject.Err.(sys.IoError)
	return newValue + ": " + gateMapError(errValue.Kind)
}

func warmTakeTimes(h *Host, old, newValue string) error {
	found := jobsGit(h, newValue, []string{"ls-files", "-z"})
	if found == nil {
		return DbError{Message: "cannot list the files of the new worktree"}
	}
	listed := *found
	var files []string
	for _, file := range rt.Split(listed, "\x00") {
		if !(file == "") {
			files = append(files, file)
		}
	}
	if err := warmFailed(rt.ForN(h.Tasks, len(files), 8, func(i int) string { return warmTakeTime(h, old+"/"+files[i], newValue+"/"+files[i]) })); err != nil {
		return err
	}
	return nil
}

// The newest finished build among `others`, held so that Cargo cannot change it while it is read.
func warmSource(h *Host, others []string, workspace string) *rt.Tuple2[string, []int32] {
	left := slices.Clone(others)
	for !(len(left) == 0) {
		var best *rt.Tuple2[int64, int]
		for i := range len(left) {
			found := warmLastBuild(h, left[i]+workspace+"/target")
			if found == nil {
				continue
			}
			at := *found
			if best != nil {
				top := *best
				if top.A >= at {
					continue
				}
			}
			best = new(rt.Tuple2[int64, int]{A: at, B: i})
		}
		if best == nil {
			return nil
		}
		top := *best
		if found := warmHold(h, left[top.B]+workspace+"/target"); found != nil {
			return new(rt.Tuple2[string, []int32]{A: left[top.B], B: *found})
		}
		if _, ok := rt.RemoveAt(&left, top.B); !ok {
			return nil
		}
	}
	return nil
}

// Gives every Cargo workspace of a new worktree the newest builds of the repository's other
// worktrees. Leaves a workspace cold when there are none.
func jobsWarm(h *Host, newValue string) error {
	locks := rt.Or(jobsGit(h, newValue, []string{"ls-files", "-z", "--", "Cargo.lock", "**/Cargo.lock"}), "")
	if locks == "" {
		return nil
	}
	here, err := h.Fs.Resolve(newValue)
	if err != nil {
		here = newValue
	}
	var others []string
	for _, line := range rt.Lines(rt.Or(jobsGit(h, newValue, []string{"worktree", "list", "--porcelain"}), "")) {
		other, ok := strings.CutPrefix(line, "worktree ")
		if !ok {
			continue
		}
		v, err := h.Fs.Resolve(other)
		if err != nil {
			v = other
		}
		if v != here {
			others = append(others, other)
		}
	}
	for _, lock := range rt.Split(locks, "\x00") {
		err := func() (err error) {
			if lock == "" {
				return nil
			}
			var workspace string
			if lock == "Cargo.lock" {
				workspace = ""
			} else {
				workspace = "/" + lock[:len(lock)-11]
			}
			target := newValue + workspace + "/target"
			v, err := h.Fs.Exists(target)
			if err != nil {
				v = true
			}
			if v {
				return nil
			}
			found := warmSource(h, others, workspace)
			if found == nil {
				return nil
			}
			defer func() {
				warmLetGo(h, found.B)
			}()
			packages, err := h.Fs.ReadText(newValue + "/" + lock)
			if err != nil {
				return DbError{Message: newValue + "/" + lock + " cannot be read"}
			}
			done := rt.TryUnit(func() error {
				if err := warmCarryBuilds(h, found.A+workspace+"/target", target, warmOwnPackages(packages)); err != nil {
					return err
				}
				if err := warmTakeTimes(h, found.A, newValue); err != nil {
					return err
				}
				return nil
			}())
			if done.Err != nil {
				errValue := done.Err.(DbError)
				_ = h.Fs.RemoveTree(target)
				return DbError{Message: errValue.Message}
			}
			return nil
		}()
		if err != nil {
			return err
		}
	}
	return nil
}

// Keeps Cargo from changing the finished builds while they are read. `None` when it is building now.
func warmHold(h *Host, target string) *[]int32 {
	var held []int32
	v, err := h.Fs.List(target + "/debug")
	if err != nil {
		return nil
	}
	for _, entry := range v {
		if !strings.HasPrefix(entry.Name, ".cargo-") {
			continue
		}
		fd, err := h.Fs.Open(target+"/debug/"+entry.Name, sys.OpenRead)
		if err != nil {
			warmLetGo(h, held)
			return nil
		}
		locked := rt.TryUnit(h.Fs.Lock(fd, sys.TryLockShared)).Err == nil
		held = append(held, fd.Number())
		if !locked {
			warmLetGo(h, held)
			return nil
		}
	}
	return new(held)
}
