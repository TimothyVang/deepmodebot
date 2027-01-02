package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func hookUIExempt(rel string) bool {
	dirs := compileRule("(?i)(?:^|/)(?:\\.scratch|\\.worktrees|tests?|__tests__|fixtures?|evals?|plugins/deepmodebot)(?:/|$)")
	return rel == "" || findRule(dirs, rel, 0) != nil
}

func hookDesignContractDenyReason(h *Host, root string, absTarget, displayTarget string, writtenLines int) *string {
	base, err := rt.FileNameIn(rt.HostFlavor(), absTarget)
	if err != nil {
		return nil
	}
	entry := compileRule(`(?i)^(?:index\.html?|index\.astro|page\.[jt]sx|app\.[jt]sx|\+page\.svelte)$`)
	if findRule(entry, base, 0) == nil {
		return nil
	}
	exists, _ := h.Fs.Exists(absTarget)
	if exists && writtenLines < 30 {
		return nil
	}
	found := hookRelativeToRoot(h, root, absTarget)
	if found == nil {
		return nil
	}
	rel := *found
	if hookUIExempt(rel) {
		return nil
	}
	if loopAuditAny(h, root, []string{"TASTE.md", ".deepmodebot/taste.md", "docs/TASTE.md", "DESIGN.md", ".deepmodebot/design.md", "docs/DESIGN.md"}) {
		return nil
	}
	var action string
	if exists {
		action = "rewriting"
	} else {
		action = "creating"
	}
	return new("deepmodebot frontend-ui taste/art-direction guard: finalize Web (1440x900) + Mobile (390x844) UI/UX preferences and write TASTE.md (+ UX_RULES.md via `dmb gate taste-init`) or DESIGN.md before " + action + " frontend entry page " + displayTarget + ". Commit mode (Operate vs Persuade/Awwwards), 1-sentence POV, locked Web+Mobile tokens/nav, loaded font pairing, layout bands, single motion verb, and banned-slop list first.")
}

func hookHasMotionImports(text string) bool {
	return uiAny(text, []string{"from 'remotion'", "from \"remotion\"", "@remotion/", "useCurrentFrame(", "@react-three/rapier", "@react-three/postprocessing", "p5.brush", "pixelfx", "hyperframes", "boilSeed("})
}

func hookDirHasMotionProjectMarker(h *Host, dir string) bool {
	if loopAuditAny(h, dir, []string{"remotion.config.ts", "remotion.config.js", "remotion.config.mjs", "hyperframes.config.ts", "hyperframes.config.js"}) {
		return true
	}
	text, err := h.Fs.ReadText(nativeJoin(dir, "package.json"))
	if err != nil {
		return false
	}
	return uiAny(text, []string{"\"remotion\"", "\"@remotion/", "\"hyperframes\"", "\"p5.brush\"", "\"pixelfx\""})
}

func hookRepoHasMotionProjectMarker(h *Host, root, absTarget string) bool {
	key, err := normCompareKey(h, root)
	if err != nil {
		return false
	}
	dir, err := rt.ParentPathIn(rt.HostFlavor(), absTarget)
	if err != nil {
		dir = root
	}
	v, err := realPath(h, dir)
	if err != nil {
		v = root
	}
	dir = v
	for {
		v2, _ := inside(h, dir, root)
		if !v2 {
			break
		}
		if hookDirHasMotionProjectMarker(h, dir) {
			return true
		}
		v3, _ := normCompareKey(h, dir)
		if v3 == key {
			return false
		}
		up, err := rt.ParentPathIn(rt.HostFlavor(), dir)
		if err != nil {
			break
		}
		if up == dir || up == "" {
			break
		}
		dir = up
	}
	return hookDirHasMotionProjectMarker(h, root)
}

func hookIsMotionCompositionTarget(h *Host, root string, absTarget, rel string, imports bool) bool {
	if !ciIn([]string{"ts", "tsx", "js", "jsx", "mjs", "cjs"}, loopScanExt(rel)) {
		return false
	}
	if imports {
		return true
	}
	low := rt.AsciiLower(rt.Replace(rel, "\\", "/"))
	path := "/" + low
	motion := uiAny(path, []string{"/remotion/", "/compositions/", "/src/scenes/"}) || strings.HasSuffix(path, "/root.tsx")
	return motion && hookRepoHasMotionProjectMarker(h, root, absTarget)
}

