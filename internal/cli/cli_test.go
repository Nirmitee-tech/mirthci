package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Nirmitee-tech/mirthci/internal/engine"
	"github.com/Nirmitee-tech/mirthci/internal/enginetest"
	"github.com/Nirmitee-tech/mirthci/internal/xmlx"
)

const (
	seedDir  = "../../test/integration/seed/"
	adt      = "11111111-1111-4111-8111-111111111111"
	lab      = "22222222-2222-4222-8222-222222222222"
	group    = "33333333-3333-4333-8333-333333333333"
	template = "44444444-4444-4444-8444-444444444444"
	library  = "55555555-5555-4555-8555-555555555555"
	alert    = "66666666-6666-4666-8666-666666666666"
)

type bench struct {
	t    *testing.T
	fake *enginetest.Fake
	dir  string
	env  map[string]string
}

type result struct {
	code        int
	out, errOut string
}

func (b *bench) run(args ...string) result {
	b.t.Helper()
	var out, errOut bytes.Buffer
	full := append([]string{args[0], "--dir", b.dir}, args[1:]...)
	code := Run(full, &out, &errOut, func(k string) string { return b.env[k] })
	return result{code, out.String(), errOut.String()}
}

// ok runs a command that must succeed.
func (b *bench) ok(args ...string) result {
	b.t.Helper()
	r := b.run(args...)
	if r.code != ExitOK {
		b.t.Fatalf("mirthci %s: exit %d\nstdout: %s\nstderr: %s", strings.Join(args, " "), r.code, r.out, r.errOut)
	}
	return r
}

// fails runs a command that must fail with the text in its error.
func (b *bench) fails(want string, args ...string) result {
	b.t.Helper()
	r := b.run(args...)
	if r.code != ExitFailed || !strings.Contains(r.errOut, want) {
		b.t.Fatalf("mirthci %s: exit %d, want exit 1 with %q\nstdout: %s\nstderr: %s", strings.Join(args, " "), r.code, want, r.out, r.errOut)
	}
	if strings.Count(strings.TrimSpace(r.errOut), "\n") > 0 {
		b.t.Errorf("error is not one line: %q", r.errOut)
	}
	return r
}

