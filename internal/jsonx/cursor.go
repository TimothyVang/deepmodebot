package jsonx

import "errors"

// Cursor walks JSON text and reads only as far as it is asked to.
type Cursor struct {
	src    string
	at     int
	depth  int
	inList bool
	done   bool
}

func NewCursor(src []byte) Cursor { return Cursor{src: string(src)} }

func (c Cursor) reader() *reader {
	r := &reader{src: c.src, at: c.at}
	r.space()
	return r
}

var errFound = errors.New("found")

// find returns the value of the first member called key, or nil when there is none.
func (c Cursor) find(key string) (*Cursor, error) {
	r := c.reader()
	if r.peek() != '{' {
		return nil, r.bad(r.at, "`{`")
	}
	var found *Cursor
	err := r.object(c.depth, func(name string, _ int) error {
		if name == key {
			found = &Cursor{src: c.src, at: r.at, depth: c.depth + 1}
			return errFound
		}
		_, err := r.value(c.depth + 1)
		return err
	})
	if err != nil && err != errFound {
		return nil, err
	}
	return found, nil
}

// Field returns the value of key and fails when it is missing.
func (c Cursor) Field(key string) (Cursor, error) {
	found, err := c.find(key)
	if err != nil {
		return Cursor{}, err
	}
	if found == nil {
		return Cursor{}, Bad{At: c.at, Expected: "`" + key + "`", Found: Missing}
	}
	return *found, nil
}

// OptField returns the value of key, or nil when it is missing or null.
func (c Cursor) OptField(key string) (*Cursor, error) {
	found, err := c.find(key)
	if err != nil || found == nil {
		return nil, err
	}
	if r := found.reader(); r.lex(r.at) == NullToken {
		return nil, nil
	}
	return found, nil
}

func (c Cursor) AsString() (string, error) {
	r := c.reader()
	if r.peek() != '"' {
		return "", r.bad(r.at, "str")
	}
	return r.text("str")
}

// StringOr returns the text of key, or fallback when it is missing or null.
func (c Cursor) StringOr(key, fallback string) (string, error) {
	found, err := c.OptField(key)
	if err != nil {
		return "", err
	}
	if found == nil {
		return fallback, nil
	}
	return found.AsString()
}

// Next returns the next element of a list and moves past it, or nil at the end.
func (c *Cursor) Next() (*Cursor, error) {
	if c.done {
		return nil, nil
	}
	r := c.reader()
	if !c.inList {
		if r.peek() != '[' {
			return nil, r.bad(r.at, "`[`")
		}
		r.at++
	}
	if r.take(']') {
		c.at, c.done = r.at, true
		return nil, nil
	}
	if c.inList && !r.take(',') {
		return nil, r.bad(r.at, "`,` or `]`")
	}
	r.space()
	item := &Cursor{src: c.src, at: r.at, depth: c.depth + 1}
	if _, err := r.value(c.depth + 1); err != nil {
		return nil, err
	}
	c.at, c.inList = r.at, true
	return item, nil
}
