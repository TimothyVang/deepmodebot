package dmb

import (
	"encoding/hex"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Emit the URL inventory and its canonical digest without fetching images.
func ytThumbManifest(id string) jsonx.Value {
	urls := ytThumbnails(id)
	keys := ompKeys(urls)
	var files []jsonx.Value
	for _, kind := range keys {
		url := boardDisplay(urls, kind, "")
		parts := rt.Split(url, "/")
		filename, ok := rt.Pop(&parts)
		if !ok {
			filename = "thumb.jpg"
		}
		files = append(files, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "kind", B: cockpitStr(kind)}, rt.Tuple2[string, jsonx.Value]{A: "file", B: cockpitStr(id + "/" + filename)}, rt.Tuple2[string, jsonx.Value]{A: "url", B: cockpitStr(url)}}))
	}
	entries := tourRows(files)
	digest := hex.EncodeToString(rt.SHA256([]byte(orderedJSON(entries))))
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr(id)}, rt.Tuple2[string, jsonx.Value]{A: "thumbnails", B: urls}, rt.Tuple2[string, jsonx.Value]{A: "files", B: entries}, rt.Tuple2[string, jsonx.Value]{A: "manifest_sha256", B: cockpitStr(digest)}})
}

func ytEnrichThumbs(h *Host, target, out string) (jsonx.Value, error) {
	if rt.Trim(out) == "" {
		return jsonx.Value{}, YtError{Message: "thumbs requires non-empty --out-dir", Blocked: jsonx.Value{}}
	}
	id, err := ytEnrichID(target)
	if err != nil {
		return jsonx.Value{}, err
	}
	dest, err := workflowInside(h, out, id)
	if err != nil {
		failure := err.(UsageError)
		return jsonx.Value{}, YtError{Message: "failed creating " + nativeJoin(out, id) + ": " + failure.Message, Blocked: jsonx.Value{}}
	}
	if err := h.Fs.MakeDirAll(dest); err != nil {
		failure := err.(sys.IoError)
		return jsonx.Value{}, YtError{Message: "failed creating " + dest + ": " + gateMapError(failure.Kind), Blocked: jsonx.Value{}}
	}
	manifest := ytThumbManifest(id)
	path := nativeJoin(dest, "thumbs_manifest.json")
	if err := boardReplace(h, path, prettyJSON(orderedJSON(manifest)), 384); err != nil {
		failure := err.(sys.IoError)
		return jsonx.Value{}, YtError{Message: "failed writing thumbs_manifest.json: " + gateMapError(failure.Kind), Blocked: jsonx.Value{}}
	}
	return manifest, nil
}
