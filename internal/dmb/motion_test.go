package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_Motion_MotionPreservesCommentLinesAndDistinguishesRemotionFromOrdinaryWebComponents(t *testing.T) {
	motion, rows := motionScanFile("src/Intro.tsx", `import { useCurrentFrame } from 'remotion';
/* Math.random()
 Date.now() */
Math.random() + Date.now(); // Date.now()
setInterval(run,10);
useFrame((state,delta) => {})
transition: 'all'
`)
	if !(motion && len(rows) == 5) {
		t.Fatal("assert failed: !(motion && len(rows) == 5)")
	}
	if !(rows[0].Rule == "motion-nondeterministic-random" && rows[0].Line == 4) {
		t.Fatal("assert failed: !(rows[0].Rule == \"motion-nondeterministic-random\" && rows[0].Line == 4)")
	}
	if !(rows[1].Rule == "motion-wall-clock-time" && rows[2].Rule == "motion-timer-or-raf-loop") {
		t.Fatal("assert failed: !(rows[1].Rule == \"motion-wall-clock-time\" && rows[2].Rule == \"motion-timer-or-raf-loop\")")
	}
	if !(rows[3].Rule == "motion-unbaked-physics-delta" && rows[4].Rule == "motion-css-transition-in-remotion") {
		t.Fatal("assert failed: !(rows[3].Rule == \"motion-unbaked-physics-delta\" && rows[4].Rule == \"motion-css-transition-in-remotion\")")
	}
	if !(!motionCSS("transition: 'none'") && !motionDelta("useFrame((state, _delta) => {})")) {
		t.Fatal("assert failed: !(!motionCSS(\"transition: 'none'\") && !motionDelta(\"useFrame((state, _delta) => {})\"))")
	}
	web, empty := motionScanFile("src/Card.tsx", "// useCurrentFrame()\nMath.random(); Date.now();")
	if !(!web && len(empty) == 0) {
		t.Fatal("assert failed: !(!web && len(empty) == 0)")
	}
	if motionIsGraphics("src\\__tests__\\Intro.tsx", "useCurrentFrame()") {
		t.Fatal("assert failed: motionIsGraphics(\"src\\\\__tests__\\\\Intro.tsx\", \"useCurrentFrame()\")")
	}
	if gateCSource("url(https://a) /*ab*/ //xyz\n'//a'", true, false) != "url(https://a)        \n'//a'" {
		t.Fatal("assert failed: gateCSource(\"url(https://a) /*ab*/ //xyz\\n'//a'\", true, false) != \"url(https://a)        \\n'//a'\"")
	}
}

func Test_Motion_MotionHonorsExplicitFileListsOptionalP1BlockingAndStoryboardAlternatives(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Stdio = sys.NullStdio()
	h.Tasks = rt.Tasks(1)
	if err := h.Fs.MakeDirAll("/repo/compositions"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/compositions/Intro.tsx", "setTimeout(render,100)"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/compositions/bad.js", "Math.random()"); err != nil {
		t.Fatal(err)
	}
	cfg, err := motionArgs([]string{"scan", "--root", "/repo", "--files", "compositions/Intro.tsx", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	if !(len(motionTargets(h, cfg)) == 1 && !motionHasStoryboard(h, cfg.Root)) {
		t.Fatal("assert failed: !(len(motionTargets(h, cfg)) == 1 && !motionHasStoryboard(h, cfg.Root))")
	}
	v, err := motionScan(h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if v != 0 {
		t.Fatal("assert failed: v != 0")
	}
	cfg.Strict = true
	v2, err := motionScan(h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 1 {
		t.Fatal("assert failed: v2 != 1")
	}
	if err := h.Fs.WriteText("/repo/MOTION_SPEC.md", "plan"); err != nil {
		t.Fatal(err)
	}
	if !motionHasStoryboard(h, cfg.Root) {
		t.Fatal("assert failed: !motionHasStoryboard(h, cfg.Root)")
	}
	v3, err := motionScan(h, MotionArgs{Root: "/repo"})
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 1 {
		t.Fatal("assert failed: v3 != 1")
	}
}

func Test_Motion_MotionInitCopiesTheStoryboardPreservesEditsAndAcceptsExplicitReplacement(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	h.Fs = sys.NewMemFs()
	h.Stdio = sys.NullStdio()
	h.Tasks = rt.Tasks(1)
	h.Env.Set("PLUGIN_ROOT", "/plugin")
	dir := "/plugin/skills/motion-graphics/assets/templates"
	if err := h.Fs.MakeDirAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(dir+"/STORYBOARD.md", "template\n"); err != nil {
		t.Fatal(err)
	}
	v, err := motionCLI(h, []string{"init", "--root", "/repo", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	if v != 0 {
		t.Fatal("assert failed: v != 0")
	}
	v2, err := h.Fs.ReadText("/repo/STORYBOARD.md")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "template\n" {
		t.Fatal("assert failed: v2 != \"template\\n\"")
	}
	if err := h.Fs.WriteText("/repo/STORYBOARD.md", "edited"); err != nil {
		t.Fatal(err)
	}
	v3, err := motionCLI(h, []string{"init", "--root", "/repo"})
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 0 {
		t.Fatal("assert failed: v3 != 0")
	}
	v4, err := h.Fs.ReadText("/repo/STORYBOARD.md")
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "edited" {
		t.Fatal("assert failed: v4 != \"edited\"")
	}
	v5, err := motionCLI(h, []string{"init", "--root", "/repo", "--overwrite"})
	if err != nil {
		t.Fatal(err)
	}
	if v5 != 0 {
		t.Fatal("assert failed: v5 != 0")
	}
	v6, err := h.Fs.ReadText("/repo/STORYBOARD.md")
	if err != nil {
		t.Fatal(err)
	}
	if v6 != "template\n" {
		t.Fatal("assert failed: v6 != \"template\\n\"")
	}
	v7, err := motionCLI(h, []string{"--files", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	if v7 != 2 {
		t.Fatal("assert failed: v7 != 2")
	}
	v8, err := motionCLI(h, []string{"scan", "a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if v8 != 2 {
		t.Fatal("assert failed: v8 != 2")
	}
}
