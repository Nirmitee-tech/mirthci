// Package plan works out the changes that turn the engine's state into the
// desired state, and stores them as a file a person or a pipeline can approve.
package plan

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/Nirmitee-tech/mirthci/internal/state"
)

// Action is what a step does to one object.
type Action string

// The actions.
const (
	Create Action = "create"
	Update Action = "update"
	Delete Action = "delete"
)

// Step is one change to one object.
type Step struct {
	Action Action     `json:"action"`
	Kind   state.Kind `json:"kind"`
	ID     string     `json:"id"`
	Name   string     `json:"name"`
	// Was is the hash of the object on the engine when the plan was made. It is
	// empty for a create. Apply refuses the plan if the engine no longer matches.
	Was string `json:"was,omitempty"`
	// XML is the full desired object, so the plan file alone says what will be
	// written.
	XML string `json:"xml,omitempty"`
}

// Format is the plan file version this build reads and writes.
const Format = 1

// Plan is a set of steps for one server.
type Plan struct {
	Format        int    `json:"format"`
	Env           string `json:"env"`
	ServerID      string `json:"server_id"`
	EngineVersion string `json:"engine_version"`
	Created       string `json:"created"`
	Steps         []Step `json:"steps"`
}

// deleteOrder removes what refers to others before what is referred to.
var deleteOrder = []state.Kind{state.Group, state.Channel, state.Library, state.Template, state.Alert}

// Diff returns the steps that turn observed into desired: saves first, in
// dependency order, then deletes. The global scripts and the configuration map
// are never deleted. When the desired state leaves one out, it is not managed.
func Diff(desired, observed state.State) []Step {
	var steps []Step
	for _, d := range desired.Objects {
		o, ok := observed.Get(d.Kind, d.ID)
		switch {
		case !ok:
			steps = append(steps, Step{Action: Create, Kind: d.Kind, ID: d.ID, Name: d.Name, XML: d.XML})
		case o.Hash() != d.Hash():
			steps = append(steps, Step{Action: Update, Kind: d.Kind, ID: d.ID, Name: d.Name, Was: o.Hash(), XML: d.XML})
		}
	}
	for _, kind := range deleteOrder {
		for _, o := range observed.Of(kind) {
			if _, ok := desired.Get(kind, o.ID); !ok {
				steps = append(steps, Step{Action: Delete, Kind: kind, ID: o.ID, Name: o.Name, Was: o.Hash()})
			}
		}
	}
	return steps
}

// Deletes counts the delete steps.
func (p Plan) Deletes() int {
	n := 0
	for _, s := range p.Steps {
		if s.Action == Delete {
			n++
		}
	}
	return n
}

// Stale returns the steps whose object changed on the engine after the plan
// was made.
func (p Plan) Stale(observed state.State) []Step {
	var stale []Step
	for _, s := range p.Steps {
		o, ok := observed.Get(s.Kind, s.ID)
		if (s.Action == Create && ok) || (s.Action != Create && (!ok || o.Hash() != s.Was)) {
			stale = append(stale, s)
		}
	}
	return stale
}

// Target returns the state the engine must have after the plan is applied.
func (p Plan) Target(observed state.State) state.State {
	t := state.State{Objects: append([]state.Object(nil), observed.Objects...)}
	for _, s := range p.Steps {
		if s.Action == Delete {
			t.Remove(s.Kind, s.ID)
		} else {
			t.Add(state.Object{Kind: s.Kind, ID: s.ID, Name: s.Name, XML: s.XML})
		}
	}
	return t
}

// Write stores the plan as JSON.
func Write(path string, p Plan) error {
	b, _ := json.MarshalIndent(p, "", " ")
	return os.WriteFile(path, append(b, '\n'), 0o600)
}

// Read loads a plan file and rejects one this build cannot apply safely.
func Read(path string) (Plan, error) {
	var p Plan
	b, err := os.ReadFile(path)
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return p, fmt.Errorf("%s is not a plan file: %w", path, err)
	}
	if p.Format != Format {
		return p, fmt.Errorf("%s has plan format %d, and this build reads format %d: make the plan again", path, p.Format, Format)
	}
	for i, s := range p.Steps {
		ok := s.ID != "" && s.Kind != "" &&
			((s.Action == Create && s.XML != "" && s.Was == "") || (s.Action == Update && s.XML != "" && s.Was != "") || (s.Action == Delete && s.Was != ""))
		if !ok {
			return p, fmt.Errorf("%s: step %d is not complete: make the plan again", path, i+1)
		}
	}
	return p, nil
}
