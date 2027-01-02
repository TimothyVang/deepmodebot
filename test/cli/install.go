package main

import (
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const installVersion string = "1.2.3-local"

const installReadme string = "Offline plugin\n"

const installSkill string = "# Local test\n"

type InstallCase struct {
	Local   GitFixture
	Exe     string
	Root    string
	Bin     string
	State   string
	Engine  string
	Hash    string
	Records []Ran
}

func installRuntime() string {
	readme := hex.EncodeToString(rt.SHA256([]byte(installReadme)))
	skill := hex.EncodeToString(rt.SHA256([]byte(installSkill)))
	manifest := `[["README.md","` + readme + `"],["skills/local/SKILL.md","` + skill + "\"]]"
	return hex.EncodeToString(rt.SHA256([]byte(manifest)))
}

func installCall(h *Host, c *InstallCase, args []string, status byte) (Ran, error) {
	result, err := inputRun(h, c.Local, c.Exe, args, "n\n", 60000000000)
	if err != nil {
		return Ran{}, err
	}
	if err := require(result.Status == status, "install "+jsonx.Encode(args)+" expected "+strconv.Itoa(int(status))+" got "+strconv.Itoa(int(result.Status))+": "+result.Out+" "+result.Err); err != nil {
		return Ran{}, err
	}
	if rt.Equal(args, []string{"doctor"}) {
		header := "deepmodebot " + installVersion + " (" + c.Engine + ") at " + c.Root
		if err := require(rt.Split(rt.Replace(result.Out, "\r\n", "\n"), "\n")[0] == header, "wrong doctor header: "+result.Out); err != nil {
			return Ran{}, err
		}
		if err := require(strings.Contains(result.Out, "executable SHA-256: "+c.Hash), "doctor has wrong binary digest"); err != nil {
			return Ran{}, err
		}
		if err := require(strings.Contains(result.Out, "runtime SHA-256: "+installRuntime()), "doctor has wrong plugin digest"); err != nil {
			return Ran{}, err
		}
		result.Out = rt.Replace(rt.Replace(result.Out, header, "<verified header>"), c.Hash, "<verified binary hash>")
	}
	c.Records = append(c.Records, result)
	return result, nil
}

func installOptions(h *Host, c *InstallCase) error {
	commandsValue := []string{"setup", "update", "doctor"}
	if sys.Target() != sys.Windows {
		commandsValue = append(commandsValue, "uninstall")
	}
	for _, command := range commandsValue {
		v, err := installCall(h, c, []string{command, "--help"}, 0)
		if err != nil {
			return err
		}
		if err := require(strings.Contains(v.Out, "Usage: dmb"), "missing "+command+" help"); err != nil {
			return err
		}
		if _, err := installCall(h, c, []string{command, "-h"}, 0); err != nil {
			return err
		}
	}
	invalid := [][]string{[]string{"setup", "--dry-run", "--clients"}, []string{"setup", "--dry-run", "--clients="}, []string{"setup", "--dry-run", "--clients", "--quiet"}, []string{"setup", "--dry-run", "--clients=agy", "--clients", "omp"}, []string{"setup", "--dry-run", "--quiet=true"}, []string{"setup", "--dry-run", "--no-self-update"}, []string{"update", "--dry-run", "--quiet", "--quiet"}, []string{"update", "--dry-run", "--clients=claude"}, []string{"update", "--dry-run", "--no-self-update=false"}, []string{"doctor", "--json"}}
	for _, args := range invalid {
		if _, err := installCall(h, c, args, 2); err != nil {
			return err
		}
	}
	return nil
}

func installSetup(h *Host, c *InstallCase, program string) error {
	if _, err := installCall(h, c, []string{"setup", "--dry-run"}, 1); err != nil {
		return err
	}
	if _, err := installCall(h, c, []string{"setup", "--dry-run", "--clients=unknown,other"}, 1); err != nil {
		return err
	}
	if _, err := installCall(h, c, []string{"setup", "--dry-run", "--clients", "agy"}, 1); err != nil {
		return err
	}
	if err := stageWorker(h, program, join(c.Bin, "claude"+sys.ExeSuffix)); err != nil {
		return err
	}
	preview, err := installCall(h, c, []string{"setup", "--dry-run"}, 0)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(preview.Out, "bootstrap "+c.Local.Repo), "missing bootstrap"); err != nil {
		return err
	}
	v, err := installCall(h, c, []string{"setup", "--dry-run", "--no-init", "--no-auto-update", "--clients", "claude"}, 0)
	if err != nil {
		return err
	}
	minimal := v.Out
	if err := require(strings.Contains(minimal, "Claude Code") && !strings.Contains(minimal, "bootstrap") && !strings.Contains(minimal, "hourly"), "unexpected minimal preview"); err != nil {
		return err
	}
	v2, err := installCall(h, c, []string{"setup", "--dry-run", "--quiet", "--clients=claude"}, 0)
	if err != nil {
		return err
	}
	if err := require(v2.Out == "", "noisy setup"); err != nil {
		return err
	}
	for _, name := range []string{"agy", "codex", "omp"} {
		if err := stageWorker(h, program, join(c.Bin, name+sys.ExeSuffix)); err != nil {
			return err
		}
	}
	v3, err := installCall(h, c, []string{"setup", "--dry-run", "--clients=omp, codex,agy,claude", "--no-init"}, 0)
	if err != nil {
		return err
	}
	all := v3.Out
	if err := require(strings.Contains(all, installVersion+" from "+c.Root), "missing package path"); err != nil {
		return err
	}
	omp, ok := rt.Find(all, "omp:")
	if !ok {
		return Failure{Message: "missing omp client"}
	}
	codex, ok2 := rt.Find(all, "Codex:")
	if !ok2 {
		return Failure{Message: "missing Codex client"}
	}
	if err := require(omp < codex, "requested client order lost"); err != nil {
		return err
	}
	return nil
}

