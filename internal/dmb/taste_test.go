package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_Taste_TasteInitInstallsApprovedPreferencesAndEnforcesOverwriteProtection(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	h.Stdio = sys.NullStdio()
	v, err := tasteCLI(h, []string{"init", "--root", "/studio", "--web-preset", "topo", "--mobile-pattern", "thumb-rail", "--accent", "#aabbcc", "--approved-on", "2026-04-01", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	if v != 0 {
		t.Fatal("assert failed: v != 0")
	}
	text, err := h.Fs.ReadText("/studio/TASTE.md")
	if err != nil {
		t.Fatal(err)
	}
	if !(strings.Contains(text, "studio pairs LANDO TOPO") && strings.Contains(text, "Persuade / Flagship")) {
		t.Fatal("assert failed: !(strings.Contains(text, \"studio pairs LANDO TOPO\") && strings.Contains(text, \"Persuade / Flagship\"))")
	}
	if !(strings.Contains(text, "thumb-rail") && strings.Contains(text, "#aabbcc") && strings.Contains(text, "2026-04-01")) {
		t.Fatal("assert failed: !(strings.Contains(text, \"thumb-rail\") && strings.Contains(text, \"#aabbcc\") && strings.Contains(text, \"2026-04-01\"))")
	}
	if strings.Contains(text, "__ACCENT__") {
		t.Fatal("assert failed: strings.Contains(text, \"__ACCENT__\")")
	}
	v2, err := h.Fs.ReadText("/studio/UX_RULES.md")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != tasteUx {
		t.Fatal("assert failed: v2 != tasteUx")
	}
	v3, err := tasteCLI(h, []string{"check", "--root", "/studio"})
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 0 {
		t.Fatal("assert failed: v3 != 0")
	}
	v4, err := tasteCLI(h, []string{"--root", "/studio"})
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 1 {
		t.Fatal("assert failed: v4 != 1")
	}
	v5, err := h.Fs.ReadText("/studio/TASTE.md")
	if err != nil {
		t.Fatal(err)
	}
	if v5 != text {
		t.Fatal("assert failed: v5 != text")
	}
	v6, err := tasteCLI(h, []string{"--root", "/studio", "--force", "--no-ux-rules"})
	if err != nil {
		t.Fatal(err)
	}
	if v6 != 0 {
		t.Fatal("assert failed: v6 != 0")
	}
	v7, err := h.Fs.ReadText("/studio/TASTE.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v7, "OPAL HARDWARE") {
		t.Fatal("assert failed: !strings.Contains(v7, \"OPAL HARDWARE\")")
	}
}

func Test_Taste_TasteInitChecksFallbackPathsMissingRulesAndMalformedPreferences(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	h.Stdio = sys.NullStdio()
	if len(checkTaste(h, "/missing")) != 2 {
		t.Fatal("assert failed: len(checkTaste(h, \"/missing\")) != 2")
	}
	if err := h.Fs.MakeDirAll("/app/docs"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/app/docs/TASTE.md", "<YYYY-MM-DD> <project-name>"); err != nil {
		t.Fatal(err)
	}
	if len(checkTaste(h, "/app")) != 4 {
		t.Fatal("assert failed: len(checkTaste(h, \"/app\")) != 4")
	}
	if err := h.Fs.WriteText("/app/docs/TASTE.md", "Web 1440 Mobile 390"); err != nil {
		t.Fatal(err)
	}
	v, err := tasteCLI(h, []string{"check", "--root", "/app", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	if err := h.Fs.WriteText("/app/docs/UX_RULES.md", "custom"); err != nil {
		t.Fatal(err)
	}
	if len(checkTaste(h, "/app")) != 0 {
		t.Fatal("assert failed: len(checkTaste(h, \"/app\")) != 0")
	}
	v2, err := tasteCLI(h, []string{"--root", "/app", "--mobile-pattern", "wrong"})
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 2 {
		t.Fatal("assert failed: v2 != 2")
	}
	v3, err := tasteCLI(h, []string{"--web-preset"})
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 2 {
		t.Fatal("assert failed: v3 != 2")
	}
	v4, err := tasteCLI(h, []string{"--list-presets", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 0 {
		t.Fatal("assert failed: v4 != 0")
	}
	if !(strings.Contains(tasteList(true), "atmospheric") && strings.Contains(tasteList(false), "sheet-drawer")) {
		t.Fatal("assert failed: !(strings.Contains(tasteList(true), \"atmospheric\") && strings.Contains(tasteList(false), \"sheet-drawer\"))")
	}
}
