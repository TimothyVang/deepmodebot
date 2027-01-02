package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// A local stand-in for GitHub. Its state is a set of small files in `base`, so that both layers and the test can see it.
type LandWorld struct {
	Base   string
	Main   string
	Origin string
	Host   string
	Board  WorkBoard
}

func landTRun(h *Host, dir string, args []string) (string, error) {
	all := []string{"-c", "user.name=t", "-c", "user.email=t@example.com"}
	for _, arg := range args {
		all = append(all, arg)
	}
	v, err := landGit(h, dir, all)
	if err != nil {
		return "", err
	}
	return v, nil
}

func landTPut(h *Host, dir string, name, text string) error {
	if err := h.Fs.WriteAtomic(nativeJoin(dir, name), []byte(text)); err != nil {
		return DbError{Message: "cannot write " + name}
	}
	return nil
}

func landTGet(h *Host, dir, name string) string {
	v, _ := h.Fs.ReadText(nativeJoin(dir, name))
	return v
}

func landTDrop(h *Host, world LandWorld, name string) {
	_ = h.Fs.Remove(nativeJoin(world.Base, name))
}

// Counts one more event, by a letter in the file `name`.
func landTCount(h *Host, world LandWorld, name string) error {
	if err := landTPut(h, world.Base, name, landTGet(h, world.Base, name)+"."); err != nil {
		return err
	}
	return nil
}

func landTPublish(h *Host, world LandWorld, message string) error {
	if _, err := landTRun(h, world.Host, []string{"commit", "-qm", message}); err != nil {
		return err
	}
	if _, err := landTRun(h, world.Host, []string{"update-ref", "refs/heads/main", "HEAD", "HEAD~1"}); err != nil {
		return err
	}
	return nil
}

func landTLatest(h *Host, world LandWorld) error {
	if _, err := landTRun(h, world.Host, []string{"reset", "-q", "--hard", "refs/heads/main"}); err != nil {
		return err
	}
	return nil
}

// Someone else pushes a file to the trunk.
func landTOther(h *Host, world LandWorld, file, text string) error {
	if err := landTLatest(h, world); err != nil {
		return err
	}
	if err := landTPut(h, world.Host, file, text); err != nil {
		return err
	}
	if _, err := landTRun(h, world.Host, []string{"add", "--", file}); err != nil {
		return err
	}
	if err := landTPublish(h, world, "someone else's change"); err != nil {
		return err
	}
	return nil
}

func landTVerdict(said string) LandVerdict {
	if said == "" {
		return LandVerdictReady{}
	}
	if said == "conflicts" {
		return LandVerdictConflicts{}
	}
	if said == "merged" {
		return LandVerdictMerged{}
	}
	if strings.HasPrefix(said, "rejected ") {
		return LandVerdictRejected{Why: said[9:len(said)]}
	}
	return LandVerdictPending{What: said}
}

type LandPretendHost struct {
	h     *Host
	world LandWorld
}

func (l LandPretendHost) Pull(job WorkJob, branch string, head, trunk string) (LandPull, error) {
	h := l.h
	if err := landTPut(h, l.world.Base, "target", trunk); err != nil {
		return LandPull{}, err
	}
	published := "published-" + job.ID
	if landTGet(h, l.world.Base, published) != head || rt.Or(jobsLine(h, l.world.Origin, []string{"rev-parse", "--verify", "refs/heads/" + branch}), "") != head {
		if _, err := landTRun(h, job.Worktree, []string{"push", "-q", "origin", head + ":refs/heads/" + branch}); err != nil {
			return LandPull{}, err
		}
		if err := landTPut(h, l.world.Base, published, head); err != nil {
			return LandPull{}, err
		}
	}
	return LandPull{Number: 1, Head: head, Verdict: landTVerdict(landTGet(h, l.world.Base, "verdict-"+job.ID))}, nil
}

func (l LandPretendHost) Merge(pull LandPull, trunk string) (string, error) {
	h := l.h
	if trunk != "main" {
		return "", DbError{Message: "merged into " + trunk}
	}
	other := landTGet(h, l.world.Base, "meanwhile")
	if other != "" {
		landTDrop(h, l.world, "meanwhile")
		if err := landTOther(h, l.world, other, "someone else"); err != nil {
			return "", err
		}
	} else if err := landTLatest(h, l.world); err != nil {
		return "", err
	}
	var how string
	if landTGet(h, l.world.Base, "merge_commits") == "" {
		how = "--squash"
	} else {
		how = "--no-ff"
	}
	if _, err := landTRun(h, l.world.Host, []string{"merge", "-q", how, "--no-commit", pull.Head}); err != nil {
		return "", err
	}
	if err := landTCount(h, l.world, "merges"); err != nil {
		return "", err
	}
	if err := landTPublish(h, l.world, "landed"); err != nil {
		return "", err
	}
	v, err := landTRun(h, l.world.Host, []string{"rev-parse", "HEAD"})
	if err != nil {
		return "", err
	}
	return v, nil
}

func (l LandPretendHost) Comment(_ LandPull, text string) error {
	h := l.h
	if err := landTPut(h, l.world.Base, "comments", landTGet(h, l.world.Base, "comments")+text+"\n"); err != nil {
		return err
	}
	return nil
}

func (l LandPretendHost) Undo(branch, _ string, _, trunk string) error {
	h := l.h
	if landTGet(h, l.world.Base, "undo_fails") != "" {
		return DbError{Message: "the host is gone"}
	}
	if _, err := landTRun(h, l.world.Main, []string{"push", "-q", "origin", branch + ":" + trunk}); err != nil {
		return err
	}
	return nil
}

// The project's checks fail on a file named `bad…`, and when both `x` and `y` are there.
type LandPretendJudge struct {
	h     *Host
	world LandWorld
}

func (l LandPretendJudge) Check(dir string) *string {
	h := l.h
	_ = landTCount(h, l.world, "checks")
	var names []string
	v, _ := h.Fs.List(dir)
	for _, entry := range v {
		names = append(names, entry.Name)
	}
	for _, name := range names {
		if strings.HasPrefix(name, "bad") {
			return new("a bad file")
		}
	}
	if ciIn(names, "x") && ciIn(names, "y") {
		return new("x and y do not work together")
	}
	return nil
}

