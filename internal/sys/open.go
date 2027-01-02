package sys

// OpenHow says what an opened file is for and what happens when it is or isn't there.
type OpenHow int

const (
	OpenRead OpenHow = iota
	OpenReadNonBlock
	OpenReadNonBlockNoFollow
	OpenWriteOnly
	OpenWriteOnlyNoFollow
	OpenReadWrite
	OpenReadWriteCreate
	OpenReadWriteCreateNoFollow
	OpenReadCreate
	OpenTruncate
	OpenAppend
	OpenCreateNew
	OpenReadWriteNoFollow
	OpenReadWriteCreateNew
	OpenReadWriteCreateTrunc
)

func (h OpenHow) createsNew() bool { return h == OpenCreateNew || h == OpenReadWriteCreateNew }

func (h OpenHow) noFollow() bool {
	switch h {
	case OpenReadNonBlockNoFollow, OpenWriteOnlyNoFollow, OpenReadWriteCreateNoFollow, OpenReadWriteNoFollow:
		return true
	}
	return false
}

// readsOnly reports whether h needs nothing but reading, which is all a folder allows.
func (h OpenHow) readsOnly() bool {
	return h == OpenRead || h == OpenReadNonBlock || h == OpenReadNonBlockNoFollow
}

func (h OpenHow) writes() bool { return !h.readsOnly() && h != OpenReadCreate }

func (h OpenHow) reads() bool {
	switch h {
	case OpenWriteOnly, OpenWriteOnlyNoFollow, OpenTruncate, OpenAppend, OpenCreateNew:
		return false
	}
	return true
}

func (h OpenHow) creates() bool {
	switch h {
	case OpenReadWriteCreate, OpenReadWriteCreateNoFollow, OpenReadCreate, OpenTruncate, OpenAppend,
		OpenCreateNew, OpenReadWriteCreateNew, OpenReadWriteCreateTrunc:
		return true
	}
	return false
}