func hookMotionContractDenyReason(h *Host, root string, absTarget, displayTarget string, writtenLines int, writtenText string) *string {
	found := hookRelativeToRoot(h, root, absTarget)
	if found == nil {
		return nil
	}
	rel := *found
	if hookUIExempt(rel) {
		return nil
	}
	exists, _ := h.Fs.Exists(absTarget)
	if exists && writtenLines < 20 && !hookHasMotionImports(writtenText) {
		return nil
	}
	if !hookIsMotionCompositionTarget(h, root, absTarget, rel, hookHasMotionImports(writtenText)) {
		return nil
	}
	if loopAuditAny(h, root, []string{"STORYBOARD.md", "docs/STORYBOARD.md", ".deepmodebot/storyboard.md", "MOTION_SPEC.md", "docs/MOTION_SPEC.md", ".deepmodebot/motion-spec.md"}) {
		return nil
	}
	var action string
	if exists {
		action = "rewriting"
	} else {
		action = "creating"
	}
	return new("deepmodebot motion-graphics storyboard guard: load `skill://motion-graphics` and lock STORYBOARD.md (via `dmb gate motion init`) or MOTION_SPEC.md before " + action + " motion-graphics composition " + displayTarget + ". Commit logline, engine choice, color arc, explicit Banned list, BPM/beat map, and per-shot viewer reads first, then pass `dmb gate motion --fail-on-p1` and 3-zoom visual QA before shipping.")
}

func hookUIOrMotionContractDenyReason(h *Host, root string, absTarget, displayTarget string, writtenLines int, writtenText string) *string {
	design := hookDesignContractDenyReason(h, root, absTarget, displayTarget, writtenLines)
	if design != nil {
		return design
	}
	return hookMotionContractDenyReason(h, root, absTarget, displayTarget, writtenLines, writtenText)
}

func hookPolicyRequiresNoPython(h *Host, root string) bool {
	xml, err := h.Fs.ReadText(nativeJoin(root, ".deepmodebot/policy.xml"))
	if err != nil {
		return false
	}
	policy := compileRule(`(?i)<runtime\b[^>]*\bno-python\s*=\s*["'](?:true|1|yes)["']`)
	return findRule(policy, xml, 0) != nil
}

func hookIsRustOnlyPythonExempt(rel string) bool {
	path := rt.AsciiLower(rt.Replace(rel, "\\", "/"))
	start := 0
	for strings.HasPrefix(path[start:len(path)], "./") {
		start += 2
	}
	trimmed := path[start:len(path)]
	for _, prefixValue := range []string{"evals/", "docs/evidence/", "fixtures/", "test_fixtures/", "tests/fixtures/", ".scratch/"} {
		if strings.HasPrefix(trimmed, prefixValue) {
			return true
		}
	}
	return false
}

func hookIsPythonSourceFile(rel string) bool {
	low := rt.AsciiLower(rel)
	return strings.HasSuffix(low, ".py") || strings.HasSuffix(low, ".pyw") || strings.HasSuffix(low, ".pyi")
}

func hookRustOnlyNoPythonDenyReason(h *Host, root string, absTarget, displayTarget string) *string {
	if !hookPolicyRequiresNoPython(h, root) {
		return nil
	}
	found := hookRelativeToRoot(h, root, absTarget)
	if found == nil {
		return nil
	}
	rel := *found
	if !hookIsPythonSourceFile(rel) || hookIsRustOnlyPythonExempt(rel) {
		return nil
	}
	xml, _ := h.Fs.ReadText(nativeJoin(root, ".deepmodebot/policy.xml"))
	if policyGo(xml) {
		return new("deepmodebot go-only-no-python guard: Python runtime file `" + rel + "` (" + displayTarget + ") is blocked by the project policy. Implement runtime logic in Go under `cmd/` or `internal/`.")
	}
	return new("deepmodebot rust-only-no-python guard: creating or editing Python runtime file `" + rel + "` (" + displayTarget + ") is blocked because `.deepmodebot/policy.xml` declares `no-python=\"true\"` (Rust-only runtime policy). Implement runtime logic in Rust (`native/`) instead; only `evals/`, `docs/evidence/`, and `fixtures/` are exempt.")
}
