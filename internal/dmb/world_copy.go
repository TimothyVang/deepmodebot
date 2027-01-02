package dmb

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type WorldStarted struct {
	PID      uint32  `json:"pid,required"`
	Identity *string `json:"identity"`
	From     *string `json:"from"`
}

// One copy of the app: a slot with its own port.
type WorldCopy struct {
	Root     string
	Dir      string
	Settings WorldSettings
	Slot     uint16
	Port     uint16
}

func worldFile(copyValue WorldCopy, ending string) string {
	return nativeJoin(copyValue.Dir, "slot"+strconv.Itoa(int(copyValue.Slot))+"."+ending)
}

func worldFill(copyValue WorldCopy, text, world string) string {
	return rt.Replace(rt.Replace(rt.Replace(text, "{port}", strconv.Itoa(int(copyValue.Port))), "{slot}", strconv.Itoa(int(copyValue.Slot))), "{world}", world)
}

func worldURL(copyValue WorldCopy, world string) string {
	if copyValue.Settings.Ready != nil {
		return worldFill(copyValue, *copyValue.Settings.Ready, world)
	}
	return "http://127.0.0.1:" + strconv.Itoa(int(copyValue.Port))
}

func worldConnect(h *Host, copyValue WorldCopy) **sys.File {
	address, err := sys.ParseSocket("127.0.0.1:" + strconv.Itoa(int(copyValue.Port)))
	if err != nil {
		return nil
	}
	return rt.Try(h.Net.Connect(address, new(sys.Timespec{Sec: 0, Nsec: 500000000}))).Option()
}

// Whether something listens on the port of the copy.
func worldAnswers(h *Host, copyValue WorldCopy) bool {
	found := worldConnect(h, copyValue)
	if found == nil {
		return false
	}
	h.Net.CloseQuiet(*found)
	return true
}

func worldGoodStatus(head []byte) bool {
	return len(head) >= 12 && rt.Lossy(head[:7]) == "HTTP/1." && (head[9] == 50 || head[9] == 51)
}

func worldReady(h *Host, copyValue WorldCopy) bool {
	if copyValue.Settings.Ready == nil {
		return worldAnswers(h, copyValue)
	}
	found := worldAddress(*copyValue.Settings.Ready)
	if found == nil {
		return false
	}
	found2 := worldConnect(h, copyValue)
	if found2 == nil {
		return false
	}
	defer func() {
		h.Net.CloseQuiet(*found2)
	}()
	if err := h.Net.SetNonblocking(*found2, true); err != nil {
		return false
	}
	request := "GET " + worldFill(copyValue, *found, "") + " HTTP/1.1\r\nHost: 127.0.0.1:" + strconv.Itoa(int(copyValue.Port)) + "\r\nConnection: close\r\n\r\n"
	if err := h.Net.Send(*found2, []byte(request)); err != nil {
		return false
	}
	buf := []byte(nil)
	end := h.Clock.Now() + 5000000000
	for len(buf) < 12 {
		n, err := h.Net.RecvUpto(*found2, &buf, 4096)
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.WouldBlock {
				if h.Clock.Now() > end {
					return false
				}
				h.Clock.Sleep(time.Duration(5) * time.Millisecond)
				continue
			}
			if _, ok := err.(sys.IoError); ok {
				return false
			}
		}
		if n == 0 {
			return false
		}
	}
	return worldGoodStatus(buf)
}

func worldFileHash(h *Host, path string) *string {
	data, err := h.Fs.Read(path)
	if err != nil {
		return nil
	}
	return new(hex.EncodeToString(rt.SHA256(data)))
}

func worldGitState(h *Host, root string, args []string) *[]byte {
	cmd := sys.NewCommand("git")
	cmd.Args = slices.Clone(args)
	cmd.Cwd = root
	out, err := h.Process.RunBytes(cmd, 0)
	if err != nil {
		return nil
	}
	if out.Truncated || out.Status != sys.ExitCode(0) {
		return nil
	}
	return new(out.Stdout)
}

func worldWalk(h *Host, root, below string, hash rt.Hash) bool {
	var v string
	if below == "" {
		v = root
	} else {
		v = nativeJoin(root, below)
	}
	entries, err := h.Fs.List(v)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if below == "" && (entry.Name == ".git" || entry.Name == ".scratch") {
			continue
		}
		var path string
		if below == "" {
			path = entry.Name
		} else {
			path = below + "/" + entry.Name
		}
		info, err := h.Fs.Lstat(nativeJoin(root, path))
		if err != nil {
			return false
		}
		hash.Write([]byte(path + "\x00"))
		if info.Kind == sys.KindDir {
			hash.Write([]byte("d"))
			if !worldWalk(h, root, path, hash) {
				return false
			}
		} else if info.Kind == sys.KindFile {
			found := worldFileHash(h, nativeJoin(root, path))
			if found == nil {
				return false
			}
			hash.Write([]byte("f" + *found))
		} else {
			return false
		}
	}
	return true
}