func installDoctor(h *Host, c *InstallCase, program string) error {
	missingValue, err := installCall(h, c, []string{"doctor"}, 1)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(missingValue.Err, "FAIL executable") && strings.Contains(missingValue.Err, "FAIL runtime"), "missing integrity errors"); err != nil {
		return err
	}
	installed := `{"clients":[],"pkgRoot":` + jsonx.Encode(c.Root) + `,"lastUpdate":"2025-01-01T00:00:00Z","autoUpdate":true,"executableSha256":"` + c.Hash + `","runtimeSha256":"` + installRuntime() + "\"}\n"
	if err := h.Fs.WriteText(c.State, installed); err != nil {
		return err
	}
	v, err := installCall(h, c, []string{"doctor"}, 0)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(v.Out, "auto-update: on, last run 2025"), "missing update status"); err != nil {
		return err
	}
	if err := h.Fs.WriteText(c.State, rt.Replace(installed, "[]", "[\"codex\"]")); err != nil {
		return err
	}
	v2, err := installCall(h, c, []string{"doctor"}, 1)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(v2.Out, "FAIL Codex: not on PATH"), "undetected missing client"); err != nil {
		return err
	}
	if err := h.Fs.WriteText(c.State, installed); err != nil {
		return err
	}
	if err := stageWorker(h, program, join(c.Bin, "dmb"+sys.ExeSuffix)); err != nil {
		return err
	}
	v3, err := installCall(h, c, []string{"doctor"}, 1)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(v3.Err, "dmb on PATH differs"), "undetected binary mismatch"); err != nil {
		return err
	}
	v4, err := readSnapshot(h, c.State)
	if err != nil {
		return err
	}
	v5, err := parse(installed)
	if err != nil {
		return err
	}
	if err := require(equivalent(v4, v5), "doctor changed state"); err != nil {
		return err
	}
	return nil
}

