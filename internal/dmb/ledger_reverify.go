package dmb

import (
	"encoding/hex"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Reject the whole value on any non-string member. Dropping a malformed entry
// could turn a partial set of renders into apparently valid judge evidence.
func ledgerStrMap(raw string) *rt.Map[string, string] {
	v, err := jsonx.Decode[rt.Map[string, string]](raw)
	if err != nil {
		return nil
	}
	return new(v)
}

func ledgerRequiredSigner(code bool, producers []string, keys rt.Map[string, string]) string {
	if !code && slices.Contains(producers, "dgx-spark") {
		return "dgx-spark"
	}
	if keys.Has("loop-supervisor") {
		return "loop-supervisor"
	}
	if keys.Has("supervisor") {
		return "supervisor"
	}
	return ""
}

func ledgerJudgeKey(ctx LedgerContext, code bool, signer string) string {
	required := ledgerRequiredSigner(code, ctx.Producers, ctx.Keys)
	if !(required == "") {
		if signer != required {
			return ""
		}
	} else if signer == "" || !(len(ctx.Producers) == 0) && !slices.Contains(ctx.Producers, signer) {
		return ""
	}
	v, _ := ctx.Keys.Get(signer)
	return v
}

func ledgerRenderNames(h *Host, ctx LedgerContext, artifact string, renders rt.Map[string, string]) []string {
	suffix := cqExt(artifact)
	mesh := artifact != codeDiffSentinel && !(suffix == "") && slices.Contains(meshN3dExts, suffix[1:])
	paths := slices.Clone(renders.Keys())
	rt.Sort(paths)
	var names []string
	for _, path := range paths {
		state := strings.HasPrefix(path, "state:")
		if mesh && (!state || !strings.Contains(path, "/owned_")) {
			return []string{}
		}
		_, sha, err := ledgerHashStateOrRepoFile(h, ctx.Root, ctx.Sdir, path)
		if err != nil {
			return []string{}
		}
		v, ok := renders.Get(path)
		if !ok {
			return []string{}
		}
		if sha != v {
			return []string{}
		}
		if state {
			v2, v3 := rt.FindLast(path, "/")
			if result := rt.TryOK(v2, v3, rt.NotFound{}); result.Err == nil {
				names = append(names, path[result.Value+1:])
				continue
			}
		}
		names = append(names, path)
	}
	return names
}

func ledgerComparedRefs(raw string, refs rt.Map[string, string]) bool {
	if refs.Len() == 0 {
		return true
	}
	found := ledgerStrMap(raw)
	if found == nil {
		return false
	}
	return ledgerIncludes(*found, refs)
}

// Recheck live files, sealed transcript, reference set and signature. The
// stored approval alone does not establish any of these properties.
func ledgerReverify(h *Host, ctx LedgerContext, judge LedgerJudge, liveSha string) bool {
	if judge.ArtifactSha256 != liveSha || judge.Verdict != "approve" || judge.OpenP0P1 > 0 || judge.IsShortcut != 0 {
		return false
	}
	path, transcriptSha, err := ledgerHashStateOrRepoFile(h, ctx.Root, ctx.Sdir, judge.TranscriptPath)
	if err != nil {
		return false
	}
	if transcriptSha != judge.TranscriptSha256 {
		return false
	}
	transcript, err := h.Fs.ReadText(path)
	if err != nil {
		return false
	}
	// Bind the parsed bytes to the digest even if the file changed after hashing.
	if hex.EncodeToString(rt.SHA256([]byte(transcript))) != transcriptSha {
		return false
	}
	found := ledgerStrMap(judge.RendersJSON)
	if found == nil {
		return false
	}
	names := ledgerRenderNames(h, ctx, judge.ArtifactPath, *found)
	if len(names) == 0 {
		return false
	}
	var model string
	if judge.JudgeModel == "" {
		model = "@smol"
	} else {
		model = judge.JudgeModel
	}
	reply, _, err := ledgerParseSealedNdjson(transcript, model)
	if err != nil {
		return false
	}
	code := judge.ArtifactPath == codeDiffSentinel
	var refs []string
	if code || ctx.Refs.Len() == 0 {
		refs = []string{"contract:goal"}
	} else {
		refs = slices.Clone(ctx.Refs.Keys())
	}
	rt.Sort(refs)
	parsed, err := ledgerValidateJudgeJSON(reply, liveSha, refs, names)
	if err != nil {
		return false
	}
	if parsed.Verdict != "approve" {
		return false
	}
	key := ledgerJudgeKey(ctx, code, judge.VerdictSigner)
	signature := rt.Trim(judge.VerdictSig)
	if key == "" || signature == "" {
		return false
	}
	payload := ledgerVerdictPayload(ctx.Slug, liveSha, transcriptSha, *found, ctx.Refs, "approve")
	if !ledgerVerify(key, payload, signature) {
		return false
	}
	return code || ledgerComparedRefs(judge.ComparedRefsJSON, ctx.Refs)
}
