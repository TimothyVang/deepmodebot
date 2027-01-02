package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Tk's command interface stays on private pipes. Replay text travels only as
// UTF-8 data in a base64 word, never as an interpolated widget command.
func tkSetup() string {
	return strings.Join([]string{"fconfigure stdout -translation lf -buffering line", "package require Tk 8.6", "wm withdraw .", "entry .input", "set rows {}", "listbox .rows -listvariable rows -exportselection 0", "label .count -text 0", "button .add -text Add", "button .delete -text Delete", "button .toggle -text Complete", "button .clear -text Clear", "button .undo -text Undo -state disabled", "pack .input .add .rows .count .toggle .delete .clear .undo", "proc wire {value} {binary encode base64 -maxlen 0 [encoding convertto utf-8 $value]}"}, "\n")
}

func tkInvoke(action jsonx.Value, depth *int) string {
	op := boardDisplay(action, "op", "")
	if !ciIn([]string{"add", "toggle", "delete", "clear", "undo"}, op) {
		return "error {invalid action}"
	}
	if op == "undo" {
		if *depth == 0 {
			return ".undo invoke"
		}
		*depth--
		return ".undo configure -command {set rows [set history(" + strconv.Itoa(*depth) + ")]\nunset history(" + strconv.Itoa(*depth) + ")}\n.undo invoke"
	}
	setup := ""
	update := ""
	if op == "add" {
		text := rt.Or(hookString(action, "text"), "")
		data := rt.Base64Encode([]byte(text), rt.Base64Standard)
		setup = ".input insert 0 [encoding convertfrom utf-8 [binary decode base64 {" + data + "}]]\n"
		if outcomeTrim(text) == "" {
			return setup + ".add configure -command {.input delete 0 end}\n.add invoke"
		}
		update = ".rows insert end [string cat {[ ] } [string trim [.input get]]]"
		update += "\n.input delete 0 end"
	} else if op == "clear" {
		update = ".rows delete 0 end"
	} else {
		v, _ := action.Get("index")
		i := rt.Or(v.AsInt(), 0)
		setup = ".rows selection clear 0 end\n.rows selection set " + strconv.Itoa(i) + "\n"
		update = ".rows delete [.rows curselection]"
		if op == "toggle" {
			update = strings.Join([]string{"set i [.rows curselection]", "set item [.rows get $i]", `set mark [expr {[string index $item 1] eq "x" ? " " : "x"}]`, ".rows delete $i", ".rows insert $i [string replace $item 1 1 $mark]"}, "\n")
		}
	}
	save := "set history(" + strconv.Itoa(*depth) + ") [set rows]"
	*depth++
	return setup + "." + op + " configure -command {" + save + "\n" + update + "}\n." + op + " invoke"
}

func tkObserve(depth int) string {
	var mode string
	if depth == 0 {
		mode = "disabled"
	} else {
		mode = "normal"
	}
	read := `puts "O|[.count cget -text]|[.undo cget -state]|[wire [.input get]]|[wire [join [.rows get 0 end] \n]]"`
	return ".count configure -text [.rows size]\n.undo configure -state " + mode + "\nupdate idletasks\n" + read
}

func tkCommands(actions []jsonx.Value) string {
	depth := 0
	var input strings.Builder
	input.WriteString("if {[catch {\n" + tkSetup() + "\n" + tkObserve(0) + "\n")
	for _, action := range actions {
		command := tkInvoke(action, &depth)
		input.WriteString("puts D\n" + command + "\n" + tkObserve(depth) + "\n")
	}
	input.WriteString("destroy .\n} message]} {\n")
	input.WriteString("puts stderr $message")
	input.WriteString(`
exit 1
}
puts P
exit 0
`)
	return input.String()
}