func (l LandPretendJudge) TrustsHost() bool {
	h := l.h
	return landTGet(h, l.world.Base, "rest") != ""
}

func (l LandPretendJudge) Rest(_ string) *string {
	h := l.h
	_ = landTCount(h, l.world, "rests")
	if landTGet(h, l.world.Base, "rest") == "passes" {
		return nil
	}
	return new("no")
}

func (l LandPretendJudge) Review(job WorkJob, _, _ string) (LandDecision, error) {
	h := l.h
	nobody := landTGet(h, l.world.Base, "nobody-"+job.ID)
	if nobody != "" {
		return LandDecision{}, DbError{Message: nobody}
	}
	found := landTGet(h, l.world.Base, "finding-"+job.ID)
	var v string
	if found == "" {
		v = ""
	} else {
		v = job.ID + ": " + found
	}
	return LandDecision{News: v, Refusal: found}, nil
}

func landTWorld(h *Host) (LandWorld, error) {
	v, err := localRepoRoot(h, "")
	if err != nil {
		return LandWorld{}, err
	}
	v2, err := installNonce(h)
	if err != nil {
		return LandWorld{}, err
	}
	base := nativeJoin(v, ".scratch/tmp/land-"+v2)
	mainValue := nativeJoin(base, "main")
	origin := nativeJoin(base, "origin.git")
	host := nativeJoin(base, "host")
	if err := h.Fs.MakeDirAll(mainValue); err != nil {
		return LandWorld{}, err
	}
	if _, err := landTRun(h, mainValue, []string{"init", "-q", "-b", "main"}); err != nil {
		return LandWorld{}, err
	}
	if _, err := landTRun(h, mainValue, []string{"config", "maintenance.auto", "false"}); err != nil {
		return LandWorld{}, err
	}
	if err := landTPut(h, mainValue, "seed.txt", "seed"); err != nil {
		return LandWorld{}, err
	}
	if err := landTPut(h, mainValue, ".gitignore", ".scratch/\n.worktrees/\n"); err != nil {
		return LandWorld{}, err
	}
	if err := landTPut(h, mainValue, ".gitattributes", "* -text\n"); err != nil {
		return LandWorld{}, err
	}
	if err := landTPut(h, mainValue, "lines.txt", "1\n2\n3\n"); err != nil {
		return LandWorld{}, err
	}
	if err := landTCommit(h, mainValue); err != nil {
		return LandWorld{}, err
	}
	if _, err := landTRun(h, mainValue, []string{"clone", "-q", "--bare", "-c", "maintenance.auto=false", "-c", "receive.autogc=false", ".", origin}); err != nil {
		return LandWorld{}, err
	}
	if _, err := landTRun(h, mainValue, []string{"remote", "add", "-f", "origin", origin}); err != nil {
		return LandWorld{}, err
	}
	if _, err := landTRun(h, origin, []string{"worktree", "add", "-q", "--detach", host, "refs/heads/main"}); err != nil {
		return LandWorld{}, err
	}
	board, err := jobsOpen(h, mainValue)
	if err != nil {
		return LandWorld{}, err
	}
	return LandWorld{Base: base, Main: mainValue, Origin: origin, Host: host, Board: board}, nil
}

func landTEnd(h *Host, world LandWorld) {
	SqliteClose(world.Board.DB)
	f2pCleanup(h, world.Base)
}

func landTCommit(h *Host, dir string) error {
	if _, err := landTRun(h, dir, []string{"add", "-A"}); err != nil {
		return err
	}
	if _, err := landTRun(h, dir, []string{"commit", "-qm", "change"}); err != nil {
		return err
	}
	return nil
}

func landTClaim(h *Host, world LandWorld, owner string, now int64) (string, error) {
	v, err := jobsClaim(h, world.Board, owner, now, 600)
	if err != nil {
		return "", err
	}
	if v == nil {
		return "", nil
	}
	job := *v
	return job.ID, nil
}

func landTStart(h *Host, world LandWorld, ids []string) error {
	for _, id := range ids {
		if _, err := jobsChange(world.Board.DB, JobEditAdd{Job: jobNew(id, id, 10, []string{}, []string{id})}); err != nil {
			return err
		}
		got, err := landTClaim(h, world, id, 1000)
		if err != nil {
			return err
		}
		if got != id {
			return DbError{Message: "claimed " + got + " instead of " + id}
		}
	}
	return nil
}

func landTStack(h *Host, world LandWorld, id, parent string) error {
	v, err := landTJob(world, id)
	if err != nil {
		return err
	}
	if _, err := landTRun(h, v.Worktree, []string{"merge", "--ff-only", "-q", "job/" + parent}); err != nil {
		return err
	}
	return nil
}

func landTFinish(h *Host, world LandWorld, id string, file, text string) error {
	v, err := landTJob(world, id)
	if err != nil {
		return err
	}
	worktree := v.Worktree
	if err := landTPut(h, worktree, file, text); err != nil {
		return err
	}
	if err := landTCommit(h, worktree); err != nil {
		return err
	}
	if err := landTBuilt(world, id); err != nil {
		return err
	}
	return nil
}

func landTBuilt(world LandWorld, id string) error {
	if _, err := jobsChange(world.Board.DB, JobEditBuilt{ID: id, Owner: id}); err != nil {
		return err
	}
	return nil
}

// A job whose work is one file with this text, committed and marked as built.
func landTWork(h *Host, world LandWorld, id string, file, text string) error {
	if err := landTStart(h, world, []string{id}); err != nil {
		return err
	}
	if err := landTFinish(h, world, id, file, text); err != nil {
		return err
	}
	return nil
}

func landTJob(world LandWorld, id string) (WorkJob, error) {
	jobs, err := jobsRead(world.Board.DB)
	if err != nil {
		return WorkJob{}, err
	}
	for _, job := range jobs {
		if job.ID == id {
			return rt.Clone(job), nil
		}
	}
	return WorkJob{}, DbError{Message: "no job " + id}
}

