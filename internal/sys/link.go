package sys

import "github.com/TimothyVang/deepmodebot/internal/rt"

// FollowLink continues w at the target of the link it just reached. raw is the path named in the error.
func FollowLink(w *rt.ResolveWalk, target, raw string) error {
	if !w.Link(target) {
		return ErrnoError(eloop, raw)
	}
	return nil
}
