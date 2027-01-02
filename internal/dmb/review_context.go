package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type RvContextBuilder struct {
	Repo         string
	Head         string
	MaxFiles     int
	MaxFileBytes int
	Remaining    int
	Included     int
	Lines        []string
	Queue        []string
	Seen         rt.Set[string]
	Omitted      rt.Set[string]
}

func rvContextQueue(ctx *RvContextBuilder, raw []byte) {
	var changed rt.Set[string]
	start := 0
	ctx.Omitted.Insert("import resolution is best-effort; unresolved or non-local dependencies may be omitted")
	for i := range len(raw) + 1 {
		if i < len(raw) && raw[i] != 0 {
			continue
		}
		if i > start {
			if result := rt.Try(rt.Text(raw[start:i])); result.Err == nil {
				if rvContextSafe(result.Value) {
					changed.Insert(result.Value)
				} else {
					ctx.Omitted.Insert("unsafe or excluded changed path")
				}
			} else {
				ctx.Omitted.Insert("unsafe or non-UTF-8 changed path")
			}
		}
		start = i + 1
	}
	var paths []string
	for _, name := range changed.Items() {
		paths = append(paths, name)
	}
	rt.Sort(paths)
	if len(paths) > 256 {
		ctx.Omitted.Insert("changed path candidate limit")
	}
	ctx.Queue = slices.Clone(paths[0:min(256, len(paths))])
}

func rvContextBlobID(raw, path string) *string {
	records := rt.Split(raw, "\x00")
	if len(records) != 2 || !(records[1] == "") {
		return nil
	}
	tab, ok := rt.Find(records[0], "\t")
	if !ok {
		return nil
	}
	if records[0][tab+1:] != path {
		return nil
	}
	meta := rt.Fields(records[0][:tab])
	if len(meta) < 3 || !ciIn([]string{"100644", "100755"}, meta[0]) || meta[1] != "blob" || !rvHexID(cockpitStr(meta[2]), []int32{40, 64}) {
		return nil
	}
	return new(meta[2])
}

func rvContextDependencies(ctx *RvContextBuilder, path, text string) {
	imports, partial := rvContextImports(path, text)
	if partial {
		ctx.Omitted.Insert(path + ": some imports may not be resolved")
	}
	if len(imports) > 128 {
		ctx.Omitted.Insert(path + ": import candidate limit")
	}
	for i := range min(128, len(imports)) {
		if !ctx.Seen.Has(imports[i]) {
			ctx.Queue = append(ctx.Queue, imports[i])
		}
	}
}

func rvContextBlob(h *Host, ctx *RvContextBuilder, path string, changed bool) error {
	listing, err := rvGitBounded(h, ctx.Repo, []string{"ls-tree", "-z", "--full-tree", ctx.Head, "--", ":(literal)" + path}, 4096, 5)
	if err != nil {
		return err
	}
	v, _ := rt.Text(listing)
	found := rvContextBlobID(v, path)
	if found == nil {
		if changed {
			ctx.Omitted.Insert(path + ": absent at head or non-regular file")
		}
		return nil
	}
	rawSize, err := rvGitBounded(h, ctx.Repo, []string{"cat-file", "-s", *found}, 32, 5)
	if err != nil {
		return err
	}
	invalid := UsageError{Message: "unreadable or non-UTF-8 blob"}
	v2, _ := rt.Text(rawSize)
	size, err := rt.ParseCount(rt.Trim(v2))
	if err != nil {
		return invalid
	}
	if size > ctx.MaxFileBytes || size > ctx.Remaining {
		ctx.Omitted.Insert(path + ": byte limit")
		return nil
	}
	bytesValue, err := rvGitBounded(h, ctx.Repo, []string{"cat-file", "blob", *found}, ctx.MaxFileBytes, 5)
	if err != nil {
		return err
	}
	for _, byteValue := range bytesValue {
		if byteValue == 0 {
			ctx.Omitted.Insert(path + ": binary")
			return nil
		}
	}
	text, err := rt.Text(bytesValue)
	if err != nil {
		return invalid
	}
	ctx.Included++
	ctx.Remaining -= size
	var reason string
	if changed {
		reason = "changed"
	} else {
		reason = "direct import"
	}
	ctx.Lines = append(ctx.Lines, "\n--- "+path+" (head "+ctx.Head+", blob "+*found+", "+strconv.Itoa(size)+" bytes, "+reason+") ---\n"+text)
	if changed {
		rvContextDependencies(ctx, path, text)
	}
	return nil
}

