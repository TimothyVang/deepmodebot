package dmb

import (
	"slices"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_RulesWatchNotify_RulesWatchOrcaPreservesHumanCommentsAndClearsOnlyItsOwn(t *testing.T) {
	if len(watchOrcaArgs("1", "my note", "notice", true, false)) != 0 {
		t.Fatal("assert failed: len(watchOrcaArgs(\"1\", \"my note\", \"notice\", true, false)) != 0")
	}
	if !slices.Contains(watchOrcaArgs("1", "my note", "notice", true, true), "--unread") {
		t.Fatal("assert failed: !slices.Contains(watchOrcaArgs(\"1\", \"my note\", \"notice\", true, true), \"--unread\")")
	}
	if slices.Contains(watchOrcaArgs("1", "my note", "notice", true, true), "--comment") {
		t.Fatal("assert failed: slices.Contains(watchOrcaArgs(\"1\", \"my note\", \"notice\", true, true), \"--comment\")")
	}
	if !slices.Contains(watchOrcaArgs("1", watchOrcaPrefix+" old", "", false, false), "--comment") {
		t.Fatal("assert failed: !slices.Contains(watchOrcaArgs(\"1\", watchOrcaPrefix + \" old\", \"\", false, false), \"--comment\")")
	}
}

func Test_RulesWatchNotify_RulesWatchBlockedNotificationsLogEachEventButThrottleIdenticalReasons(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Process = sys.TestProcess()
	h.Clock = sys.FixedClock()
	h.Env.Set("HOME", "/home")
	h.Env.Set("USERPROFILE", "/home")
	h.Env.Set("DEEPMODEBOT_NOTIFY_SINK", "/home/log")
	if err := h.Fs.MakeDirAll("/home"); err != nil {
		t.Fatal(err)
	}
	reason := "deepmodebot rule approval: Review this. Extra details."
	rulesNotifyBlocked(h, reason, "/repo")
	if !watchObject(h, watchLocal(h, "rules-watch-state.json")).Has("blocked") {
		t.Fatal("assert failed: !watchObject(h, watchLocal(h, \"rules-watch-state.json\")).Has(\"blocked\")")
	}
	rulesNotifyBlocked(h, reason, "/repo")
	v, err := h.Fs.ReadText("/home/log")
	if err != nil {
		t.Fatal(err)
	}
	one, err := jsonx.Parse(rt.Trim(v))
	if err != nil {
		t.Fatal(err)
	}
	if !(watchString(one, "channel") == "toast" && watchString(one, "body") == "Review this") {
		t.Fatal("assert failed: !(watchString(one, \"channel\") == \"toast\" && watchString(one, \"body\") == \"Review this\")")
	}
	v2, err := h.Fs.ReadText(watchLocal(h, "rules-watch.log"))
	if err != nil {
		t.Fatal(err)
	}
	if len(rt.Split(rt.Trim(v2), "\n")) != 2 {
		t.Fatal("assert failed: len(rt.Split(rt.Trim(v2), \"\\n\")) != 2")
	}
}
