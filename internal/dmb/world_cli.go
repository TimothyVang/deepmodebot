package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const worldUsage string = `Usage: dmb world <command> [--root DIR]

Lends running copies of the app to tests. A copy stays up between tests, is reset before each one and
belongs to one test at a time, so many tests can run at once without disturbing each other.

  run [--world NAME] -- COMMAND  Wait for a free copy, put it into this world and run the test
  show [--json]                  The copies, which run and which are lent
  stop                           End the copies that no test uses

The test gets DMB_WORLD_PORT, DMB_WORLD_URL, DMB_WORLD_SLOT and DMB_WORLD_NAME.

Settings are in .deepmodebot/world.json, for example:
  { "slots": 4, "port": 4100,
    "start": "node server.js --port {port}",
    "ready": "http://127.0.0.1:{port}/health",
    "reset": "node e2e/reset.js {port} {world}" }

Without "reset" a copy is started anew for each test. A copy is also started anew when the sources
changed, unless "live" is true because the app picks up changes by itself.`

type WorldRow struct {
	Lent bool   `json:"lent,required"`
	Port uint16 `json:"port,required"`
	Runs bool   `json:"runs,required"`
	Slot uint16 `json:"slot,required"`
}

// The name goes into a shell command.
func worldNameFits(name string) bool {
	if name == "" || len(name) > 64 || strings.HasPrefix(name, "-") || strings.HasPrefix(name, ".") {
		return false
	}
	for i := range len(name) {
		c := name[i]
		letter := c >= 48 && c <= 57 || c >= 65 && c <= 90 || c >= 97 && c <= 122
		if !letter && c != 45 && c != 46 && c != 95 {
			return false
		}
	}
	return true
}

func worldRun(h *Host, root string, args []string) (byte, error) {
	pool, err := worldOpen(h, root)
	if err != nil {
		return 0, err
	}
	split := len(args)
	for i := range len(args) {
		if args[i] == "--" {
			split = i
			break
		}
	}
	if split == len(args) {
		return 0, UsageError{Message: "put -- before the test to run"}
	}
	world := "default"
	if split > 0 {
		if split != 2 || args[0] != "--world" {
			return 0, UsageError{Message: "unexpected argument " + args[0]}
		}
		world = args[1]
		if !worldNameFits(world) {
			return 0, UsageError{Message: "a world name has letters, digits, dots, dashes and underscores, unlike " + jsonx.Encode(world)}
		}
	}
	testCommand := slices.Clone(args[(split + 1):len(args)])
	if len(testCommand) == 0 {
		return 0, UsageError{Message: "name a test to run after --"}
	}
	v, err := worldLend(h, pool, world)
	if err != nil {
		return 0, err
	}
	defer func() {
		_ = h.Fs.Close(v.Lock)
	}()
	extra := []string{"DMB_WORLD_PORT=" + strconv.Itoa(int(v.Copy.Port)), "DMB_WORLD_URL=http://127.0.0.1:" + strconv.Itoa(int(v.Copy.Port)), "DMB_WORLD_SLOT=" + strconv.Itoa(int(v.Copy.Slot)), "DMB_WORLD_NAME=" + world}
	loadBindChildren()
	cmd := loadCommand(h, testCommand)
	cmd.Env = new(loadEnv(h, extra))
	opts := sys.SpawnOptions{Stdin: sys.StdinInherit, Stdout: sys.Inherit, Stderr: sys.Inherit, OwnGroup: true, ResetSigpipe: true}
	child, err := leasedSpawn(h, v.Lock, cmd, opts)
	if err != nil {
		failure := err.(sys.IoError)
		return 0, UsageError{Message: "cannot start " + testCommand[0] + ": " + gateMapError(failure.Kind)}
	}
	status, err := leasedWait(h, child)
	if err != nil {
		failure := err.(sys.IoError)
		return 0, UsageError{Message: "cannot wait for " + testCommand[0] + ": " + gateMapError(failure.Kind)}
	}
	var code byte
	if status.Exited() {
		code = status.Number
	} else {
		code = 1
	}
	if code != 0 {
		h.Stdio.Eprintln("world: the log of the app is in " + worldFile(v.Copy, "log"))
	}
	return code, nil
}

func worldShow(h *Host, root string, asJSON bool) error {
	v, err := worldOpen(h, root)
	if err != nil {
		return err
	}
	v2, err := worldSlots(h, v)
	if err != nil {
		return err
	}
	for _, row := range v2 {
		if asJSON {
			rulesPrint(h, jsonx.Encode(WorldRow{Lent: row.Lent, Port: row.Port, Runs: row.Runs, Slot: row.Slot}))
			continue
		}
		var state string
		if row.Lent {
			state = "lent to a test"
		} else if row.Runs {
			state = "free and running"
		} else {
			state = "free, not started"
		}
		rulesPrint(h, strconv.Itoa(int(row.Slot))+"  port "+strconv.Itoa(int(row.Port))+"  "+state)
	}
	return nil
}

func worldExecute(h *Host, given []string) (byte, error) {
	var args []string
	root := "."
	own := true
	rooted := false
	i := 0
	for i < len(given) {
		if given[i] == "--" {
			own = false
		}
		if own && !rooted && given[i] == "--root" {
			if i+1 >= len(given) || given[i+1] == "--" {
				return 0, UsageError{Message: "--root needs a folder"}
			}
			root = given[i+1]
			rooted = true
			i += 2
			continue
		}
		args = append(args, given[i])
		i++
	}
	if len(args) == 0 {
		return 0, UsageError{Message: "name a command"}
	}
	rest := slices.Clone(args[1:len(args)])
	if args[0] == "run" {
		v, err := worldRun(h, root, rest)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	if args[0] == "show" && (len(rest) == 0 || len(rest) == 1 && rest[0] == "--json") {
		if err := worldShow(h, root, !(len(rest) == 0)); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if args[0] == "stop" && len(rest) == 0 {
		v2, err := worldOpen(h, root)
		if err != nil {
			return 0, err
		}
		ended, lent, err := worldStopAll(h, v2)
		if err != nil {
			return 0, err
		}
		rulesPrint(h, strconv.Itoa(ended)+" ended, "+strconv.Itoa(lent)+" still lent to a test")
		return 0, nil
	}
	return 0, UsageError{Message: "unexpected " + strings.Join(args, " ")}
}

func worldCLI(h *Host, args []string) byte {
	help := []string{"--help", "-h", "help"}
	asked := len(args) == 0
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if ciIn(help, arg) {
			asked = true
		}
	}
	if asked {
		rulesPrint(h, worldUsage)
		return 0
	}
	subject := rt.Try(worldExecute(h, args))
	if subject.Err == nil {
		return subject.Value
	}
	errorValue := subject.Err.(UsageError)
	h.Stdio.Eprintln("world: " + errorValue.Message)
	return 2
}