// One pass of the queue: landed, sent back, waiting and undone jobs, and whether the trunk is broken.
func landTPass(h *Host, world LandWorld) (string, error) {
	{
		h := h.Clone()
		h.LandHost = LandPretendHost{h: h, world: world}
		h.LandJudge = LandPretendJudge{h: h, world: world}
		report, err := landPass(h, world.Board)
		if err != nil {
			return "", err
		}
		var back []string
		for _, pair := range report.SentBack {
			v, _ := rt.At(pair, 0)
			back = append(back, v)
		}
		var waiting []string
		for _, pair2 := range report.Waiting {
			v, _ := rt.At(pair2, 0)
			waiting = append(waiting, v)
		}
		var broken string
		if report.TrunkBroken != nil {
			broken = " broken"
		} else {
			broken = ""
		}
		return "landed:" + strings.Join(report.Landed, ",") + " back:" + strings.Join(back, ",") + " waiting:" + strings.Join(waiting, ",") + " undone:" + strings.Join(report.Undone, ",") + broken, nil
	}
}

// The files on the trunk that the jobs and other people added.
func landTTrunk(h *Host, world LandWorld) (string, error) {
	var names []string
	v, err := landTRun(h, world.Origin, []string{"ls-tree", "--name-only", "refs/heads/main"})
	if err != nil {
		return "", err
	}
	for _, name := range rt.Lines(v) {
		if !strings.HasPrefix(name, ".") && name != "seed.txt" && name != "lines.txt" {
			names = append(names, name)
		}
	}
	return strings.Join(names, ","), nil
}

func landTStackBase(h *Host, world LandWorld, ids []string) error {
	if err := landTStart(h, world, ids); err != nil {
		return err
	}
	v, err := landTJob(world, "a")
	if err != nil {
		return err
	}
	a := v.Worktree
	if err := landTPut(h, a, "lines.txt", "1\none\n3\n"); err != nil {
		return err
	}
	if err := landTCommit(h, a); err != nil {
		return err
	}
	if err := landTFinish(h, world, "a", "lines.txt", "1\ntwo\n3\n"); err != nil {
		return err
	}
	if err := landTStack(h, world, "b", "a"); err != nil {
		return err
	}
	return nil
}

// A job `a` that changed the same line twice and landed, and a job `b` on top of it that changes it a third time.
func landTStacked(h *Host, world LandWorld) error {
	if err := landTStackBase(h, world, []string{"a", "b"}); err != nil {
		return err
	}
	if err := landTFinish(h, world, "b", "lines.txt", "1\nthree\n3\n"); err != nil {
		return err
	}
	if err := landTPut(h, world.Base, "verdict-b", "checks run"); err != nil {
		return err
	}
	first, err := landTPass(h, world)
	if err != nil {
		return err
	}
	if first != "landed:a back: waiting:b undone:" {
		return DbError{Message: first}
	}
	return nil
}

func landTHasTrunk(h *Host, world LandWorld, id string) (bool, error) {
	trunk, err := landTRun(h, world.Origin, []string{"rev-parse", "refs/heads/main"})
	if err != nil {
		return false, err
	}
	v, err := landTJob(world, id)
	if err != nil {
		return false, err
	}
	return landOK(h, v.Worktree, []string{"merge-base", "--is-ancestor", trunk, "HEAD"}), nil
}