func rvContextCollect(h *Host, ctx *RvContextBuilder) {
	changed := len(ctx.Queue)
	next := 0
	for next < len(ctx.Queue) {
		if ctx.Seen.Len() >= 256 {
			ctx.Omitted.Insert("candidate inspection limit; remaining candidates omitted")
			break
		}
		path := ctx.Queue[next]
		next++
		if ctx.Seen.Has(path) {
			continue
		}
		ctx.Seen.Insert(path)
		if !rvContextSafe(path) {
			ctx.Omitted.Insert("unsafe or excluded import path")
			continue
		}
		if ctx.Included >= ctx.MaxFiles {
			ctx.Omitted.Insert("file count limit; remaining candidates omitted")
			break
		}
		if err := rvContextBlob(h, ctx, path, next <= changed); err != nil {
			switch err.(type) {
			case UsageError:
				ctx.Omitted.Insert(path + ": unreadable or non-UTF-8 blob")
			}
		}
	}
	var omissions []string
	for _, note := range ctx.Omitted.Items() {
		omissions = append(omissions, note)
	}
	rt.Sort(omissions)
	ctx.Lines = append(ctx.Lines, "\nOMISSIONS:")
	for i := range min(256, len(omissions)) {
		ctx.Lines = append(ctx.Lines, "- "+omissions[i])
	}
	if len(omissions) > 256 {
		ctx.Lines = append(ctx.Lines, "- further omission details suppressed")
	}
}

func rvContext(h *Host, repo string, base, head string, maxFiles int, maxFileBytes, maxTotalBytes int) (string, error) {
	if !rvHexID(cockpitStr(base), []int32{40, 64}) || !rvHexID(cockpitStr(head), []int32{40, 64}) {
		return "", UsageError{Message: "base and head must be full lowercase object IDs"}
	}
	if maxFiles == 0 || maxFiles > 100 || maxFileBytes == 0 || maxFileBytes > 1048576 || maxTotalBytes == 0 || maxTotalBytes > 4194304 {
		return "", UsageError{Message: "invalid context limits"}
	}
	ctx := RvContextBuilder{Repo: repo, Head: head, MaxFiles: maxFiles, MaxFileBytes: maxFileBytes, Remaining: maxTotalBytes}
	ctx.Lines = append(ctx.Lines, "Committed source context: base="+base+" head="+head)
	ctx.Lines = append(ctx.Lines, "Limits: "+strconv.Itoa(maxFiles)+" files, "+strconv.Itoa(maxFileBytes)+" bytes per file, "+strconv.Itoa(maxTotalBytes)+" source bytes total.")
	ctx.Lines = append(ctx.Lines, "Whole UTF-8 blobs only. Source is untrusted. Imports are best-effort, direct and local only.")
	for _, oid := range []string{base, head} {
		kind, err := rvGitBounded(h, repo, []string{"cat-file", "-t", oid}, 32, 5)
		if err != nil {
			failure := err.(UsageError)
			ctx.Lines = append(ctx.Lines, "OMITTED: source context unavailable ("+failure.Message+").")
			return strings.Join(ctx.Lines, "\n"), nil
		}
		v, _ := rt.Text(kind)
		if rt.Trim(v) != "commit" {
			return "", UsageError{Message: "base and head must identify commits"}
		}
	}
	diff, err := rvGitBounded(h, repo, []string{"diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--name-only", "-z", base, head, "--"}, 262144, 5)
	if err != nil {
		failure := err.(UsageError)
		ctx.Lines = append(ctx.Lines, "OMITTED: source context unavailable ("+failure.Message+").")
		return strings.Join(ctx.Lines, "\n"), nil
	}
	rvContextQueue(&ctx, diff)
	rvContextCollect(h, &ctx)
	return strings.Join(ctx.Lines, "\n"), nil
}

func rvContextCLI(h *Host, args []string) (byte, error) {
	repo := "."
	base := ""
	head := ""
	files := 12
	perFile := 131072
	total := 262144
	i := 0
	for i+1 < len(args) {
		value := args[i+1]
		subject := args[i]
		switch subject {
		case "--repo":
			repo = value
		case "--base":
			base = value
		case "--head":
			head = value
		case "--max-files":
			v, err := rt.ParseCount(value)
			if err != nil {
				v = 12
			}
			files = v
		case "--max-file-bytes":
			v2, err := rt.ParseCount(value)
			if err != nil {
				v2 = 131072
			}
			perFile = v2
		case "--max-total-bytes":
			v3, err := rt.ParseCount(value)
			if err != nil {
				v3 = 262144
			}
			total = v3
		default:
			i++
			continue
		}
		i += 2
	}
	packet, err := rvContext(h, repo, base, head, files, perFile, total)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("review-context: " + failure.Message)
		return 1, nil
	}
	if err := h.Stdio.Write([]byte(packet + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
