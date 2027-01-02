package dmb

import (
	"encoding/hex"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// The trusted factory and this fixed bridge run in tclsh. Every operation and
// observation arrives as data, including locator and value strings.
const tkSubjectBridge string = `
fconfigure stdout -translation lf -buffering line
fconfigure stdin -translation lf
proc encode {v} {binary encode base64 -maxlen 0 [encoding convertto utf-8 $v]}
proc decode {v} {encoding convertfrom utf-8 [binary decode base64 $v]}
proc widget {path} {
    set w [decode $path]
    if {![string match .* $w] || ![winfo exists $w]} {error "unknown Tk widget: $w"}
    return $w
}
proc act {op w value} {
    set kind [winfo class $w]
    if {$op eq "invoke" && $kind in {Button Checkbutton Radiobutton}} {
        if {[$w cget -state] eq "disabled"} {error "cannot invoke disabled widget"}
        if {[catch {$w invoke} problem]} {error "Tk subject callback failed: $problem"}
    } elseif {$op eq "fill" && $kind eq "Entry"} {
        $w delete 0 end
        $w insert 0 $value
    } elseif {$op eq "select" && $kind eq "Listbox"} {
        if {![regexp {^[0-9]+$} $value]} {error "invalid list index"}
        set index [string trimleft $value 0]
        if {$index eq ""} {set index 0}
        if {$index >= [$w size]} {error "list selection outside visible rows"}
        $w selection clear 0 end
        $w selection set $index
    } else {error "named widget does not support allowed native operation"}
}
proc observe {prop w} {
    set kind [winfo class $w]
    if {$prop eq "text"} {return [$w cget -text]}
    if {$prop eq "enabled"} {return [expr {[$w cget -state] ne "disabled"}]}
    if {$prop eq "value" && $kind eq "Entry"} {return [$w get]}
    if {$prop eq "count" && $kind eq "Listbox"} {return [$w size]}
    if {$prop eq "checked" && $kind eq "Checkbutton"} {
        return [expr {[uplevel #0 [list set [$w cget -variable]]] eq [$w cget -onvalue]}]
    }
    error "unsupported observable property for named widget"
}
proc step {line} {
    set fields [split $line |]
    lassign $fields op path value
    if {$op ne "initial"} {act $op [widget $path] [decode $value]}
    update idletasks
    set result OK
    foreach {prop name} [lrange $fields 3 end] {
        append result | [encode [observe $prop [widget $name]]]
    }
    puts $result
}
if {[catch {
    package require Tk 8.6
    wm withdraw .
    source -encoding utf-8 trusted_subject.tcl
    if {![llength [info procs ::create_app]]} {error "trusted Tk entrypoint must export create_app"}
    if {[create_app] ne "." || ![winfo exists .]} {error "create_app must return a Tk root"}
    wm withdraw .
    while {[gets stdin line] >= 0} {step $line}
    destroy .
} problem]} {
    puts "ERR|[encode $problem]"
    exit 1
}
exit 0
`

func tkSubjectSetup(h *Host, spec jsonx.Value, dir string) error {
	bytesValue, err := wfSnapshotBytes(h, boardDisplay(spec, "entry", ""), 1048576)
	if err != nil {
		return err
	}
	if hex.EncodeToString(rt.SHA256(bytesValue)) != boardDisplay(spec, "sha256", "") {
		return UsageError{Message: "subject entry identity changed"}
	}
	source, err := rt.Text(bytesValue)
	if err != nil {
		return UsageError{Message: "expected UTF-8 Tcl/Tk source"}
	}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "trusted_subject.tcl", B: source}, rt.Tuple2[string, string]{A: "bridge.tcl", B: tkSubjectBridge}} {
		err := func() (err error) {
			path := nativeJoin(dir, item.A)
			fd, err := h.Fs.Open(path, sys.OpenCreateNew)
			if err != nil {
				return UsageError{Message: "cannot create " + item.A}
			}
			defer func() {
				_ = h.Fs.Close(fd)
			}()
			if err := h.Fs.WriteAll(fd, []byte(item.B)); err != nil {
				return UsageError{Message: "cannot write " + item.A}
			}
			return nil
		}()
		if err != nil {
			return err
		}
	}
	return nil
}

func tkSubjectExchange(h *Host, child *sys.Child, line string, deadline int) (string, error) {
	input := []byte(line)
	pos := 0
	out := []byte(nil)
	errValue := []byte(nil)
	chunk := []byte(nil)
	for {
		now := h.Clock.Now()
		if now >= deadline {
			return "", UsageError{Message: "Tk subject timed out"}
		}
		if pos < len(input) {
			v, err := routeWritePipe(child, input[pos:])
			if err != nil {
				return "", UsageError{Message: "Tk input failed"}
			}
			pos += v
		}
		var v2 int
		if pos < len(input) {
			v2 = 1000000
		} else {
			v2 = 25000000
		}
		wait := min(deadline-now, v2)
		eof, err := routeReadPipe(child, &chunk, &out, wait, false, 8388608)
		if err != nil {
			return "", UsageError{Message: "Tk read failed"}
		}
		if _, err := routeReadPipe(child, &chunk, &errValue, 0, true, 8192); err != nil {
			return "", UsageError{Message: "Tk diagnostics exceeded limit"}
		}
		if len(out) > 0 && out[len(out)-1] == 10 {
			text, err := rt.Text(out)
			if err != nil {
				return "", UsageError{Message: "invalid Tk response"}
			}
			return rt.Trim(text), nil
		}
		if eof {
			v3, err := rt.Text(errValue)
			if err != nil {
				v3 = "Tk subject closed its output"
			}
			return "", UsageError{Message: v3}
		}
	}
}