func Test_LandQueueTests_AnIdleQueueDoesNotNeedTheRemoteButABuiltJobDoes(t *testing.T) {
	h := &Host{}
	h.Tasks = rt.PoolTasks()
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	world, err := landTWorld(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		landTEnd(h, world)
	}()
	if err := landTStart(h, world, []string{"a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := landTRun(h, world.Main, []string{"remote", "set-url", "origin", "missing.git"}); err != nil {
		t.Fatal(err)
	}
	v, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v != "landed: back: waiting: undone:" {
		t.Fatal("assert failed: v != \"landed: back: waiting: undone:\"")
	}
	if err := landTFinish(h, world, "a", "a", "work"); err != nil {
		t.Fatal(err)
	}
	if rt.Try(landTPass(h, world)).Err == nil {
		t.Fatal("assert failed: rt.Try(landTPass(h, world)).Err == nil")
	}
	v2, err := landTJob(world, "a")
	if err != nil {
		t.Fatal(err)
	}
	if v2.State != jobBuiltValue {
		t.Fatal("assert failed: v2.State != jobBuiltValue")
	}
}

func Test_LandQueueTests_GoodJobsLandTogetherAfterOneCheck(t *testing.T) {
	h := &Host{}
	h.Tasks = rt.PoolTasks()
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	world, err := landTWorld(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		landTEnd(h, world)
	}()
	for _, id := range []string{"a", "b", "c"} {
		if err := landTWork(h, world, id, id, "work"); err != nil {
			t.Fatal(err)
		}
	}
	v, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v != "landed:a,b,c back: waiting: undone:" {
		t.Fatal("assert failed: v != \"landed:a,b,c back: waiting: undone:\"")
	}
	if landTGet(h, world.Base, "checks") != "." {
		t.Fatal("assert failed: landTGet(h, world.Base, \"checks\") != \".\"")
	}
	v2, err := landTTrunk(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "a,b,c" {
		t.Fatal("assert failed: v2 != \"a,b,c\"")
	}
	v3, err := landTJob(world, "a")
	if err != nil {
		t.Fatal(err)
	}
	if v3.State != jobLanded {
		t.Fatal("assert failed: v3.State != jobLanded")
	}
	v4, err := h.Fs.Exists(nativeJoin(world.Main, ".worktrees/a"))
	if err != nil {
		v4 = true
	}
	if v4 {
		t.Fatal("assert failed: v4")
	}
	v5, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v5 != "landed: back: waiting: undone:" {
		t.Fatal("assert failed: v5 != \"landed: back: waiting: undone:\"")
	}
}

func Test_LandQueueTests_OnlyWhatTheReviewerAcceptsLands(t *testing.T) {
	h := &Host{}
	h.Tasks = rt.PoolTasks()
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	world, err := landTWorld(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		landTEnd(h, world)
	}()
	for _, id := range []string{"a", "b", "c"} {
		if err := landTWork(h, world, id, id, "work"); err != nil {
			t.Fatal(err)
		}
	}
	if err := landTPut(h, world.Base, "finding-b", "b:1 is wrong"); err != nil {
		t.Fatal(err)
	}
	if err := landTPut(h, world.Base, "nobody-c", "no model can review now"); err != nil {
		t.Fatal(err)
	}
	v, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v != "landed:a back:b waiting:c undone:" {
		t.Fatal("assert failed: v != \"landed:a back:b waiting:c undone:\"")
	}
	v2, err := landTJob(world, "b")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v2.Note, "b:1 is wrong") {
		t.Fatal("assert failed: !strings.Contains(v2.Note, \"b:1 is wrong\")")
	}
	if landTGet(h, world.Base, "comments") != "b: b:1 is wrong\n" {
		t.Fatal("assert failed: landTGet(h, world.Base, \"comments\") != \"b: b:1 is wrong\\n\"")
	}
	v3, err := landTJob(world, "c")
	if err != nil {
		t.Fatal(err)
	}
	if v3.State != jobBuiltValue {
		t.Fatal("assert failed: v3.State != jobBuiltValue")
	}
}

func Test_LandQueueTests_ABadJobGoesBackAndTheOthersLand(t *testing.T) {
	h := &Host{}
	h.Tasks = rt.PoolTasks()
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	world, err := landTWorld(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		landTEnd(h, world)
	}()
	ids := []string{"a", "b", "c", "d"}
	if err := landTStart(h, world, ids); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		var v string
		if id == "c" {
			v = "bad-c"
		} else {
			v = id
		}
		if err := landTFinish(h, world, id, v, "work"); err != nil {
			t.Fatal(err)
		}
	}
	v, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v != "landed:a,b,d back:c waiting: undone:" {
		t.Fatal("assert failed: v != \"landed:a,b,d back:c waiting: undone:\"")
	}
	v2, err := landTTrunk(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "a,b,d" {
		t.Fatal("assert failed: v2 != \"a,b,d\"")
	}
	back, err := landTJob(world, "c")
	if err != nil {
		t.Fatal(err)
	}
	if !(back.State == jobReady && back.Fix && strings.Contains(back.Note, "a bad file")) {
		t.Fatal("assert failed: !(back.State == jobReady && back.Fix && strings.Contains(back.Note, \"a bad file\"))")
	}
	if !(len(landTGet(h, world.Base, "checks")) <= 6) {
		t.Fatal("assert failed: !(len(landTGet(h, world.Base, \"checks\")) <= 6)")
	}
}

func Test_LandQueueTests_AJobThatWasSentBackLandsOnceItIsFixed(t *testing.T) {
	h := &Host{}
	h.Tasks = rt.PoolTasks()
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	world, err := landTWorld(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		landTEnd(h, world)
	}()
	if err := landTWork(h, world, "a", "a", "work"); err != nil {
		t.Fatal(err)
	}
	if err := landTWork(h, world, "c", "bad-c", "work"); err != nil {
		t.Fatal(err)
	}
	v, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v != "landed:a back:c waiting: undone:" {
		t.Fatal("assert failed: v != \"landed:a back:c waiting: undone:\"")
	}
	v2, err := landTClaim(h, world, "c", 2000)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "c" {
		t.Fatal("assert failed: v2 != \"c\"")
	}
	v3, err := landTJob(world, "c")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Remove(nativeJoin(v3.Worktree, "bad-c")); err != nil {
		t.Fatal(err)
	}
	if err := landTFinish(h, world, "c", "c", "fixed"); err != nil {
		t.Fatal(err)
	}
	v4, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "landed:c back: waiting: undone:" {
		t.Fatal("assert failed: v4 != \"landed:c back: waiting: undone:\"")
	}
	v5, err := landTTrunk(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v5 != "a,c" {
		t.Fatal("assert failed: v5 != \"a,c\"")
	}
}

func Test_LandQueueTests_JobsThatOnlyFailTogetherDoNotLandTogether(t *testing.T) {
	h := &Host{}
	h.Tasks = rt.PoolTasks()
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	world, err := landTWorld(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		landTEnd(h, world)
	}()
	ids := []string{"x", "y"}
	if err := landTStart(h, world, ids); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if err := landTFinish(h, world, id, id, "work"); err != nil {
			t.Fatal(err)
		}
	}
	v, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v != "landed:x back:y waiting: undone:" {
		t.Fatal("assert failed: v != \"landed:x back:y waiting: undone:\"")
	}
	v2, err := landTJob(world, "y")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v2.Note, "do not work together") {
		t.Fatal("assert failed: !strings.Contains(v2.Note, \"do not work together\")")
	}
	v3, err := landTTrunk(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "x" {
		t.Fatal("assert failed: v3 != \"x\"")
	}
}

func Test_LandQueueTests_AJobOnTheSameLinesGoesBackWithTheFile(t *testing.T) {
	h := &Host{}
	h.Tasks = rt.PoolTasks()
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	world, err := landTWorld(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		landTEnd(h, world)
	}()
	if err := landTWork(h, world, "a", "lines.txt", "1\none\n3\n"); err != nil {
		t.Fatal(err)
	}
	if err := landTWork(h, world, "b", "lines.txt", "1\nother\n3\n"); err != nil {
		t.Fatal(err)
	}
	if err := landTWork(h, world, "c", "c", "work"); err != nil {
		t.Fatal(err)
	}
	v, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v != "landed:a,c back:b waiting: undone:" {
		t.Fatal("assert failed: v != \"landed:a,c back:b waiting: undone:\"")
	}
	v2, err := landTJob(world, "b")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v2.Note, "lines.txt") {
		t.Fatal("assert failed: !strings.Contains(v2.Note, \"lines.txt\")")
	}
}

