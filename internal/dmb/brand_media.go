package dmb

import (
	"encoding/hex"
	"math"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const roleSky string = "#38bdf8"

const roleAuthor string = "#f08a5d"

const roleReviewer string = "#34d399"

const roleAmber string = "#fbbf24"

const roleRose string = "#fb7185"

const roleMerged string = "#8957e5"

func brandMix(a, b string, tValue float64) string {
	ca := brandRgb(a)
	cb := brandRgb(b)
	var bytesValue []byte
	for i := range 3 {
		x := float64(int(ca[i]))
		y := float64(int(cb[i]))
		bytesValue = append(bytesValue, byte(int(math.Round(x+(y-x)*tValue))))
	}
	return "#" + hex.EncodeToString(bytesValue)
}

func brandEscape(s string) string {
	return rt.Replace(rt.Replace(rt.Replace(rt.Replace(rt.Replace(s, "&", "&amp;"), "<", "&lt;"), ">", "&gt;"), "\"", "&quot;"), "'", "&#x27;")
}

func brandSvg(c BrandColors, w, hValue int, title string, desc, body string) string {
	edge := brandMix(c.Surface, c.Muted, 0.13)
	return `<svg xmlns="http://www.w3.org/2000/svg" width="` + strconv.Itoa(w) + "\" height=\"" + strconv.Itoa(hValue) + "\" viewBox=\"0 0 " + strconv.Itoa(w) + " " + strconv.Itoa(hValue) + "\" role=\"img\" aria-labelledby=\"t d\">\n<title id=\"t\">" + brandEscape(title) + "</title>\n<desc id=\"d\">" + brandEscape(desc) + "</desc>\n<rect x=\"1\" y=\"1\" width=\"" + strconv.Itoa(w-2) + "\" height=\"" + strconv.Itoa(hValue-2) + `" rx="24" fill="` + c.Background + "\" stroke=\"" + edge + "\" stroke-width=\"2\"/>\n" + body + "\n</svg>\n"
}

func brandMedia(h *Host, brand BrandSpec, root string, ownRun bool) ([]string, error) {
	images := devJoin(root, "docs/images")
	v, _ := inside(h, images, root)
	if !v || cqSymlink(h, images) || cqSymlink(h, devJoin(root, "docs")) {
		return nil, DbError{Message: "refusing to write outside project: " + images}
	}
	if err := h.Fs.MakeDirAll(images); err != nil {
		failure := err.(sys.IoError)
		return nil, DbError{Message: "failed creating " + images + ": " + gateMapError(failure.Kind)}
	}
	c := brand.Colors
	panelEdge := brandMix(c.Surface, c.Muted, 0.22)
	slug := brand.Slug
	trigger := brand.BotTrigger
	login := brandEscape(slug + "-<login>")
	specs := []rt.Tuple6[string, int, int, string, string, string]{rt.Tuple6[string, int, int, string, string, string]{A: "how-it-works.svg", B: 1200, C: 650, D: "How the " + slug + " bots work", E: "A private GitHub App named " + slug + "-<login> posts to PR and issue threads.", F: strings.Join([]string{`<text x="40" y="58" font-family="sans-serif" font-size="26" font-weight="700" fill="` + c.Text + "\">How the bots work</text>\n", `<rect x="50" y="160" width="320" height="100" rx="14" fill="` + c.Surface + "\" stroke=\"" + panelEdge + "\"/>\n", `<text x="70" y="196" font-family="sans-serif" font-size="17" font-weight="600" fill="` + c.Text + "\">Your private GitHub App (" + login + ")</text>\n", `<rect x="520" y="160" width="320" height="100" rx="14" fill="` + c.Surface + "\" stroke=\"" + roleSky + "\"/>\n", `<text x="540" y="196" font-family="sans-serif" font-size="17" font-weight="600" fill="` + c.Text + "\">~/.config/" + brandEscape(slug) + "/ · coordinator gates</text>"}, "")}, rt.Tuple6[string, int, int, string, string, string]{A: "pr-conversation.svg", B: 1200, C: 940, D: "The " + slug + " PR conversation", E: "Kickoff, review, fix loop, three-verifier panel, and deterministic merge gate.", F: strings.Join([]string{`<text x="40" y="58" font-family="sans-serif" font-size="26" font-weight="700" fill="` + c.Text + "\">A PR, talked out by bots</text>\n", `<rect x="40" y="120" width="240" height="60" rx="14" fill="` + c.Surface + "\" stroke=\"" + roleAuthor + "\"/>\n", `<text x="160" y="156" text-anchor="middle" font-family="sans-serif" font-size="16" fill="` + c.Text + "\">Author</text>\n", `<rect x="320" y="120" width="240" height="60" rx="14" fill="` + c.Surface + "\" stroke=\"" + roleReviewer + "\"/>\n", `<text x="440" y="156" text-anchor="middle" font-family="sans-serif" font-size="16" fill="` + c.Text + "\">Reviewer</text>\n", `<rect x="600" y="120" width="240" height="60" rx="14" fill="` + c.Surface + "\" stroke=\"" + roleAmber + "\"/>\n", `<text x="720" y="156" text-anchor="middle" font-family="sans-serif" font-size="16" fill="` + c.Text + "\">Verifiers x3</text>\n", `<rect x="880" y="120" width="240" height="60" rx="14" fill="` + roleMerged + "\"/>\n", `<text x="1000" y="156" text-anchor="middle" font-family="sans-serif" font-size="16" font-weight="700" fill="#ffffff">Merged</text>`}, "")}, rt.Tuple6[string, int, int, string, string, string]{A: "issue-flow.svg", B: 1200, C: 630, D: "The " + slug + " issue conversation", E: "Trigger " + trigger + ", plan, critique, answer, branch " + slug + "/issue-<n>, and merge.", F: strings.Join([]string{`<text x="40" y="58" font-family="sans-serif" font-size="26" font-weight="700" fill="` + c.Text + "\">An issue, from report to merged PR</text>\n", `<rect x="40" y="150" width="300" height="104" rx="14" fill="` + c.Surface + "\" stroke=\"" + panelEdge + "\"/>\n", `<text x="60" y="196" font-family="sans-serif" font-size="17" fill="` + c.Text + "\">Trigger: " + brandEscape(trigger) + "</text>\n", `<rect x="380" y="150" width="360" height="104" rx="14" fill="` + c.Surface + "\" stroke=\"" + roleRose + "\"/>\n", `<text x="400" y="196" font-family="sans-serif" font-size="17" fill="` + c.Text + "\">Branch: " + brandEscape(slug) + "/issue-&lt;n&gt;</text>"}, "")}}
	var paths []string
	for _, item := range specs {
		path := devJoin(images, item.A)
		if cqSymlink(h, path) {
			return nil, DbError{Message: "refusing symlink: " + path}
		}
		if err := setupWrite(h, path, brandSvg(c, item.B, item.C, item.D, item.E, item.F)); err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	png := devJoin(images, "og.png")
	if cqSymlink(h, png) {
		return nil, DbError{Message: "refusing symlink: " + png}
	}
	v2, err := brandPng(h, brand, png, ownRun)
	if err != nil {
		return nil, err
	}
	paths = append(paths, v2)
	return paths, nil
}
