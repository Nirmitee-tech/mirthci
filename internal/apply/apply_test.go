package apply_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Nirmitee-tech/mirthci/internal/apply"
	"github.com/Nirmitee-tech/mirthci/internal/engine"
	"github.com/Nirmitee-tech/mirthci/internal/enginetest"
	"github.com/Nirmitee-tech/mirthci/internal/plan"
	"github.com/Nirmitee-tech/mirthci/internal/state"
)

func obj(kind state.Kind, tag, id string) state.Object {
	return state.Object{Kind: kind, ID: id, Name: id, XML: "<" + tag + "><id>" + id + "</id><revision>0</revision></" + tag + ">"}
}

func setup(t *testing.T) (*enginetest.Fake, *engine.Client, state.State, plan.Plan) {
	t.Helper()
	f := enginetest.New()
	t.Cleanup(f.Close)
	c, _ := engine.New(engine.Options{URL: f.URL(), InsecureTLS: true})
	if err := c.Login("admin", "admin"); err != nil {
		t.Fatal(err)
	}
	old := []state.Object{obj(state.Channel, "channel", "c-old"), obj(state.Template, "codeTemplate", "t-old"), obj(state.Alert, "alertModel", "a-old"),
		obj(state.Group, "channelGroup", "g-old"), obj(state.Library, "codeTemplateLibrary", "l-old")}
	for _, err := range []error{
		c.SaveChannel("c-old", []byte(old[0].XML), false), c.SaveTemplate("t-old", []byte(old[1].XML)), c.SaveAlert("a-old", []byte(old[2].XML), false),
		c.SaveGroups([]byte("<set>"+old[3].XML+"</set>"), []byte("<set/>")), c.SaveLibraries([]byte("<list>" + old[4].XML + "</list>")), c.Deploy([]string{"c-old"}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := c.Fetch()
	observed, err := state.FromServer(raw)
	if err != nil {
		t.Fatal(err)
	}
	var desired state.State
	for _, o := range []state.Object{obj(state.Channel, "channel", "c-new"), obj(state.Template, "codeTemplate", "t-new"), obj(state.Alert, "alertModel", "a-new"),
		obj(state.Group, "channelGroup", "g-new"), obj(state.Library, "codeTemplateLibrary", "l-new"),
		{Kind: state.Globals, ID: state.GlobalsID, XML: "<map/>"}, {Kind: state.ConfigMap, ID: state.ConfigMapID, XML: "<map><entry/></map>"}} {
		desired.Add(o)
	}
	return f, c, observed, plan.Plan{Format: plan.Format, Steps: plan.Diff(desired, observed)}
}

func TestEveryStepRuns(t *testing.T) {
	f, c, observed, p := setup(t)
	res, err := apply.Run(c, p, observed, apply.Options{AllowDelete: true, Deploy: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Applied) != len(p.Steps) || len(p.Steps) != 12 {
		t.Errorf("applied %d of %d steps", len(res.Applied), len(p.Steps))
	}
	// The deleted channel was deployed. It must not be deployed again.
	if got := strings.Join(res.Deployed, " "); got != "c-new" {
		t.Errorf("deployed %q", got)
	}
	for kind, ids := range map[string][2]string{"channels": {"c-new", "c-old"}, "codeTemplates": {"t-new", "t-old"}, "alerts": {"a-new", "a-old"},
		"channelgroups": {"g-new", "g-old"}, "codeTemplateLibraries": {"l-new", "l-old"}} {
		if !f.Has(kind, ids[0]) || f.Has(kind, ids[1]) {
			t.Errorf("%s: new present %v, old present %v", kind, f.Has(kind, ids[0]), f.Has(kind, ids[1]))
		}
	}
}

// Whichever call fails, Run stops, returns the error and reports only the
// steps that finished.
func TestStopsAtFirstFailure(t *testing.T) {
	for path, finished := range map[string]int{
		"PUT /codeTemplates/t-new": 0, "PUT /codeTemplateLibraries": 1, "POST /channels": 3, "POST /channelgroups/_bulkUpdate": 4,
		"POST /alerts": 6, "PUT /server/globalScripts": 7, "PUT /server/configurationMap": 8, "DELETE /channels/c-old": 9,
		"DELETE /codeTemplates/t-old": 10, "DELETE /alerts/a-old": 11, "GET /channels/statuses": 12, "POST /channels/_deploy": 12,
	} {
		f, c, observed, p := setup(t)
		f.FailOn(path, 500)
		res, err := apply.Run(c, p, observed, apply.Options{AllowDelete: true, Deploy: true})
		var ee *engine.Error
		if !errors.As(err, &ee) || ee.Status != 500 {
			t.Errorf("%s: error %v", path, err)
		}
		if len(res.Applied) != finished || len(res.Deployed) != 0 {
			t.Errorf("%s: %d steps finished, want %d; deployed %v", path, len(res.Applied), finished, res.Deployed)
		}
	}
}

func TestRefusals(t *testing.T) {
	f, c, observed, p := setup(t)
	f.Calls = nil
	if _, err := apply.Run(c, p, observed, apply.Options{}); !errors.Is(err, apply.ErrDeletes) || !strings.Contains(err.Error(), `channel "c-old"`) {
		t.Errorf("deletes without leave: %v", err)
	}
	changed := state.State{Objects: append([]state.Object(nil), observed.Objects...)}
	changed.Add(state.Object{Kind: state.Channel, ID: "c-old", Name: "c-old", XML: "<channel><id>c-old</id><x/></channel>"})
	if _, err := apply.Run(c, p, changed, apply.Options{AllowDelete: true}); !errors.Is(err, apply.ErrStale) || !strings.Contains(err.Error(), "Make a new plan") {
		t.Errorf("stale plan: %v", err)
	}
	if len(f.Calls) != 0 {
		t.Errorf("a refused plan called the engine: %v", f.Calls)
	}
	// Nothing to deploy is not an error, and statuses that cannot be read are.
	res, err := apply.Run(c, plan.Plan{}, observed, apply.Options{Deploy: true})
	if err != nil || len(res.Deployed) != 0 {
		t.Errorf("empty plan: %v %v", res, err)
	}
}