func Test_LandQueueTests_NobodyIsBlamedForABrokenTrunk(t *testing.T) {
	h := &Host{}
	h.Tasks = rt.PoolTasks()
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	world, err := landTWorld(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		landTEnd(h, world)
	}()
	for _, id := range []string{"a", "b"} {
		if err := landTWork(h, world, id, id, "work"); err != nil {
			t.Fatal(err)
		}
	}
	if err := landTOther(h, world, "bad-trunk", "x"); err != nil {
		t.Fatal(err)
	}
	v, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v != "landed: back: waiting: undone: broken" {
		t.Fatal("assert failed: v != \"landed: back: waiting: undone: broken\"")
	}
	v2, err := landTJob(world, "a")
	if err != nil {
		t.Fatal(err)
	}
	if v2.State != jobBuiltValue {
		t.Fatal("assert failed: v2.State != jobBuiltValue")
	}
	repair, err := landTClaim(h, world, "anyone", 2000)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(repair, "repair-") {
		t.Fatal("assert failed: !strings.HasPrefix(repair, \"repair-\")")
	}
	v3, err := landTJob(world, repair)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v3.Note, "a bad file") {
		t.Fatal("assert failed: !strings.Contains(v3.Note, \"a bad file\")")
	}
	if _, err := landTPass(h, world); err != nil {
		t.Fatal(err)
	}
	v4, err := jobsRead(world.Board.DB)
	if err != nil {
		t.Fatal(err)
	}
	if len(v4) != 3 {
		t.Fatal("assert failed: len(v4) != 3")
	}
}