// Adds the state of all sources, so that a copy is only used again while they stay the same.
func worldSnapshot(h *Host, root string, hash rt.Hash) bool {
	var head *[]byte
	v, _ := h.Fs.Exists(nativeJoin(root, ".git"))
	if v {
		head = worldGitState(h, root, []string{"rev-parse", "HEAD"})
	} else {
		head = nil
	}
	if head == nil {
		hash.Write([]byte("\x00files\x00"))
		return worldWalk(h, root, "", hash)
	}
	found := worldGitState(h, root, []string{"diff", "HEAD", "--binary", "--no-ext-diff"})
	if found == nil {
		return false
	}
	found2 := worldGitState(h, root, []string{"ls-files", "--others", "--exclude-standard", "-z"})
	if found2 == nil {
		return false
	}
	hash.Write([]byte("\x00git\x00"))
	hash.Write(*head)
	hash.Write(*found)
	listed, err := rt.Text(*found2)
	if err != nil {
		return false
	}
	for _, name := range rt.Split(listed, "\x00") {
		if name == "" {
			continue
		}
		found3 := worldFileHash(h, nativeJoin(root, name))
		if found3 == nil {
			return false
		}
		hash.Write([]byte("\x00" + name + "\x00" + *found3))
	}
	return true
}

// What the copy runs, or None when it must be started anew for each test.
func worldSource(h *Host, copyValue WorldCopy) *string {
	if copyValue.Settings.Reset == nil {
		return nil
	}
	hash := sha256.New()
	hash.Write([]byte(worldFill(copyValue, copyValue.Settings.Start, "")))
	if !copyValue.Settings.Live && !worldSnapshot(h, copyValue.Root, hash) {
		return nil
	}
	return new(hex.EncodeToString(hash.Sum(nil)))
}

func worldStarted(h *Host, copyValue WorldCopy) *WorldStarted {
	text, err := h.Fs.ReadText(worldFile(copyValue, "json"))
	if err != nil {
		return nil
	}
	return rt.Try(jsonx.Decode[WorldStarted](text)).Option()
}

// The process of a started copy, or None when it ended or its pid now belongs to another program.
func worldOwner(h *Host, started WorldStarted) (*WorldProcess, error) {
	if started.Identity == nil {
		return nil, nil
	}
	if started.PID < 2 || started.PID > 2147483647 {
		return nil, nil
	}
	found, err := worldIdentify(h, started.PID)
	if err != nil {
		failure := err.(UsageError)
		return nil, UsageError{Message: "cannot verify process " + strconv.Itoa(int(started.PID)) + ": " + failure.Message}
	}
	if found == nil {
		return nil, nil
	}
	if found.B != *started.Identity {
		worldClose(found.A)
		return nil, nil
	}
	return new(found.A), nil
}

// Ends the copy if this pool started it. Returns whether one ran.
func worldStop(h *Host, copyValue WorldCopy) (bool, error) {
	found := worldStarted(h, copyValue)
	if found == nil {
		return false, nil
	}
	owner, err := worldOwner(h, *found)
	if err != nil {
		return false, err
	}
	if owner != nil {
		err := func() (err error) {
			defer func() {
				worldClose(*owner)
			}()
			worldKillTree(h, owner.PID)
			end := h.Clock.Now() + 10000000000
			for {
				v, err := worldOwner(h, *found)
				if err != nil {
					return err
				}
				if v == nil {
					break
				}
				worldClose(*v)
				if h.Clock.Now() > end {
					return UsageError{Message: "process " + strconv.Itoa(int(found.PID)) + " does not end"}
				}
				h.Clock.Sleep(50 * time.Millisecond)
			}
			gone := h.Clock.Now() + int(2*time.Second)
			for worldGroupLeft(found.PID) && h.Clock.Now() < gone {
				h.Clock.Sleep(10 * time.Millisecond)
			}
			return nil
		}()
		if err != nil {
			return false, err
		}
	}
	if err := h.Fs.Remove(worldFile(copyValue, "json")); err != nil {
		failure := err.(sys.IoError)
		return false, UsageError{Message: gateMapError(failure.Kind)}
	}
	return owner != nil, nil
}

