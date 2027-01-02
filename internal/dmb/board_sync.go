package dmb

import (
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func boardNow(h *Host) float64 {
	return float64(h.Clock.Wall().Ns) / 1000000000.0
}

func boardTarget(h *Host, root string, args []string) (string, error) {
	session := rt.Or(boardOption(args, "--session"), "")
	found := boardResolve(h, root, boardOption(args, "--slug"), new(session))
	if found == nil {
		return "", DbError{Message: "spec board not found; pass --slug or run init first"}
	}
	return *found, nil
}

func boardReplace(h *Host, path, text string, mode uint32) (err error) {
	tmp := path + ".tmp." + strconv.FormatInt(h.Clock.Wall().Ns, 10) + "." + strconv.Itoa(h.Clock.Now())
	fd, err := h.Fs.OpenMode(tmp, sys.OpenCreateNew, mode)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = h.Fs.Remove(tmp)
		}
	}()
	{
		err := func() (err error) {
			defer func() {
				_ = h.Fs.Close(fd)
			}()
			if err := h.Fs.WriteAll(fd, []byte(text)); err != nil {
				return err
			}
			if err := h.Fs.Sync(fd, sys.SyncStable); err != nil {
				return err
			}
			return nil
		}()
		if err != nil {
			return err
		}
	}
	if err := h.Fs.Rename(tmp, path); err != nil {
		return err
	}
	return nil
}

func boardAtomic(h *Host, root string, path, text string) error {
	resolved, err := boardContained(h, root, path)
	if err != nil {
		return err
	}
	if err := boardReplace(h, resolved, text, 384); err != nil {
		failure := err.(sys.IoError)
		return DbError{Message: "write " + path + ": " + gateMapError(failure.Kind)}
	}
	return nil
}

func boardSync(h *Host, root, slug string) (BoardState, error) {
	state, err := boardEvaluate(h, root, slug, false)
	if err != nil {
		return BoardState{}, err
	}
	found := boardExistingDir(h, root)
	if found == nil {
		return BoardState{}, DbError{Message: "missing spec-rubric directory"}
	}
	dir := *found
	v, err := boardSlug(slug)
	if err != nil {
		return BoardState{}, err
	}
	v3 := nativeJoin(dir, v+".md")
	v2, err := boardJSON(state)
	if err != nil {
		return BoardState{}, err
	}
	if err := boardAtomic(h, root, v3, boardMarkdown(v2)); err != nil {
		return BoardState{}, err
	}
	return state, nil
}
