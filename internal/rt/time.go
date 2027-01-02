package rt

import (
	"math"
	"strings"
	"time"
)

// Timestamp is a moment in nanoseconds since 1970-01-01T00:00:00Z.
type Timestamp struct{ Ns int64 }

// Date is a day of the Gregorian calendar.
type Date struct {
	Year       int32
	Month, Day byte
}

// TimeOfDay is a clock time without a zone.
type TimeOfDay struct {
	Hour, Minute, Second byte
	Nano                 uint32
}

// DateTime is a day and the time on it.
type DateTime struct {
	Date Date
	Time TimeOfDay
}

// Weekday counts the days of a week from Monday.
type Weekday int

const (
	Mon Weekday = iota
	Tue
	Wed
	Thu
	Fri
	Sat
	Sun
)

func (t Timestamp) utc() time.Time { return time.Unix(0, t.Ns).UTC() }

// FormatTime writes t in UTC with as many digits after the second as it needs.
func FormatTime(t Timestamp) string { return t.utc().Format(time.RFC3339Nano) }

// UTC splits t into its UTC date and time.
func UTC(t Timestamp) DateTime {
	u := t.utc()
	return DateTime{
		Date{int32(u.Year()), byte(u.Month()), byte(u.Day())},
		TimeOfDay{byte(u.Hour()), byte(u.Minute()), byte(u.Second()), uint32(u.Nanosecond())},
	}
}

// DayOfWeek returns the weekday of d.
func DayOfWeek(d Date) Weekday {
	day := time.Date(int(d.Year), time.Month(d.Month), int(d.Day), 0, 0, 0, 0, time.UTC).Weekday()
	return Weekday((day + 6) % 7)
}

type timeParser struct {
	text string
	pos  int
}

func (p *timeParser) number(digits, low, high int) (int, bool) {
	n, start := 0, p.pos
	for range digits {
		if p.pos >= len(p.text) || p.text[p.pos] < '0' || p.text[p.pos] > '9' {
			return 0, false
		}
		n = n*10 + int(p.text[p.pos]-'0')
		p.pos++
	}
	if n < low || n > high {
		p.pos = start
		return 0, false
	}
	return n, true
}

func (p *timeParser) next(allowed string) bool {
	if p.pos == len(p.text) || strings.IndexByte(allowed, p.text[p.pos]) < 0 {
		return false
	}
	p.pos++
	return true
}

func (p *timeParser) fraction() (int, bool) {
	if !p.next(".") {
		return 0, true
	}
	nano, start := 0, p.pos
	for scale := 100_000_000; p.pos < len(p.text) && p.text[p.pos] >= '0' && p.text[p.pos] <= '9'; p.pos++ {
		nano += int(p.text[p.pos]-'0') * scale
		scale /= 10
	}
	return nano, p.pos != start
}

func (p *timeParser) offset() (int, bool) {
	if p.next("Zz") {
		return 0, true
	}
	sign := 1
	if p.next("-") {
		sign = -1
	} else if !p.next("+") {
		return 0, false
	}
	hours, ok := p.number(2, 0, 23)
	if !ok || !p.next(":") {
		return 0, false
	}
	minutes, ok := p.number(2, 0, 59)
	return sign * (hours*3600 + minutes*60), ok
}

// ParseTime reads an RFC 3339 instant. Digits past the nanosecond are dropped, and the leap second that
// ends a UTC month counts as the next second.
func ParseTime(s string) (Timestamp, error) {
	p := timeParser{text: s}
	bad := func(at int) (Timestamp, error) { return Timestamp{}, Malformed{at} }
	var part [6]int
	for k, f := range []struct {
		digits, low, high int
		after             string
	}{{4, 0, 9999, "-"}, {2, 1, 12, "-"}, {2, 1, 31, "Tt"}, {2, 0, 23, ":"}, {2, 0, 59, ":"}, {2, 0, 60, ""}} {
		n, ok := p.number(f.digits, f.low, f.high)
		if !ok || f.after != "" && !p.next(f.after) {
			return bad(p.pos)
		}
		part[k] = n
	}
	if last := time.Date(part[0], time.Month(part[1])+1, 0, 0, 0, 0, 0, time.UTC).Day(); part[2] > last {
		return bad(8)
	}
	nano, ok := p.fraction()
	if !ok {
		return bad(p.pos)
	}
	offset, ok := p.offset()
	if !ok || p.pos != len(s) {
		return bad(p.pos)
	}
	t := time.Date(part[0], time.Month(part[1]), part[2], part[3], part[4], part[5], 0, time.UTC).
		Add(-time.Duration(offset) * time.Second)
	if part[5] == 60 && (t.Day() != 1 || t.Hour() != 0 || t.Minute() != 0) {
		return bad(17)
	}
	if t.Unix() >= math.MaxInt64/1_000_000_000 || t.Unix() <= math.MinInt64/1_000_000_000 {
		return bad(0)
	}
	return Timestamp{t.Unix()*1_000_000_000 + int64(nano)}, nil
}