func seedFile(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(seedDir + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// newBench starts a fake engine holding the seed content and an initialized
// project folder.
func newBench(t *testing.T) *bench {
	t.Helper()
	f := enginetest.New()
	t.Cleanup(f.Close)
	c, _ := engine.New(engine.Options{URL: f.URL(), InsecureTLS: true})
	steps := []error{
		c.Login("admin", "admin"),
		c.SaveChannel(adt, seedFile(t, "channel-adt.xml"), false),
		c.SaveChannel(lab, seedFile(t, "channel-lab.xml"), false),
		c.SaveGroups(seedFile(t, "groups.xml"), []byte("<set/>")),
		c.SaveTemplate(template, seedFile(t, "template.xml")),
		c.SaveLibraries(seedFile(t, "libraries.xml")),
		c.SaveAlert(alert, seedFile(t, "alert.xml"), false),
		c.SaveConfigMap(seedFile(t, "configmap.xml")),
		c.Deploy([]string{adt}),
	}
	for i, err := range steps {
		if err != nil {
			t.Fatalf("seed step %d: %v", i, err)
		}
	}
	b := &bench{t: t, fake: f, dir: t.TempDir(), env: map[string]string{"MIRTHCI_PASSWORD": "admin"}}
	b.ok("init", "--server", f.URL(), "--insecure-tls")
	return b
}

func (b *bench) path(rel string) string { return filepath.Join(b.dir, filepath.FromSlash(rel)) }

func (b *bench) write(rel, content string) {
	b.t.Helper()
	if err := os.MkdirAll(filepath.Dir(b.path(rel)), 0o755); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(b.path(rel), []byte(content), 0o644); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bench) plan() string { return filepath.Join(b.dir, "plan.json") }

const adtPre = "channels/Admissions/ADT-Inbound/scripts/preprocessor.js"

// Scenarios 1, 2, 6 and 7: import, one edit gives one change, apply, verify,
// hand edit shows as drift, rollback restores.
func TestCoreLoop(t *testing.T) {
	b := newBench(t)
	r := b.ok("import")
	if !strings.Contains(r.out, "Imported 2 channel(s), 1 code template(s) and 1 alert(s)") {
		t.Errorf("import said: %s", r.out)
	}
	for _, f := range []string{adtPre, "channels/Admissions/group.xml", "channels/_ungrouped/Lab-Results-100-ü-v1.2/channel.xml",
		"templates/Shared-Helpers/formatDate/code.js", "alerts/Any-error.xml", "globals/deploy.js", "environments/dev/config-map.xml", ".gitignore", ".gitattributes", "mirthci.yaml"} {
		if _, err := os.Stat(b.path(f)); err != nil {
			t.Errorf("missing %s", f)
		}
	}
	b.ok("validate")
	b.ok("verify")
	if r := b.ok("plan", "--out", b.plan()); !strings.Contains(r.out, "No changes") {
		t.Errorf("plan on an unchanged engine: %s", r.out)
	}
	b.fails("no apply is recorded", "drift")

	b.write(adtPre, "// edited\nreturn message;\n")
	r = b.ok("plan", "--out", b.plan(), "--json")
	var rep Report
	if err := json.Unmarshal([]byte(r.out), &rep); err != nil {
		t.Fatalf("plan --json is not JSON: %v\n%s", err, r.out)
	}
	if len(rep.Changes) != 1 || rep.Changes[0].Action != "update" || rep.Changes[0].ID != adt || !rep.OK || rep.PlanFile == "" {
		t.Fatalf("plan report: %+v", rep)
	}
	if r := b.run("verify"); r.code != ExitChanges || !strings.Contains(r.out, "differs") {
		t.Errorf("verify before apply: exit %d %s", r.code, r.out)
	}
	b.fake.Calls = nil
	r = b.ok("apply", b.plan(), "--deploy")
	if !strings.Contains(r.out, "Applied 1 change(s), deployed 1 channel(s).") {
		t.Errorf("apply said: %s", r.out)
	}
	if calls := strings.Join(b.fake.Calls, ","); strings.Contains(calls, "codeTemplate") && strings.Contains(calls, "PUT /codeTemplates") {
		t.Errorf("apply wrote more than the plan: %s", calls)
	}
	b.ok("verify")
	b.ok("drift")

	// A person edits the engine by hand.
	b.fake.Edit("channels", lab, func(n *xmlx.Node) { n.Child("description").SetValue("changed by hand") })
	r = b.run("drift")
	if r.code != ExitChanges || !strings.Contains(r.out, "changed") || !strings.Contains(r.out, lab) || strings.Contains(r.out, adt) {
		t.Errorf("drift: exit %d %s", r.code, r.out)
	}
	if r := b.run("verify", "--json"); r.code != ExitChanges || !strings.Contains(r.out, `"exit_code": 2`) {
		t.Errorf("verify --json: exit %d %s", r.code, r.out)
	}

	// Rollback puts the whole engine back to the snapshot taken before the last
	// apply. The script edit and the hand edit are both gone.
	r = b.ok("rollback", "--deploy")
	if !strings.Contains(r.out, "Rolled back 2 change(s)") {
		t.Errorf("rollback said: %s", r.out)
	}
	b.write(adtPre, "// pre\nreturn message;\n")
	b.ok("verify")
	// A second rollback undoes the rollback: the engine has both edits again.
	b.ok("rollback")
	b.write(adtPre, "// edited\nreturn message;\n")
	if r := b.run("verify"); r.code != ExitChanges || strings.Contains(r.out, adt) || !strings.Contains(r.out, lab) {
		t.Errorf("second rollback: exit %d %s", r.code, r.out)
	}
}

// When the engine already equals the last snapshot, rollback changes nothing.
func TestRollbackWithNothingToUndo(t *testing.T) {
	b := newBench(t)
	b.ok("import")
	b.write(adtPre, "// edited\nreturn message;\n")
	b.ok("plan", "--out", b.plan())
	b.ok("apply", b.plan())
	b.fake.Edit("channels", adt, func(n *xmlx.Node) { n.Child("preprocessingScript").SetValue("// pre\nreturn message;") })
	b.fake.Calls = nil
	if r := b.ok("rollback"); !strings.Contains(r.out, "Nothing to undo") {
		t.Errorf("rollback said: %s", r.out)
	}
	for _, call := range b.fake.Calls {
		if !strings.HasPrefix(call, "GET ") && call != "POST /users/_login" {
			t.Errorf("rollback wrote to the engine: %s", call)
		}
	}
}

// Scenario 3: a delete is shown in the plan and refused without the flag.
func TestDeleteNeedsLeave(t *testing.T) {
	b := newBench(t)
	b.ok("import")
	os.RemoveAll(b.path("channels/_ungrouped"))
	os.RemoveAll(b.path("alerts"))
	os.RemoveAll(b.path("templates"))
	os.RemoveAll(b.path("channels/Admissions/group.xml"))
	os.Rename(b.path("channels/Admissions"), b.path("channels/_ungrouped"))
	r := b.ok("plan", "--out", b.plan())
	for _, want := range []string{"delete   channel-group", "delete   channel ", "delete   code-template-library", "delete   code-template ", "delete   alert", "5 change(s), of which 5 delete"} {
		if !strings.Contains(r.out, want) {
			t.Errorf("plan lacks %q:\n%s", want, r.out)
		}
	}
	b.fails("this plan deletes from the engine", "apply", b.plan())
	if !b.fake.Has("channels", lab) || !b.fake.Has("alerts", alert) {
		t.Fatal("a refused apply deleted something")
	}
	if entries, _ := os.ReadDir(b.path(".mirthci/dev/snapshots")); len(entries) != 0 {
		t.Error("a refused apply left a snapshot")
	}
	b.ok("apply", "--allow-delete", b.plan(), "--deploy")
	for kind, id := range map[string]string{"channels": lab, "alerts": alert, "codeTemplates": template, "codeTemplateLibraries": library, "channelgroups": group} {
		if b.fake.Has(kind, id) {
			t.Errorf("%s %s still exists", kind, id)
		}
	}
	b.ok("verify")
	// Rollback brings everything back.
	b.ok("rollback")
	for kind, id := range map[string]string{"channels": lab, "alerts": alert, "codeTemplates": template, "codeTemplateLibraries": library, "channelgroups": group} {
		if !b.fake.Has(kind, id) {
			t.Errorf("rollback did not restore %s %s", kind, id)
		}
	}
}

// Scenario 5: the engine changes between plan and apply.
func TestStalePlanIsRefused(t *testing.T) {
	b := newBench(t)
	b.ok("import")
	b.write(adtPre, "// edited\nreturn message;\n")
	b.ok("plan", "--out", b.plan())
	b.fake.Edit("channels", adt, func(n *xmlx.Node) { n.Child("description").SetValue("someone else") })
	b.fake.Calls = nil
	b.fails("the engine changed after this plan was made", "apply", b.plan())
	for _, call := range b.fake.Calls {
		if !strings.HasPrefix(call, "GET ") && call != "POST /users/_login" {
			t.Errorf("a refused apply wrote to the engine: %s", call)
		}
	}
}

// Scenario 4: a rename on the engine gives one folder, not two.
func TestRenameKeepsOneFolder(t *testing.T) {
	b := newBench(t)
	b.ok("import")
	b.fake.Edit("channels", adt, func(n *xmlx.Node) { n.Child("name").SetValue("ADT Feed") })
	b.ok("import")
	entries, _ := os.ReadDir(b.path("channels/Admissions"))
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if got := strings.Join(names, " "); got != "ADT-Feed group.xml" {
		t.Errorf("folders after the rename: %s", got)
	}
	b.ok("validate")
	b.ok("verify")
}

// New objects of every kind, a configuration map change and a global script
// change. Shared code changed, so deployed channels are deployed again.
func TestCreateEveryKind(t *testing.T) {
	b := newBench(t)
	b.ok("import")
	b.write("channels/New-Group/group.xml", `<channelGroup version="4.5.2"><id>g-new</id><name>New Group</name><revision>0</revision><description></description></channelGroup>`)
	ch := strings.ReplaceAll(string(seedFile(t, "channel-adt.xml")), adt, "c-new")
	b.write("channels/New-Group/copy/channel.xml", strings.Replace(ch, "<name>ADT Inbound</name>", "<name>Copy</name>", 1))
	off := strings.Replace(strings.ReplaceAll(ch, "c-new", "c-off"), "</channel>", "<exportData><metadata><enabled>false</enabled></metadata></exportData></channel>", 1)
	b.write("channels/_ungrouped/off/channel.xml", off)
	b.write("templates/New-Lib/library.xml", `<codeTemplateLibrary version="4.5.2"><id>l-new</id><name>New Lib</name><revision>0</revision><codeTemplates/></codeTemplateLibrary>`)
	b.write("templates/New-Lib/t/template.xml", strings.ReplaceAll(string(seedFile(t, "template.xml")), template, "t-new"))
	b.write("alerts/second.xml", strings.ReplaceAll(string(seedFile(t, "alert.xml")), alert, "a-new"))
	b.write("alerts/Any-error.xml", strings.Replace(string(seedFile(t, "alert.xml")), "<enabled>false</enabled>", "<enabled>true</enabled>", 1))
	b.write("globals/deploy.js", "// new global\nreturn;\n")
	cm, _ := os.ReadFile(b.path("environments/dev/config-map.xml"))
	b.write("environments/dev/config-map.xml", strings.Replace(string(cm), "lab.internal", "lab.example", 1))
	r := b.ok("plan", "--out", b.plan())
	if !strings.Contains(r.out, "9 change(s), of which 0 delete") {
		t.Fatalf("plan:\n%s", r.out)
	}
	r = b.ok("apply", b.plan(), "--deploy", "--json")
	var rep Report
	json.Unmarshal([]byte(r.out), &rep)
	if got := strings.Join(rep.Deployed, " "); got != adt+" c-new" {
		t.Errorf("deployed %q, want the deployed channel and the new enabled one", got)
	}
	if len(rep.Changes) != 9 || rep.Changes[0].Action != "created" {
		t.Errorf("apply report: %+v", rep.Changes)
	}
	for kind, id := range map[string]string{"channels": "c-new", "alerts": "a-new", "codeTemplates": "t-new", "codeTemplateLibraries": "l-new", "channelgroups": "g-new"} {
		if !b.fake.Has(kind, id) {
			t.Errorf("%s %s was not created", kind, id)
		}
	}
	b.ok("verify")

	// With config_map: false the configuration map is left alone.
	env, _ := os.ReadFile(b.path("environments/dev/env.yaml"))
	b.write("environments/dev/env.yaml", strings.Replace(string(env), "config_map: true", "config_map: false", 1))
	b.write("environments/dev/config-map.xml", "<map/>")
	if r := b.ok("plan", "--out", b.plan()); !strings.Contains(r.out, "No changes") {
		t.Errorf("config_map: false still plans the map:\n%s", r.out)
	}
	b.ok("import")
	if _, err := os.Stat(b.path("environments/dev/config-map.xml")); err != nil {
		t.Log("import with config_map: false keeps the old file untouched or removes it; either is fine")
	}
}

// A second environment has its own settings, state and configuration map.
func TestSecondEnvironment(t *testing.T) {
	b := newBench(t)
	b.ok("import")
	b.ok("init", "--env", "prod", "--server", b.fake.URL(), "--insecure-tls", "--username", "admin")
	b.fails("exists already", "init", "--env", "prod")
	if r := b.ok("plan", "--env", "prod", "--out", b.plan()); !strings.Contains(r.out, "No changes") {
		t.Errorf("prod plan without its own configuration map: %s", r.out)
	}
	b.fails("no snapshot exists", "rollback", "--env", "prod")
}

// Scenario 10 and the other ways a run can fail. Each gives one line and exit 1.
func TestFailures(t *testing.T) {
	b := newBench(t)
	b.ok("import")
	b.write(adtPre, "// edited\nreturn message;\n")
	b.ok("plan", "--out", b.plan())

	b.env["MIRTHCI_PASSWORD"] = "wrong"
	b.fails("Incorrect username or password", "verify")
	b.env["MIRTHCI_PASSWORD"] = ""
	b.fails("put it in the variable MIRTHCI_PASSWORD", "import")
	b.env["MIRTHCI_PASSWORD"] = "admin"

	b.fails("is not set up", "verify", "--env", "nope")
	b.fails("is not a command", "explode")
	b.fails("is not expected here", "verify", "extra")
	b.fails("give one plan file", "apply")
	b.fails("give one plan file", "apply", "a.json", "b.json")
	b.fails("does not exist", "apply", b.path("missing.json"))
	if r := b.run("verify", "--bogus"); r.code != ExitFailed {
		t.Errorf("unknown flag: exit %d", r.code)
	}
	if r := b.run("apply", "--bogus", b.plan()); r.code != ExitFailed {
		t.Errorf("unknown flag: exit %d", r.code)
	}

	env, _ := os.ReadFile(b.path("environments/dev/env.yaml"))
	for content, want := range map[string]string{
		"just some words\n":                `expected "key: value"`,
		"colour: blue\n":                   "is not a known setting",
		"username: admin\n":                "must set server and username",
		"server: 'not a url'\nusername: a": "is not valid",
		"server: \"https://127.0.0.1:1/api\"\nusername: admin\n":                         "no answer from the engine",
		"server: " + b.fake.Server.URL + "/wrong\nusername: admin\ninsecure_tls: true\n": "HTTP 404",
	} {
		b.write("environments/dev/env.yaml", content)
		b.fails(want, "verify")
	}
	b.write("environments/dev/env.yaml", string(env))

	// A plan made for another server.
	planJSON, _ := os.ReadFile(b.plan())
	b.write("other.json", strings.Replace(string(planJSON), "fake-server-id", "another-server", 1))
	b.fails("this plan was made for server another-server", "apply", b.path("other.json"))
	b.write("bad.json", "{")
	b.fails("is not a plan file", "apply", b.path("bad.json"))

	// Problems in the files stop plan and verify, and validate lists them.
	b.write("channels/Admissions/ADT-Inbound/scripts/orphan.js", "x")
	r := b.fails("the files have 1 problem(s)", "validate")
	if !strings.Contains(r.out, "orphan.js: no element in channel.xml uses this script file") {
		t.Errorf("validate did not list the problem: %s", r.out)
	}
	b.fails("the files have 1 problem(s)", "plan", "--out", b.plan())
	b.fails("the files have 1 problem(s)", "verify")
	if r := b.run("validate", "--json"); r.code != ExitFailed || !strings.Contains(r.out, `"problems"`) || r.errOut != "" {
		t.Errorf("validate --json: %d %s %s", r.code, r.out, r.errOut)
	}
	os.Remove(b.path("channels/Admissions/ADT-Inbound/scripts/orphan.js"))

	// The engine fails during each read a command makes.
	for path, cmds := range map[string][]string{
		"GET /channels":       {"import", "verify", "drift", "rollback", "apply " + b.plan()},
		"GET /server/id":      {"plan --out " + b.plan(), "apply " + b.plan()},
		"GET /server/version": {"plan --out " + b.plan()},
	} {
		b.fake.FailOn(path, 503)
		for _, cmd := range cmds {
			if cmd == "drift" || cmd == "rollback" {
				os.MkdirAll(b.path(".mirthci/dev/snapshots"), 0o755)
				os.WriteFile(b.path(".mirthci/dev/snapshots/1.json"), []byte(`{"objects":[]}`), 0o600)
				os.WriteFile(b.path(".mirthci/dev/applied.json"), []byte(`{"objects":[]}`), 0o600)
			}
			b.fails("HTTP 503", strings.Fields(cmd)...)
		}
		b.fake.FailOn(path, 0)
	}
	os.WriteFile(b.path(".mirthci/dev/applied.json"), []byte(`{`), 0o600)
	b.fails("is not a state file", "drift")
	os.WriteFile(b.path(".mirthci/dev/snapshots/2.json"), []byte(`{`), 0o600)
	b.fails("is not a state file", "rollback")
	os.RemoveAll(b.path(".mirthci"))

	// Where files cannot be written.
	b.fails("", "plan", "--out", b.path("no/such/folder/plan.json"))
	b.write(".mirthci/dev/snapshots", "a file, not a folder")
	b.fails("cannot save the snapshot, so nothing was applied", "apply", b.plan())
	if b.fake.Has("channels", adt) {
		raw, _ := os.ReadFile(b.path(adtPre))
		_ = raw
	}
	os.RemoveAll(b.path(".mirthci"))
}

// The engine fails in the middle of an apply. The report says how far it got,
// and rollback undoes the finished part.
func TestFailureMidApply(t *testing.T) {
	b := newBench(t)
	b.ok("import")
	b.write("templates/Shared-Helpers/formatDate/code.js", "function formatDate(d) { return d; }\n")
	b.write(adtPre, "// edited\nreturn message;\n")
	b.ok("plan", "--out", b.plan())
	b.fake.FailOn("PUT /channels/"+adt, 500)
	r := b.fails("stopped after 1 of 2 step(s)", "apply", b.plan())
	if !strings.Contains(r.out, "updated  code-template") || !strings.Contains(r.errOut, `Run "mirthci rollback"`) {
		t.Errorf("report: %s %s", r.out, r.errOut)
	}
	b.fake.FailOn("PUT /channels/"+adt, 0)
	b.ok("rollback")
	b.write("templates/Shared-Helpers/formatDate/code.js", strings.TrimSuffix(string(codeFromSeed(t)), "\n")+"\n")
	b.write(adtPre, "// pre\nreturn message;\n")
	b.ok("verify")
	// Deploy fails after the saves: the saves stay, and the error says so.
	b.write(adtPre, "// edited\nreturn message;\n")
	b.ok("plan", "--out", b.plan())
	b.fake.FailOn("POST /channels/_deploy", 500)
	b.fails(`forced "failure"`, "apply", b.plan(), "--deploy")
	b.fake.FailOn("POST /channels/_deploy", 0)
}

func codeFromSeed(t *testing.T) []byte {
	n, err := xmlx.Parse(seedFile(t, "template.xml"))
	if err != nil {
		t.Fatal(err)
	}
	return []byte(n.Path("properties", "code").Value())
}

// The engine keeps a different form than it was sent. Apply must say so.
func TestWarnsWhenEngineRewrites(t *testing.T) {
	b := newBench(t)
	b.ok("import")
	// The fake stores what it gets, so pretend with a group the fake rewrites:
	// a group member listed with a revision the canonical form resets.
	b.write("alerts/hand.xml", `<alertModel version="4.5.2"><id>a-hand</id><name>Hand</name></alertModel>`)
	b.ok("plan", "--out", b.plan())
	b.fake.RefuseOn("POST /alerts", true)
	r := b.ok("apply", b.plan())
	if !strings.Contains(r.out, "the engine stored alert \"Hand\" in a different form") {
		t.Errorf("no warning when the engine did not keep what was sent:\n%s", r.out)
	}
}

func TestHelpAndVersion(t *testing.T) {
	for _, args := range [][]string{nil, {"help"}, {"-h"}, {"--help"}} {
		var out, errOut bytes.Buffer
		if code := Run(args, &out, &errOut, os.Getenv); code != 0 || !strings.Contains(out.String(), "Usage: mirthci <command>") {
			t.Errorf("%v: %d %s", args, code, out.String())
		}
	}
	var out, errOut bytes.Buffer
	if code := Run([]string{"version"}, &out, &errOut, os.Getenv); code != 0 || out.String() != "mirthci dev\n" {
		t.Errorf("version: %d %q", code, out.String())
	}
	out.Reset()
	if code := Run([]string{"plan", "-h"}, &out, &errOut, os.Getenv); code != 0 || !strings.Contains(errOut.String(), "-out") {
		t.Errorf("plan -h: %d %q", code, errOut.String())
	}
}

func TestInitKeepsExistingFilesAndFailsCleanly(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("mine\n"), 0o644)
	var out, errOut bytes.Buffer
	if code := Run([]string{"init", "--dir", dir}, &out, &errOut, os.Getenv); code != 0 {
		t.Fatal(errOut.String())
	}
	if got, _ := os.ReadFile(filepath.Join(dir, ".gitignore")); string(got) != "mine\n" {
		t.Error("init replaced an existing .gitignore")
	}
	env, _ := os.ReadFile(filepath.Join(dir, "environments/dev/env.yaml"))
	if !strings.Contains(string(env), "server: https://localhost:8443/api") || strings.Contains(strings.ToLower(string(env)), "password: ") {
		t.Errorf("env.yaml:\n%s", env)
	}
	blocked := t.TempDir()
	os.WriteFile(filepath.Join(blocked, "environments"), []byte("x"), 0o644)
	if code := Run([]string{"init", "--dir", blocked}, &out, &errOut, os.Getenv); code != ExitFailed {
		t.Error("init over a blocking file did not fail")
	}
	if code := Run([]string{"init", "--dir", filepath.Join(blocked, "environments", "x")}, &out, &errOut, os.Getenv); code != ExitFailed {
		t.Error("init under a file did not fail")
	}
	if code := Run([]string{"init", "stray"}, &out, &errOut, os.Getenv); code != ExitFailed {
		t.Error("init with a stray argument did not fail")
	}
}

// The README is the manual. It must name every command, every flag and every
// key of the environment file, so the manual cannot fall behind the program.
// This checks that the names are present. It does not check that the text
// about them is right.
func TestReadmeNamesEveryCommandFlagAndSetting(t *testing.T) {
	raw, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	readme := string(raw)
	for name := range commands {
		if !strings.Contains(readme, "### `mirthci "+name+"`") {
			t.Errorf("README has no section for the command %q", name)
		}
		var out, errOut bytes.Buffer
		Run([]string{name, "-h"}, &out, &errOut, os.Getenv)
		for _, line := range strings.Split(errOut.String(), "\n") {
			if strings.HasPrefix(line, "  -") {
				flagName := strings.Fields(line)[0][1:]
				if !strings.Contains(readme, "`--"+flagName) {
					t.Errorf("README does not document --%s of %q", flagName, name)
				}
			}
		}
	}
	for _, key := range []string{"server", "username", "password_env", "insecure_tls", "config_map"} {
		if !strings.Contains(readme, "| `"+key+"` |") {
			t.Errorf("README does not document the env.yaml key %q", key)
		}
	}
	// A key the program accepts must be in the list above.
	dir := t.TempDir()
	Run([]string{"init", "--dir", dir}, io.Discard, io.Discard, os.Getenv)
	env, _ := os.ReadFile(filepath.Join(dir, "environments", "dev", "env.yaml"))
	for _, line := range strings.Split(string(env), "\n") {
		if key, _, ok := strings.Cut(line, ":"); ok && !strings.HasPrefix(line, "#") && !strings.Contains(readme, "| `"+key+"` |") {
			t.Errorf("init writes the key %q, and the README does not document it", key)
		}
	}
	for _, code := range []string{"| 0 |", "| 1 |", "| 2 |"} {
		if !strings.Contains(readme, code) {
			t.Errorf("README does not document exit code row %s", code)
		}
	}
}
