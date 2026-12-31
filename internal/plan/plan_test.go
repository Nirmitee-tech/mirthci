package plan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Nirmitee-tech/mirthci/internal/state"
)

func st(objs ...state.Object) state.State {
	var s state.State
	for _, o := range objs {
		s.Add(o)
	}
	return s
}

func o(kind state.Kind, id, xml string) state.Object {
	return state.Object{Kind: kind, ID: id, Name: "n" + id, XML: xml}
}

func describe(steps []Step) string {
	var out []string
	for _, s := range steps {
		out = append(out, string(s.Action)+" "+string(s.Kind)+" "+s.ID)
	}
	return strings.Join(out, ", ")
}

func TestDiffOrderAndContent(t *testing.T) {
	observed := st(o(state.Channel, "c1", "old"), o(state.Channel, "c2", "same"), o(state.Channel, "c3", "x"), o(state.Template, "t9", "x"),
		o(state.Group, "g9", "x"), o(state.Library, "l9", "x"), o(state.Alert, "a9", "x"),
		o(state.Globals, state.GlobalsID, "g"), o(state.ConfigMap, state.ConfigMapID, "m"))
	desired := st(o(state.Channel, "c1", "new"), o(state.Channel, "c2", "same"), o(state.Channel, "c4", "x"), o(state.Template, "t1", "x"),
		o(state.Group, "g1", "x"), o(state.Globals, state.GlobalsID, "g2"))
	steps := Diff(desired, observed)
	want := "create code-template t1, update channel c1, create channel c4, create channel-group g1, update global-scripts global-scripts, " +
		"delete channel-group g9, delete channel c3, delete code-template-library l9, delete code-template t9, delete alert a9"
	if got := describe(steps); got != want {
		t.Errorf("steps:\n got %s\nwant %s", got, want)
	}
	if steps[1].Was != state.Hash("old") || steps[1].XML != "new" || steps[0].Was != "" || steps[5].XML != "" {
		t.Error("step content is wrong")
	}
	if len(Diff(observed, observed)) != 0 {
		t.Error("equal states gave steps")
	}
	p := Plan{Steps: steps}
	if p.Deletes() != 5 {
		t.Errorf("Deletes = %d", p.Deletes())
	}
	// Applying the steps to observed gives desired, plus the configuration map
	// that the desired state does not manage.
	target := p.Target(observed)
	if len(Diff(desired, target)) != 0 || len(target.Objects) != len(desired.Objects)+1 {
		t.Errorf("Target is wrong: %s", describe(Diff(desired, target)))
	}
	if len(observed.Objects) != 9 {
		t.Error("Target changed its input")
	}
}

func TestStale(t *testing.T) {
	observed := st(o(state.Channel, "c1", "old"), o(state.Channel, "c3", "x"))
	p := Plan{Steps: Diff(st(o(state.Channel, "c1", "new"), o(state.Channel, "c4", "x")), observed)}
	if len(p.Stale(observed)) != 0 {
		t.Fatal("a fresh plan is stale")
	}
	for name, now := range map[string]state.State{
		"updated object edited":  st(o(state.Channel, "c1", "edited"), o(state.Channel, "c3", "x")),
		"updated object removed": st(o(state.Channel, "c3", "x")),
		"created object exists":  st(o(state.Channel, "c1", "old"), o(state.Channel, "c3", "x"), o(state.Channel, "c4", "y")),
		"deleted object edited":  st(o(state.Channel, "c1", "old"), o(state.Channel, "c3", "y")),
	} {
		if len(p.Stale(now)) != 1 {
			t.Errorf("%s: stale = %s", name, describe(p.Stale(now)))
		}
	}
}

func TestFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plan.json")
	p := Plan{Format: Format, Env: "dev", ServerID: "s", Steps: Diff(st(o(state.Channel, "c1", "new"), o(state.Channel, "c2", "x")), st(o(state.Channel, "c1", "old"), o(state.Channel, "c3", "x")))}
	if err := Write(path, p); err != nil {
		t.Fatal(err)
	}
	back, err := Read(path)
	if err != nil || describe(back.Steps) != describe(p.Steps) || back.Steps[0].XML != "new" {
		t.Fatalf("Read: %v %v", back, err)
	}
	bad := map[string]string{
		"not json":       "{",
		"old format":     `{"format":0}`,
		"create no xml":  `{"format":1,"steps":[{"action":"create","kind":"channel","id":"1"}]}`,
		"update no was":  `{"format":1,"steps":[{"action":"update","kind":"channel","id":"1","xml":"x"}]}`,
		"delete no was":  `{"format":1,"steps":[{"action":"delete","kind":"channel","id":"1"}]}`,
		"no id":          `{"format":1,"steps":[{"action":"delete","kind":"channel","was":"x"}]}`,
		"unknown action": `{"format":1,"steps":[{"action":"explode","kind":"channel","id":"1","was":"x","xml":"x"}]}`,
	}
	for name, content := range bad {
		os.WriteFile(path, []byte(content), 0o600)
		if _, err := Read(path); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := Read(path + ".missing"); err == nil {
		t.Error("missing plan gave no error")
	}
}
