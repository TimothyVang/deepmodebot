package dmb

import (
	"strconv"
	"strings"
)

// This file is the editable adapter of both transports. It uses only the standard library, so that a
// copy from dmb relay --adapter-source compiles on its own.

// RelayDemo is the state of the demo app. Keep IDs scoped to one target and
// revision. An external state change must also advance the revision.
type RelayDemo struct {
	Revision  int
	Query     string
	Submitted bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *RelayDemo) SetDefaults() {
	v.Revision = 1
}

type RelayTarget struct {
	ID       string
	Title    string
	Location string
	Owned    bool
}

type RelayValue interface{ isRelayValue() }

type RelayValueText struct{ Value string }
type RelayValueNumber struct{ Value float64 }

func (RelayValueText) isRelayValue()   {}
func (RelayValueNumber) isRelayValue() {}

type RelayControl struct {
	ID           int
	Role         string
	Name         string
	States       []string
	Value        RelayValue
	Description  *string
	Keyshortcuts *string
	Bounds       *[]int64
}

type RelayObservation struct {
	Target   RelayTarget
	Revision int
	Width    int
	Height   int
	Scale    int
	Elements []RelayControl
	Text     *string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *RelayObservation) SetDefaults() {
	v.Scale = 1
}

type RelayAction struct {
	Target   string
	Revision int
	ID       int
	Op       string
	Value    string
	Key      string
}

type RelayAdapterError struct{ Message string }

func (e RelayAdapterError) Error() string { return e.Message }

func relayDemoStatus(app RelayDemo) string {
	if app.Submitted {
		return "Submitted: " + app.Query
	}
	return "Ready"
}

func relayDemoInfo() RelayTarget {
	return RelayTarget{ID: "win-1", Title: "Demo App", Location: "app://main", Owned: true}
}

func relayDemoTargets(filter string) []RelayTarget {
	target := relayDemoInfo()
	if !strings.Contains(strings.ToLower(target.Title), strings.ToLower(filter)) {
		return []RelayTarget{}
	}
	return []RelayTarget{target}
}

func relayDemoTarget(target string) error {
	if target != relayDemoInfo().ID {
		return RelayAdapterError{Message: "Unknown targetId: " + target}
	}
	return nil
}

func relayDemoObserve(app RelayDemo, target string, includeText bool) (RelayObservation, error) {
	if err := relayDemoTarget(target); err != nil {
		return RelayObservation{}, err
	}
	submit := "enabled"
	if app.Query == "" {
		submit = "disabled"
	}
	elements := []RelayControl{
		{ID: 1, Role: "textbox", Name: "Query", Value: RelayValueText{Value: app.Query}, States: []string{"enabled"}},
		{ID: 2, Role: "button", Name: "Submit", States: []string{submit}},
	}
	if app.Submitted {
		elements = append(elements, RelayControl{ID: 3, Role: "status", Name: relayDemoStatus(app)})
	}
	view := RelayObservation{Target: relayDemoInfo(), Revision: app.Revision, Width: 1280, Height: 800, Scale: 1, Elements: elements}
	if includeText {
		status := relayDemoStatus(app)
		view.Text = &status
	}
	return view, nil
}

func relayDemoApply(app *RelayDemo, request RelayAction) (int, error) {
	if err := relayDemoTarget(request.Target); err != nil {
		return 0, err
	}
	if request.Revision != app.Revision {
		return 0, RelayAdapterError{Message: "STALE_REVISION: expected " + strconv.Itoa(app.Revision) + ", got " + strconv.Itoa(request.Revision) + " — re-observe first"}
	}
	if request.ID == 1 && request.Op == "fill" {
		app.Query = request.Value
		app.Submitted = false
	} else if request.ID == 2 && (request.Op == "click" || request.Op == "invoke") {
		if app.Query == "" {
			return 0, RelayAdapterError{Message: "Submit is disabled"}
		}
		app.Submitted = true
	} else {
		return 0, RelayAdapterError{Message: "Unsupported action " + request.Op + " on element id=" + strconv.Itoa(request.ID)}
	}
	app.Revision++
	return app.Revision, nil
}

// relayDemoSample takes one nonblocking sample. The transport owns retries and the deadline so
// another client can submit an action while this request waits.
func relayDemoSample(app RelayDemo, target, text string) (bool, int, error) {
	if err := relayDemoTarget(target); err != nil {
		return false, 0, err
	}
	return strings.Contains(relayDemoStatus(app), text), app.Revision, nil
}
