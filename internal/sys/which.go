package sys

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Which finds the program that a bare name or a path stands for, and nil when there is none.
func Which(env *Env, files Fs, program string, mode WhichMode) *string {
	if program == "" || hasNUL(program) {
		return nil
	}
	if rt.HostFlavor() == rt.Windows {
		found, err := findWindows(files, program, "", firstSet(env, "PATH", "Path"), firstSet(env, "PATHEXT", "PathExt"), mode)
		if err != nil {
			return nil
		}
		return &found
	}
	return findPosix(files, program, firstSet(env, "PATH"))
}

func firstSet(env *Env, names ...string) string {
	for _, name := range names {
		if v := env.Var(name); v != nil && *v != "" {
			return *v
		}
	}
	return ""
}

func findPosix(files Fs, program, path string) *string {
	if strings.Contains(program, "/") {
		if isExecutable(files, program) {
			return &program
		}
		return nil
	}
	for _, dir := range strings.Split(path, ":") {
		if !strings.HasPrefix(dir, "/") {
			continue
		}
		if found := rt.JoinPathIn(rt.Posix, dir, program); isExecutable(files, found) {
			return &found
		}
	}
	return nil
}

// fileBehind describes the regular file that path names or links to.
func fileBehind(files Fs, path string) (Stat, bool) {
	st, err := files.Stat(path)
	if err == nil && st.Kind == KindSymlink {
		var target string
		if target, err = files.Resolve(path); err == nil {
			st, err = files.Stat(target)
		}
	}
	return st, err == nil && st.Kind == KindFile
}

func isExecutable(files Fs, path string) bool {
	st, ok := fileBehind(files, path)
	return ok && (st.Mode == 0 || st.Mode&0o111 != 0)
}

// findWindows looks program up the way CreateProcess does, but never in the current folder. It fails with
// Invalid for a script or a data stream, which cannot be started directly.
func findWindows(files Fs, program, cwd, path, pathext string, mode WhichMode) (string, error) {
	if program == "" {
		return "", IoError{NotFound, program}
	}
	if hasNUL(program) || rt.NamesStream(program) || mode == BinaryOnly && hasExtension(program, "BAT", "CMD") {
		return "", IoError{Invalid, program}
	}
	extensions := windowsExtensions(pathext, mode)
	rejected := false
	try := func(base string, always bool) (string, bool) {
		found, invalid := windowsWhichCandidate(files, base, extensions, mode, always)
		rejected = rejected || invalid
		return found, found != ""
	}
	if strings.ContainsAny(program, `\/`) || len(program) >= 2 && program[1] == ':' {
		if found, ok := try(underFolder(program, cwd), true); ok {
			return found, nil
		}
	} else {
		for _, dir := range rt.SplitPaths(path) {
			if !rt.FullyQualified(dir) {
				continue
			}
			if found, ok := try(rt.JoinPathIn(rt.Windows, dir, program), false); ok {
				return found, nil
			}
		}
	}
	if rejected {
		return "", IoError{Invalid, program}
	}
	return "", IoError{NotFound, program}
}

func windowsWhichCandidate(files Fs, base string, extensions []string, mode WhichMode, explicit bool) (path string, rejected bool) {
	dot := strings.Contains(base[strings.LastIndexAny(base, `\/`)+1:], ".")
	if dot && windowsWhichFile(files, base, mode) {
		return base, false
	}
	for _, ext := range extensions {
		for _, spelling := range []string{asciiLower(ext), ext} {
			if path := base + spelling; windowsWhichFile(files, path, mode) {
				return path, false
			}
		}
	}
	if mode == BinaryOnly && (explicit || dot) && !startable(base, mode) {
		_, rejected = fileBehind(files, base)
	}
	return "", rejected
}

func windowsWhichFile(files Fs, path string, mode WhichMode) bool {
	if !startable(path, mode) {
		return false
	}
	_, ok := fileBehind(files, path)
	return ok
}

func underFolder(program, cwd string) string {
	if cwd == "" || rt.IsAbsoluteIn(rt.Windows, program) || rt.HasPrefix(program) {
		return program
	}
	return rt.NormalizePathIn(rt.Windows, rt.JoinPathIn(rt.Windows, cwd, program))
}

func windowsExtensions(pathext string, mode WhichMode) []string {
	var out []string
	for _, ext := range strings.Split(pathext, ";") {
		if len(ext) >= 2 && ext[0] == '.' && startable(ext, mode) {
			out = append(out, ext)
		}
	}
	if len(out) > 0 {
		return out
	}
	if mode == AllowScripts {
		return []string{".EXE", ".COM", ".BAT", ".CMD"}
	}
	return []string{".EXE", ".COM"}
}

func startable(path string, mode WhichMode) bool {
	return !rt.NamesStream(path) && (mode == AllowScripts || hasExtension(path, "EXE", "COM"))
}

// hasExtension ignores the dots and spaces at the end of a name, as Windows does.
func hasExtension(path string, names ...string) bool {
	path = strings.TrimRight(path, ". ")
	if len(path) < 4 || path[len(path)-4] != '.' {
		return false
	}
	for _, name := range names {
		if strings.EqualFold(path[len(path)-3:], name) {
			return true
		}
	}
	return false
}

func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}