func Test_LandQueueTests_ASquashMergeThatBreaksTheTrunkIsUndoneWithoutTouchingOtherWork(t *testing.T) {
	h := &Host{}
	h.Tasks = rt.PoolTasks()
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	world, err := landTWorld(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		landTEnd(h, world)
	}()
	if err := landTPut(h, world.Base, "merge_commits", ""); err != nil {
		t.Fatal(err)
	}
	if err := landTWork(h, world, "x", "x", "work"); err != nil {
		t.Fatal(err)
	}
	if err := landTWork(h, world, "a", "a", "work"); err != nil {
		t.Fatal(err)
	}
	if err := landTPut(h, world.Base, "meanwhile", "y"); err != nil {
		t.Fatal(err)
	}
	v, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v != "landed: back:a,x waiting: undone:a,x" {
		t.Fatal("assert failed: v != \"landed: back:a,x waiting: undone:a,x\"")
	}
	v2, err := landTTrunk(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "y" {
		t.Fatal("assert failed: v2 != \"y\"")
	}
	job, err := landTJob(world, "x")
	if err != nil {
		t.Fatal(err)
	}
	if !(job.State == jobReady && strings.Contains(job.Note, "do not work together")) {
		t.Fatal("assert failed: !(job.State == jobReady && strings.Contains(job.Note, \"do not work together\"))")
	}
}

func Test_LandQueueTests_AMergeCommitThatBreaksTheTrunkIsUndoneWithoutTouchingOtherWork(t *testing.T) {
	h := &Host{}
	h.Tasks = rt.PoolTasks()
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	world, err := landTWorld(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		landTEnd(h, world)
	}()
	if err := landTPut(h, world.Base, "merge_commits", "yes"); err != nil {
		t.Fatal(err)
	}
	if err := landTWork(h, world, "x", "x", "work"); err != nil {
		t.Fatal(err)
	}
	if err := landTWork(h, world, "a", "a", "work"); err != nil {
		t.Fatal(err)
	}
	if err := landTPut(h, world.Base, "meanwhile", "y"); err != nil {
		t.Fatal(err)
	}
	v, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v != "landed: back:a,x waiting: undone:a,x" {
		t.Fatal("assert failed: v != \"landed: back:a,x waiting: undone:a,x\"")
	}
	v2, err := landTTrunk(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "y" {
		t.Fatal("assert failed: v2 != \"y\"")
	}
	job, err := landTJob(world, "x")
	if err != nil {
		t.Fatal(err)
	}
	if !(job.State == jobReady && strings.Contains(job.Note, "do not work together")) {
		t.Fatal("assert failed: !(job.State == jobReady && strings.Contains(job.Note, \"do not work together\"))")
	}
}

func Test_LandQueueTests_AMergeTheBoardNeverHeardOfCountsAsLandedUnlessItWasUndone(t *testing.T) {
	h := &Host{}
	h.Tasks = rt.PoolTasks()
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	world, err := landTWorld(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		landTEnd(h, world)
	}()
	for _, id := range []string{"a", "b"} {
		if err := landTWork(h, world, id, id, "work"); err != nil {
			t.Fatal(err)
		}
	}
	v, err := landTJob(world, "b")
	if err != nil {
		t.Fatal(err)
	}
	head, err := landTRun(h, v.Worktree, []string{"rev-parse", "HEAD"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := jobsChange(world.Board.DB, JobEditUndone{ID: "b", Head: head}); err != nil {
		t.Fatal(err)
	}
	if _, err := jobsChange(world.Board.DB, JobEditSendBack{ID: "b", Why: "it broke the trunk"}); err != nil {
		t.Fatal(err)
	}
	v2, err := landTClaim(h, world, "b", 2000)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "b" {
		t.Fatal("assert failed: v2 != \"b\"")
	}
	if err := landTBuilt(world, "b"); err != nil {
		t.Fatal(err)
	}
	for _, id2 := range []string{"a", "b"} {
		if err := landTPut(h, world.Base, "verdict-"+id2, "merged"); err != nil {
			t.Fatal(err)
		}
	}
	v3, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "landed:a back:b waiting: undone:" {
		t.Fatal("assert failed: v3 != \"landed:a back:b waiting: undone:\"")
	}
	if landTGet(h, world.Base, "merges") != "" {
		t.Fatal("assert failed: landTGet(h, world.Base, \"merges\") != \"\"")
	}
}

func Test_LandQueueTests_AJobTheHostCannotMergeGetsTheTrunkMergedInOrGoesBackWithTheFiles(t *testing.T) {
	h := &Host{}
	h.Tasks = rt.PoolTasks()
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	world, err := landTWorld(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		landTEnd(h, world)
	}()
	if err := landTWork(h, world, "clean", "clean", "work"); err != nil {
		t.Fatal(err)
	}
	if err := landTWork(h, world, "clash", "lines.txt", "1\nmine\n3\n"); err != nil {
		t.Fatal(err)
	}
	if err := landTOther(h, world, "lines.txt", "1\ntheirs\n3\n"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"clean", "clash"} {
		if err := landTPut(h, world.Base, "verdict-"+id, "conflicts"); err != nil {
			t.Fatal(err)
		}
	}
	v, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v != "landed: back:clash waiting:clean undone:" {
		t.Fatal("assert failed: v != \"landed: back:clash waiting:clean undone:\"")
	}
	v2, err := landTJob(world, "clash")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v2.Note, "in lines.txt") {
		t.Fatal("assert failed: !strings.Contains(v2.Note, \"in lines.txt\")")
	}
	v3, err := landTJob(world, "clean")
	if err != nil {
		t.Fatal(err)
	}
	if landTGet(h, v3.Worktree, "lines.txt") != "1\ntheirs\n3\n" {
		t.Fatal("assert failed: landTGet(h, v3.Worktree, \"lines.txt\") != \"1\\ntheirs\\n3\\n\"")
	}
	v4, err := landTJob(world, "clash")
	if err != nil {
		t.Fatal(err)
	}
	if landTGet(h, v4.Worktree, "lines.txt") != "1\nmine\n3\n" {
		t.Fatal("assert failed: landTGet(h, v4.Worktree, \"lines.txt\") != \"1\\nmine\\n3\\n\"")
	}
	for _, id2 := range []string{"clean", "clash"} {
		landTDrop(h, world, "verdict-"+id2)
	}
	v5, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v5 != "landed:clean back: waiting: undone:" {
		t.Fatal("assert failed: v5 != \"landed:clean back: waiting: undone:\"")
	}
}

func Test_LandQueueTests_AHarmlessChangeBySomeoneElseIsCheckedAndKept(t *testing.T) {
	h := &Host{}
	h.Tasks = rt.PoolTasks()
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	world, err := landTWorld(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		landTEnd(h, world)
	}()
	if err := landTWork(h, world, "a", "a", "work"); err != nil {
		t.Fatal(err)
	}
	if err := landTPut(h, world.Base, "meanwhile", "z"); err != nil {
		t.Fatal(err)
	}
	v, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v != "landed:a back: waiting: undone:" {
		t.Fatal("assert failed: v != \"landed:a back: waiting: undone:\"")
	}
	if landTGet(h, world.Base, "checks") != ".." {
		t.Fatal("assert failed: landTGet(h, world.Base, \"checks\") != \"..\"")
	}
	v2, err := landTTrunk(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "a,z" {
		t.Fatal("assert failed: v2 != \"a,z\"")
	}
}

func Test_LandQueueTests_ASingleCurrentJobAlsoHasToPassTheChecksOfTheQueue(t *testing.T) {
	h := &Host{}
	h.Tasks = rt.PoolTasks()
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	world, err := landTWorld(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		landTEnd(h, world)
	}()
	if err := landTWork(h, world, "a", "bad", "work"); err != nil {
		t.Fatal(err)
	}
	v, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v != "landed: back:a waiting: undone:" {
		t.Fatal("assert failed: v != \"landed: back:a waiting: undone:\"")
	}
	if landTGet(h, world.Base, "merges") != "" {
		t.Fatal("assert failed: landTGet(h, world.Base, \"merges\") != \"\"")
	}
}

func Test_LandQueueTests_WhatTheHostAlreadyTestedIsNotTestedAgain(t *testing.T) {
	h := &Host{}
	h.Tasks = rt.PoolTasks()
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	world, err := landTWorld(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		landTEnd(h, world)
	}()
	if err := landTPut(h, world.Base, "rest", "passes"); err != nil {
		t.Fatal(err)
	}
	if err := landTWork(h, world, "alone", "alone", "work"); err != nil {
		t.Fatal(err)
	}
	v, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v != "landed:alone back: waiting: undone:" {
		t.Fatal("assert failed: v != \"landed:alone back: waiting: undone:\"")
	}
	if !(landTGet(h, world.Base, "checks") == "" && landTGet(h, world.Base, "rests") == ".") {
		t.Fatal("assert failed: !(landTGet(h, world.Base, \"checks\") == \"\" && landTGet(h, world.Base, \"rests\") == \".\")")
	}
	v2, err := landTTrunk(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "alone" {
		t.Fatal("assert failed: v2 != \"alone\"")
	}
	if err := landTPut(h, world.Base, "rest", "fails"); err != nil {
		t.Fatal(err)
	}
	if err := landTWork(h, world, "unsure", "unsure", "work"); err != nil {
		t.Fatal(err)
	}
	v3, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "landed:unsure back: waiting: undone:" {
		t.Fatal("assert failed: v3 != \"landed:unsure back: waiting: undone:\"")
	}
	if !(landTGet(h, world.Base, "checks") == "." && landTGet(h, world.Base, "rests") == "..") {
		t.Fatal("assert failed: !(landTGet(h, world.Base, \"checks\") == \".\" && landTGet(h, world.Base, \"rests\") == \"..\")")
	}
	v4, err := landTTrunk(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "alone,unsure" {
		t.Fatal("assert failed: v4 != \"alone,unsure\"")
	}
}

func Test_LandQueueTests_BatchesAndAMovingTrunkRequireLocalChecksEvenWhenTheHostPasses(t *testing.T) {
	h := &Host{}
	h.Tasks = rt.PoolTasks()
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	world, err := landTWorld(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		landTEnd(h, world)
	}()
	if err := landTPut(h, world.Base, "rest", "passes"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		if err := landTWork(h, world, id, id, "work"); err != nil {
			t.Fatal(err)
		}
	}
	v, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v != "landed:a,b back: waiting: undone:" {
		t.Fatal("assert failed: v != \"landed:a,b back: waiting: undone:\"")
	}
	if !(landTGet(h, world.Base, "checks") == "." && landTGet(h, world.Base, "rests") == "") {
		t.Fatal("assert failed: !(landTGet(h, world.Base, \"checks\") == \".\" && landTGet(h, world.Base, \"rests\") == \"\")")
	}
	v2, err := landTTrunk(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "a,b" {
		t.Fatal("assert failed: v2 != \"a,b\"")
	}
	if err := landTWork(h, world, "late", "late", "work"); err != nil {
		t.Fatal(err)
	}
	if err := landTOther(h, world, "z", "someone else"); err != nil {
		t.Fatal(err)
	}
	v3, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "landed:late back: waiting: undone:" {
		t.Fatal("assert failed: v3 != \"landed:late back: waiting: undone:\"")
	}
	if !(landTGet(h, world.Base, "checks") == ".." && landTGet(h, world.Base, "rests") == "") {
		t.Fatal("assert failed: !(landTGet(h, world.Base, \"checks\") == \"..\" && landTGet(h, world.Base, \"rests\") == \"\")")
	}
	v4, err := landTTrunk(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "a,b,late,z" {
		t.Fatal("assert failed: v4 != \"a,b,late,z\"")
	}
}

func Test_LandQueueTests_ANewDefaultBranchBecomesTheTrunk(t *testing.T) {
	h := &Host{}
	h.Tasks = rt.PoolTasks()
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	world, err := landTWorld(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		landTEnd(h, world)
	}()
	if err := landTWork(h, world, "a", "a", "work"); err != nil {
		t.Fatal(err)
	}
	if err := landTPut(h, world.Base, "verdict-a", "checks still run"); err != nil {
		t.Fatal(err)
	}
	if _, err := landTPass(h, world); err != nil {
		t.Fatal(err)
	}
	if landTGet(h, world.Base, "target") != "main" {
		t.Fatal("assert failed: landTGet(h, world.Base, \"target\") != \"main\"")
	}
	if _, err := landTRun(h, world.Origin, []string{"branch", "next", "main"}); err != nil {
		t.Fatal(err)
	}
	if _, err := landTRun(h, world.Origin, []string{"symbolic-ref", "HEAD", "refs/heads/next"}); err != nil {
		t.Fatal(err)
	}
	if _, err := landTPass(h, world); err != nil {
		t.Fatal(err)
	}
	if landTGet(h, world.Base, "target") != "next" {
		t.Fatal("assert failed: landTGet(h, world.Base, \"target\") != \"next\"")
	}
}

func Test_LandQueueTests_AnUndoThatStopsHalfwayNeverCountsAsLanded(t *testing.T) {
	h := &Host{}
	h.Tasks = rt.PoolTasks()
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	world, err := landTWorld(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		landTEnd(h, world)
	}()
	if err := landTWork(h, world, "x", "x", "work"); err != nil {
		t.Fatal(err)
	}
	if err := landTPut(h, world.Base, "meanwhile", "y"); err != nil {
		t.Fatal(err)
	}
	if err := landTPut(h, world.Base, "undo_fails", "yes"); err != nil {
		t.Fatal(err)
	}
	result := rt.Try(landTPass(h, world))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	failure, ok := result.Err.(DbError)
	if !ok {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if failure.Message != "the host is gone" {
		t.Fatal("assert failed: failure.Message != \"the host is gone\"")
	}
	v, err := landTJob(world, "x")
	if err != nil {
		t.Fatal(err)
	}
	if v.State != jobReady {
		t.Fatal("assert failed: v.State != jobReady")
	}
	v2, err := landTClaim(h, world, "x", 2000)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "x" {
		t.Fatal("assert failed: v2 != \"x\"")
	}
	if err := landTBuilt(world, "x"); err != nil {
		t.Fatal(err)
	}
	if err := landTPut(h, world.Base, "verdict-x", "merged"); err != nil {
		t.Fatal(err)
	}
	v3, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(v3, "landed: back:x ") {
		t.Fatal("assert failed: !strings.HasPrefix(v3, \"landed: back:x \")")
	}
}

func Test_LandQueueTests_WaitingAndRefusedPullRequestsHoldBackNobodyElse(t *testing.T) {
	h := &Host{}
	h.Tasks = rt.PoolTasks()
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	world, err := landTWorld(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		landTEnd(h, world)
	}()
	for _, id := range []string{"a", "b", "c"} {
		if err := landTWork(h, world, id, id, "work"); err != nil {
			t.Fatal(err)
		}
	}
	if err := landTPut(h, world.Base, "verdict-a", "checks still run"); err != nil {
		t.Fatal(err)
	}
	if err := landTPut(h, world.Base, "verdict-b", "rejected a review comment"); err != nil {
		t.Fatal(err)
	}
	v, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v != "landed:c back:b waiting:a undone:" {
		t.Fatal("assert failed: v != \"landed:c back:b waiting:a undone:\"")
	}
	v2, err := landTJob(world, "a")
	if err != nil {
		t.Fatal(err)
	}
	if v2.State != jobBuiltValue {
		t.Fatal("assert failed: v2.State != jobBuiltValue")
	}
	v3, err := landTJob(world, "b")
	if err != nil {
		t.Fatal(err)
	}
	if v3.Note != "a review comment" {
		t.Fatal("assert failed: v3.Note != \"a review comment\"")
	}
	if landTGet(h, world.Base, "merges") != "." {
		t.Fatal("assert failed: landTGet(h, world.Base, \"merges\") != \".\"")
	}
}

func Test_LandQueueTests_AJobBuiltOnALandedJobMergesTheTrunkWithoutFalseConflicts(t *testing.T) {
	h := &Host{}
	h.Tasks = rt.PoolTasks()
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	world, err := landTWorld(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		landTEnd(h, world)
	}()
	if err := landTStacked(h, world); err != nil {
		t.Fatal(err)
	}
	if err := landTPut(h, world.Base, "verdict-b", "conflicts"); err != nil {
		t.Fatal(err)
	}
	v, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v != "landed: back: waiting:b undone:" {
		t.Fatal("assert failed: v != \"landed: back: waiting:b undone:\"")
	}
	v2, err := landTJob(world, "b")
	if err != nil {
		t.Fatal(err)
	}
	if landTGet(h, v2.Worktree, "lines.txt") != "1\nthree\n3\n" {
		t.Fatal("assert failed: landTGet(h, v2.Worktree, \"lines.txt\") != \"1\\nthree\\n3\\n\"")
	}
	v3, err := landTHasTrunk(h, world, "b")
	if err != nil {
		t.Fatal(err)
	}
	if !v3 {
		t.Fatal("assert failed: !v3")
	}
	landTDrop(h, world, "verdict-b")
	v4, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "landed:b back: waiting: undone:" {
		t.Fatal("assert failed: v4 != \"landed:b back: waiting: undone:\"")
	}
}

func Test_LandQueueTests_ARealConflictOnTopOfALandedJobLeavesTheWorktreeAlone(t *testing.T) {
	h := &Host{}
	h.Tasks = rt.PoolTasks()
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	world, err := landTWorld(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		landTEnd(h, world)
	}()
	if err := landTStacked(h, world); err != nil {
		t.Fatal(err)
	}
	if err := landTOther(h, world, "lines.txt", "1\ntheirs\n3\n"); err != nil {
		t.Fatal(err)
	}
	v, err := landTJob(world, "b")
	if err != nil {
		t.Fatal(err)
	}
	worktree := v.Worktree
	before, err := landTRun(h, worktree, []string{"rev-parse", "HEAD"})
	if err != nil {
		t.Fatal(err)
	}
	if err := landTPut(h, world.Base, "verdict-b", "conflicts"); err != nil {
		t.Fatal(err)
	}
	v2, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "landed: back:b waiting: undone:" {
		t.Fatal("assert failed: v2 != \"landed: back:b waiting: undone:\"")
	}
	v3, err := landTJob(world, "b")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v3.Note, "in lines.txt") {
		t.Fatal("assert failed: !strings.Contains(v3.Note, \"in lines.txt\")")
	}
	v4, err := landTRun(h, worktree, []string{"rev-parse", "HEAD"})
	if err != nil {
		t.Fatal(err)
	}
	if v4 != before {
		t.Fatal("assert failed: v4 != before")
	}
	if landTGet(h, worktree, "lines.txt") != "1\nthree\n3\n" {
		t.Fatal("assert failed: landTGet(h, worktree, \"lines.txt\") != \"1\\nthree\\n3\\n\"")
	}
	v5, err := landTRun(h, worktree, []string{"status", "--porcelain"})
	if err != nil {
		t.Fatal(err)
	}
	if v5 != "" {
		t.Fatal("assert failed: v5 != \"\"")
	}
}

func Test_LandQueueTests_AChainOfTwoLandedJobsIsMergedAround(t *testing.T) {
	h := &Host{}
	h.Tasks = rt.PoolTasks()
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	world, err := landTWorld(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		landTEnd(h, world)
	}()
	if err := landTStackBase(h, world, []string{"a", "b", "c"}); err != nil {
		t.Fatal(err)
	}
	if err := landTFinish(h, world, "b", "b", "work"); err != nil {
		t.Fatal(err)
	}
	if err := landTStack(h, world, "c", "b"); err != nil {
		t.Fatal(err)
	}
	if err := landTFinish(h, world, "c", "lines.txt", "1\nthree\n3\n"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"b", "c"} {
		if err := landTPut(h, world.Base, "verdict-"+id, "checks run"); err != nil {
			t.Fatal(err)
		}
	}
	v, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(v, "landed:a back: ") {
		t.Fatal("assert failed: !strings.HasPrefix(v, \"landed:a back: \")")
	}
	landTDrop(h, world, "verdict-b")
	v2, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(v2, "landed:b back: ") {
		t.Fatal("assert failed: !strings.HasPrefix(v2, \"landed:b back: \")")
	}
	if err := landTPut(h, world.Base, "verdict-c", "conflicts"); err != nil {
		t.Fatal(err)
	}
	v3, err := landTPass(h, world)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "landed: back: waiting:c undone:" {
		t.Fatal("assert failed: v3 != \"landed: back: waiting:c undone:\"")
	}
	v4, err := landTHasTrunk(h, world, "c")
	if err != nil {
		t.Fatal(err)
	}
	if !v4 {
		t.Fatal("assert failed: !v4")
	}
	v5, err := landTJob(world, "c")
	if err != nil {
		t.Fatal(err)
	}
	worktree := v5.Worktree
	if !(landTGet(h, worktree, "lines.txt") == "1\nthree\n3\n" && landTGet(h, worktree, "b") == "work") {
		t.Fatal("assert failed: !(landTGet(h, worktree, \"lines.txt\") == \"1\\nthree\\n3\\n\" && landTGet(h, worktree, \"b\") == \"work\")")
	}
}

func Test_LandQueueTests_OnlyOneMergeQueueRunsForARepository(t *testing.T) {
	h := &Host{}
	h.Tasks = rt.PoolTasks()
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	world, err := landTWorld(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		landTEnd(h, world)
	}()
	first, err := landLock(h, world.Main)
	if err != nil {
		t.Fatal(err)
	}
	subject := rt.Try(landLock(h, world.Main))
	if subject.Err == nil {
		landUnlock(h, subject.Value)
		if !false {
			t.Fatal("assert failed: !false")
		}
	} else if subject.Err != nil {
		if failure, ok := subject.Err.(DbError); ok && failure.Message != "another merge queue already runs for this repository" {
			t.Fatal("assert failed: failure.Message != \"another merge queue already runs for this repository\"")
		}
	}
	landUnlock(h, first)
	v, err := landLock(h, world.Main)
	if err != nil {
		t.Fatal(err)
	}
	landUnlock(h, v)
}