func worldRecord(h *Host, copyValue WorldCopy, pid uint32, from *string) error {
	v, err := worldIdentify(h, pid)
	if err != nil {
		return err
	}
	if v == nil {
		return UsageError{Message: "app process is no longer running"}
	}
	worldClose(v.A)
	if err := h.Fs.WriteAtomic(worldFile(copyValue, "json"), []byte(jsonx.Encode(WorldStarted{PID: pid, Identity: new(v.B), From: from}))); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	return nil
}

func worldLogEnd(log string) string {
	lines := rt.Lines(log)
	var first int
	if len(lines) > 15 {
		first = len(lines) - 15
	} else {
		first = 0
	}
	return strings.Join(slices.Clone(lines[first:len(lines)]), "\n")
}

func worldStart(h *Host, copyValue WorldCopy, world string, from *string) error {
	v, err := worldStop(h, copyValue)
	if err != nil {
		return err
	}
	if v {
		released := h.Clock.Now() + 10000000000
		for worldAnswers(h, copyValue) && h.Clock.Now() < released {
			h.Clock.Sleep(time.Duration(50) * time.Millisecond)
		}
	}
	if worldAnswers(h, copyValue) {
		return UsageError{Message: "port " + strconv.Itoa(int(copyValue.Port)) + " is in use by another program"}
	}
	log := worldFile(copyValue, "log")
	if err := h.Fs.Write(log, []byte{}); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	found := worldSpawn(h, worldFill(copyValue, copyValue.Settings.Start, world), copyValue.Root, log)
	if found == nil {
		return UsageError{Message: "cannot start the app"}
	}
	defer func() {
		worldClose(WorldProcess{PID: found.PID, Handle: found.Handle})
	}()
	recorded := rt.TryUnit(worldRecord(h, copyValue, found.PID, from))
	end := h.Clock.Now() + copyValue.Settings.ReadySeconds*1000000000
	var what string
	for {
		ready := recorded.Err == nil && worldReady(h, copyValue)
		if found2 := worldEnded(*found); found2 != nil {
			what = "ended at once (" + *found2 + ")"
			break
		}
		if recorded.Err != nil {
			errorValue := recorded.Err.(UsageError)
			worldKillTree(h, found.PID)
			return UsageError{Message: "cannot record the app process: " + errorValue.Message}
		}
		if ready {
			return nil
		}
		if h.Clock.Now() > end {
			worldKillTree(h, found.PID)
			what = "is not ready after " + strconv.Itoa(copyValue.Settings.ReadySeconds) + " s"
			break
		}
		h.Clock.Sleep(time.Duration(50) * time.Millisecond)
	}
	text, _ := h.Fs.ReadText(log)
	return UsageError{Message: "the app on port " + strconv.Itoa(int(copyValue.Port)) + " " + what + "\n" + worldLogEnd(text)}
}

func worldReset(h *Host, copyValue WorldCopy, world string, lock *sys.File) error {
	if copyValue.Settings.Reset == nil {
		return nil
	}
	log := worldFile(copyValue, "reset.log")
	cmd := boardShell(h, copyValue.Root, worldFill(copyValue, *copyValue.Settings.Reset, world))
	opts := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.ToFile(log), Stderr: sys.ToFile(log), OwnGroup: true, ResetSigpipe: true}
	child, err := leasedSpawn(h, lock, cmd, opts)
	if err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: "cannot run the reset: " + gateMapError(failure.Kind)}
	}
	status, err := leasedWait(h, child)
	if err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: "cannot run the reset: " + gateMapError(failure.Kind)}
	}
	if status == sys.ExitCode(0) {
		return nil
	}
	v, _ := h.Fs.ReadText(log)
	return UsageError{Message: "the reset to " + world + " failed: " + v}
}

// Makes the copy run the current sources in the wanted world. A copy that cannot be reset is started anew once.
func worldPrepare(h *Host, copyValue WorldCopy, world string, lock *sys.File) error {
	from := worldSource(h, copyValue)
	if from != nil {
		if found := worldStarted(h, copyValue); found != nil && rt.Equal(found.From, from) {
			v, err := worldOwner(h, *found)
			if err != nil {
				return err
			}
			if v != nil {
				worldClose(*v)
				if worldReady(h, copyValue) && rt.TryUnit(worldReset(h, copyValue, world, lock)).Err == nil {
					return nil
				}
			}
		}
	}
	if err := worldStart(h, copyValue, world, from); err != nil {
		return err
	}
	if err := worldReset(h, copyValue, world, lock); err != nil {
		return err
	}
	return nil
}