// Only the Unix no-client uninstall fixture stages this executable as crontab.
func installScheduler(h *Host, args []string) byte {
	found := h.Env.Var("HOME")
	if found == nil {
		return 2
	}
	home := *found
	if rt.Or(h.Env.Var("DMB_SCHEDULER_FIXTURE"), "") != home {
		return 2
	}
	if err := h.Fs.WriteText(join(home, "scheduler.txt"), strings.Join(args, "\n")+"\n"); err != nil {
		return 2
	}
	return 1
}

func installScenario(h *Host, c *InstallCase, label, program string) error {
	home := c.Local.Home
	if label == "options" {
		if err := installOptions(h, c); err != nil {
			return err
		}
	} else if label == "setup" {
		if err := installSetup(h, c, program); err != nil {
			return err
		}
	} else if label == "doctor" {
		if err := installDoctor(h, c, program); err != nil {
			return err
		}
	} else if label == "update" {
		preview := []string{"update", "--dry-run", "--no-self-update"}
		if _, err := installCall(h, c, preview, 1); err != nil {
			return err
		}
		state := `{"clients":["omp","claude"],"autoUpdate":false,"pkgRoot":` + jsonx.Encode(c.Root) + "}\n"
		if err := h.Fs.WriteText(c.State, state); err != nil {
			return err
		}
		v, err := installCall(h, c, preview, 0)
		if err != nil {
			return err
		}
		if err := require(strings.Contains(v.Out, "would sync clients"), "missing client sync preview"); err != nil {
			return err
		}
		v2, err := installCall(h, c, extended(preview, []string{"--quiet"}), 0)
		if err != nil {
			return err
		}
		if err := require(v2.Out == "", "noisy update"); err != nil {
			return err
		}
		v3, _ := h.Fs.ReadText(c.State)
		if err := require(v3 == state, "update preview changed state"); err != nil {
			return err
		}
	} else if label == "journal" {
		path := join(home, "upgrade-journal.json")
		journal := "{\"previous\":{\"clients\":[]},\"binaries\":[]}\n"
		if err := h.Fs.WriteText(path, journal); err != nil {
			return err
		}
		for _, name := range []string{"setup", "update"} {
			args := []string{name, "--dry-run"}
			if name == "update" {
				args = append(args, "--no-self-update")
			}
			v, err := installCall(h, c, args, 1)
			if err != nil {
				return err
			}
			if err := require(strings.Contains(v.Err, "pending upgrade"), "ignored pending journal"); err != nil {
				return err
			}
			v2, _ := h.Fs.ReadText(path)
			if err := require(v2 == journal, "journal changed"); err != nil {
				return err
			}
		}
	} else {
		if err := require(label == "uninstall-empty" && sys.Target() != sys.Windows, "unexpected uninstall platform"); err != nil {
			return err
		}
		if err := stageWorker(h, program, join(c.Bin, "crontab")); err != nil {
			return err
		}
		c.Local.Env = append(c.Local.Env, "DMB_SCHEDULER_FIXTURE="+home)
		if err := h.Fs.WriteText(c.State, "{\"clients\":[],\"autoUpdate\":false}\n"); err != nil {
			return err
		}
		entries, err := h.Fs.List(c.Bin)
		if err != nil {
			return err
		}
		if err := require(slices.Contains(c.Local.Env, "PATH="+c.Bin) && len(entries) == 1 && entries[0].Name == "crontab", "scheduler not isolated"); err != nil {
			return err
		}
		if _, err := installCall(h, c, []string{"uninstall", "--dry-run"}, 2); err != nil {
			return err
		}
		v, err := installCall(h, c, []string{"uninstall"}, 0)
		if err != nil {
			return err
		}
		if err := require(strings.Contains(v.Out, "Removed"), "empty install not removed"); err != nil {
			return err
		}
		v2, _ := h.Fs.ReadText(join(home, "scheduler.txt"))
		if err := require(v2 == "-l\n", "wrong scheduler arguments"); err != nil {
			return err
		}
	}
	if label != "doctor" && label != "update" {
		v3, err := h.Fs.Exists(c.State)
		if err != nil {
			return err
		}
		if err := require(!v3, "unexpected install state"); err != nil {
			return err
		}
	}
	var files []string
	v4, err := h.Fs.List(c.Local.Repo)
	if err != nil {
		return err
	}
	for _, entry := range v4 {
		files = append(files, entry.Name)
	}
	rt.Sort(files)
	if err := require(rt.Equal(files, []string{".git", "README.md"}), "installer wrote into checkout"); err != nil {
		return err
	}
	v5, _ := h.Fs.ReadText(join(c.Local.Repo, "README.md"))
	if err := require(v5 == "Local fixture\n", "modified readme"); err != nil {
		return err
	}
	v6, err := h.Fs.Exists(join(home, "bin"))
	if err != nil {
		return err
	}
	ok := !v6
	if ok {
		v7, err := h.Fs.Exists(join(home, "update.lock"))
		if err != nil {
			return err
		}
		ok = !v7
	}
	if err := require(ok, "unexpected install files"); err != nil {
		return err
	}
	return nil
}

