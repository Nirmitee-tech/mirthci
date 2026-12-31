// Package apply carries out a plan on an engine.
package apply

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/Nirmitee-tech/mirthci/internal/engine"
	"github.com/Nirmitee-tech/mirthci/internal/plan"
	"github.com/Nirmitee-tech/mirthci/internal/state"
	"github.com/Nirmitee-tech/mirthci/internal/xmlx"
)

// Options controls what apply is allowed to do.
type Options struct {
	AllowDelete bool // without it, a plan that deletes anything is refused
	Deploy      bool // deploy after saving
}

// Result says what was done. It is filled in step by step, so after a failure
// it holds what was done before the failure.
type Result struct {
	Applied  []plan.Step
	Deployed []string
}

// ErrStale means the engine changed after the plan was made.
var ErrStale = errors.New("the engine changed after this plan was made")

// ErrDeletes means the plan deletes and the caller did not allow that.
var ErrDeletes = errors.New("this plan deletes from the engine")

func names(steps []plan.Step) string {
	var out []string
	for _, s := range steps {
		label := s.Name
		if label == "" {
			label = s.ID
		}
		out = append(out, fmt.Sprintf("%s %q", s.Kind, label))
	}
	return strings.Join(out, ", ")
}

// Run applies the plan. Observed is the engine's state read just before the
// call. Nothing is written when the plan is stale or deletes without leave.
func Run(c *engine.Client, p plan.Plan, observed state.State, opt Options) (Result, error) {
	var res Result
	if stale := p.Stale(observed); len(stale) > 0 {
		return res, fmt.Errorf("%w: %s. Make a new plan", ErrStale, names(stale))
	}
	if n := p.Deletes(); n > 0 && !opt.AllowDelete {
		var del []plan.Step
		for _, s := range p.Steps {
			if s.Action == plan.Delete {
				del = append(del, s)
			}
		}
		return res, fmt.Errorf("%w: %s. Run apply with --allow-delete if that is intended", ErrDeletes, names(del))
	}
	target := p.Target(observed)
	done := func(s plan.Step) { res.Applied = append(res.Applied, s) }
	of := func(kind state.Kind, deletes bool) []plan.Step {
		var out []plan.Step
		for _, s := range p.Steps {
			if s.Kind == kind && (s.Action == plan.Delete) == deletes {
				out = append(out, s)
			}
		}
		return out
	}

	for _, s := range of(state.Template, false) {
		if err := c.SaveTemplate(s.ID, []byte(s.XML)); err != nil {
			return res, err
		}
		done(s)
	}
	// The engine replaces the whole library list in one call, so send every
	// library the engine must have afterwards.
	if libs := append(of(state.Library, false), of(state.Library, true)...); len(libs) > 0 {
		var b strings.Builder
		b.WriteString("<list>\n")
		for _, l := range target.Of(state.Library) {
			b.WriteString(l.XML + "\n")
		}
		b.WriteString("</list>")
		if err := c.SaveLibraries([]byte(b.String())); err != nil {
			return res, err
		}
		for _, s := range libs {
			done(s)
		}
	}
	for _, s := range of(state.Channel, false) {
		if err := c.SaveChannel(s.ID, []byte(s.XML), s.Action == plan.Update); err != nil {
			return res, err
		}
		done(s)
	}
	if groups := append(of(state.Group, false), of(state.Group, true)...); len(groups) > 0 {
		var set, removed strings.Builder
		set.WriteString("<set>\n")
		removed.WriteString("<set>")
		for _, s := range groups {
			if s.Action == plan.Delete {
				removed.WriteString("<string>" + xmlx.Escape(s.ID) + "</string>")
			} else {
				set.WriteString(s.XML + "\n")
			}
		}
		set.WriteString("</set>")
		removed.WriteString("</set>")
		if err := c.SaveGroups([]byte(set.String()), []byte(removed.String())); err != nil {
			return res, err
		}
		for _, s := range groups {
			done(s)
		}
	}
	for _, s := range of(state.Alert, false) {
		if err := c.SaveAlert(s.ID, []byte(s.XML), s.Action == plan.Update); err != nil {
			return res, err
		}
		done(s)
	}
	for _, s := range of(state.Globals, false) {
		if err := c.SaveGlobalScripts([]byte(s.XML)); err != nil {
			return res, err
		}
		done(s)
	}
	for _, s := range of(state.ConfigMap, false) {
		if err := c.SaveConfigMap([]byte(s.XML)); err != nil {
			return res, err
		}
		done(s)
	}
	for _, del := range []struct {
		kind state.Kind
		fn   func(string) error
	}{{state.Channel, c.DeleteChannel}, {state.Template, c.DeleteTemplate}, {state.Alert, c.DeleteAlert}} {
		for _, s := range of(del.kind, true) {
			if err := del.fn(s.ID); err != nil {
				return res, err
			}
			done(s)
		}
	}
	if !opt.Deploy {
		return res, nil
	}
	ids, err := deployList(c, res.Applied)
	if err != nil || len(ids) == 0 {
		return res, err
	}
	if err := c.Deploy(ids); err != nil {
		return res, err
	}
	res.Deployed = ids
	return res, nil
}

// deployList picks the channels to deploy: every enabled channel that was
// saved, and, when shared code changed, every channel that is deployed now,
// because a deployed channel keeps its old copy of shared code until it is
// deployed again.
func deployList(c *engine.Client, applied []plan.Step) ([]string, error) {
	want := map[string]bool{}
	shared := false
	for _, s := range applied {
		switch {
		case s.Action == plan.Delete:
		case s.Kind == state.Channel:
			if n, err := xmlx.Parse([]byte(s.XML)); err == nil && n.Path("exportData", "metadata", "enabled").Value() != "false" {
				want[s.ID] = true
			}
		case s.Kind == state.Template || s.Kind == state.Library || s.Kind == state.Globals:
			shared = true
		}
	}
	if shared {
		b, err := c.Statuses()
		if err != nil {
			return nil, err
		}
		root, err := xmlx.Parse(b)
		if err != nil {
			return nil, fmt.Errorf("the engine's channel statuses cannot be read: %w", err)
		}
		for _, st := range root.Children {
			if id := st.Child("channelId").Value(); id != "" {
				want[id] = true
			}
		}
	}
	for _, s := range applied {
		if s.Action == plan.Delete && s.Kind == state.Channel {
			delete(want, s.ID)
		}
	}
	ids := make([]string, 0, len(want))
	for id := range want {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids, nil
}
