package dmb

import (
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const chartTlcTool string = "http:tla2tools[url=https://github.com/tlaplus/tlaplus/releases/download/v1.7.4/tla2tools.jar,checksum=sha256:936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88]@1.7.4"

const chartJavaTool string = "java@temurin-25"

// The temporary run directory is also the ceiling for mise's config search.
func chartMiseCommand(h *Host, exe, dir string) sys.Command {
	cmd := sys.NewCommand(exe)
	cmd.Cwd = dir
	env := []string{"MISE_CEILING_PATHS=" + dir}
	for _, pair := range h.Env.Entries() {
		key, err := rt.Text(pair.Key)
		if err != nil {
			continue
		}
		if childKey(key) == childKey("MISE_CEILING_PATHS") {
			continue
		}
		value, err := rt.Text(pair.Value)
		if err != nil {
			continue
		}
		env = append(env, key+"="+value)
	}
	cmd.Env = new(env)
	return cmd
}

func chartMise(h *Host, cmd *sys.Command, args []string) (bool, string) {
	cmd.Args = slices.Clone(args)
	out, err := h.Process.Run(*cmd)
	if err != nil {
		switch failure := err.(type) {
		case sys.Nonzero:
			return false, rt.Trim(failure.Output.Stderr)
		case sys.IoError:
			return false, gateMapError(failure.Kind)
		default:
			panic("unreachable")
		}
	}
	return true, rt.Trim(out.Stdout)
}

func chartMisePaths(h *Host, cmd *sys.Command) *rt.Tuple2[string, string] {
	hasTlc, location := chartMise(h, cmd, []string{"where", chartTlcTool})
	hasJava, java := chartMise(h, cmd, []string{"which", "java", "--tool", chartJavaTool})
	if !hasTlc || !hasJava {
		return nil
	}
	return new(rt.Tuple2[string, string]{A: nativeJoin(location, "tla2tools.jar"), B: java})
}

func chartMissingTlc(detail string) UsageError {
	return UsageError{Message: "Cannot find TLC: mise install failed: " + detail + "\nOr set TLA2TOOLS to the path of tla2tools.jar, and JAVA to a java binary (Java 11 or later)."}
}

func chartToolchain(h *Host, dir, folder string) (ChartJava, error) {
	java := rt.Or(h.Env.Var("JAVA"), "")
	jar := rt.Or(h.Env.Var("TLA2TOOLS"), "")
	if jar == "" {
		var v sys.WhichMode
		if sys.Target() == sys.Windows {
			v = sys.BinaryOnly
		} else {
			v = sys.AllowScripts
		}
		found := sys.Which(h.Env, h.Fs, "mise", v)
		if found == nil {
			return ChartJava{}, chartMissingTlc("mise not found on PATH")
		}
		exe := *found
		cmd := chartMiseCommand(h, exe, dir)
		found3 := chartMisePaths(h, &cmd)
		if found3 == nil {
			var v2 rt.Tuple2[string, string]
			{
				ok, detail := chartMise(h, &cmd, []string{"install", chartJavaTool, chartTlcTool})
				if !ok {
					return ChartJava{}, chartMissingTlc(detail)
				}
				found2 := chartMisePaths(h, &cmd)
				if found2 == nil {
					return ChartJava{}, chartMissingTlc("tools unavailable after install")
				}
				v2 = *found2
			}
			found3 = new(v2)
		}
		foundJar, foundJava := (*found3).A, (*found3).B
		jar = foundJar
		if java == "" {
			java = foundJava
		}
	} else {
		jar = wsAbsolute(h, jar)
		if java == "" {
			java = "java"
		}
	}
	return ChartJava{Java: java, Jar: jar, Dir: dir, Folder: folder}, nil
}