func installSuite(h *Host, pair Pair, base, program string) error {
	labels := []string{"options", "setup", "update", "journal", "doctor"}
	if sys.Target() != sys.Windows {
		labels = append(labels, "uninstall-empty")
	}
	for _, label := range labels {
		var expected []Ran
		for _, candidate := range []bool{false, true} {
			local, err := boardFixture(h, base, label)
			if err != nil {
				return err
			}
			home := local.Home
			// The board fixture stores its private Git tools in the install destination.
			if sys.Target() != sys.Windows {
				if err := h.Fs.Rename(join(home, "bin"), join(home, "git-tools")); err != nil {
					return err
				}
			}
			root, err := fixture(h, home, "local package")
			if err != nil {
				return err
			}
			bin, err := fixture(h, home, "empty-bin")
			if err != nil {
				return err
			}
			local.Env = isolatedEnv(h, home, home, bin)
			local.Env = append(local.Env, "DMB_DEEPMODE_ROOT="+root)
			if err := writeJSON(h, root, "package.json", `{"name":"deepmodebot","version":"`+installVersion+"\"}\n"); err != nil {
				return err
			}
			if err := writeJSON(h, root, "plugins/deepmodebot/README.md", installReadme); err != nil {
				return err
			}
			if err := writeJSON(h, root, "plugins/deepmodebot/skills/local/SKILL.md", installSkill); err != nil {
				return err
			}
			var exe string
			if candidate {
				exe = pair.Candidate
			} else {
				exe = pair.Reference
			}
			var engine string
			if candidate {
				engine = "Blood"
			} else {
				engine = "pure Rust"
			}
			var hash string
			if label == "doctor" {
				v, err := h.Fs.Read(exe)
				if err != nil {
					return err
				}
				hash = hex.EncodeToString(rt.SHA256(v))
			} else {
				hash = ""
			}
			c := InstallCase{Local: local, Exe: exe, Root: root, Bin: bin, State: join(home, "state.json"), Engine: engine, Hash: hash}
			if err := installScenario(h, &c, label, program); err != nil {
				return err
			}
			if candidate {
				if err := require(len(c.Records) == len(expected), "wrong install result count"); err != nil {
					return err
				}
				for i := range len(expected) {
					if err := same("install "+label+" "+strconv.Itoa(i), c.Records[i], expected[i]); err != nil {
						return err
					}
				}
			} else {
				expected = slices.Clone(c.Records)
				if err := h.Fs.Rename(home, home+"-reference"); err != nil {
					return err
				}
			}
		}
		if err := h.Stdio.Write([]byte("ok: install " + label + "\n")); err != nil {
			return err
		}
	}
	return nil
}
