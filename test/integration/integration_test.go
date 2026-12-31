//go:build integration

// Package integration runs the commands against real engines. It needs the
// engines from scripts/engines-up.sh. Each test resets the engine it uses, so
// never point it at an engine whose content matters.
package integration

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/Nirmitee-tech/mirthci/internal/cli"
	"github.com/Nirmitee-tech/mirthci/internal/engine"
	"github.com/Nirmitee-tech/mirthci/internal/state"
	"github.com/Nirmitee-tech/mirthci/internal/xmlx"
)

const (
	adt      = "11111111-1111-4111-8111-111111111111"
	lab      = "22222222-2222-4222-8222-222222222222"
	template = "44444444-4444-4444-8444-444444444444"
	alert    = "66666666-6666-4666-8666-666666666666"
	adtDir   = "channels/Admissions/ADT-Inbound"
	adtPre   = adtDir + "/scripts/preprocessor.js"
)

const defaultGlobals = `<map>
  <entry>
    <string>Deploy</string>
    <string>return;</string>
  </entry>
  <entry>
    <string>Undeploy</string>
    <string>return;</string>
  </entry>
  <entry>
    <string>Preprocessor</string>
    <string>return message;</string>
  </entry>
  <entry>
    <string>Postprocessor</string>
    <string>return;</string>
  </entry>
</map>`

// engines returns name -> API URL. The default matches scripts/engines-up.sh.
func engines() [][2]string {
	spec := os.Getenv("MIRTHCI_TEST_ENGINES")
	if spec == "" {
		spec = "oie-4.5.2=https://localhost:18443/api,mirth-connect-4.5.2=https://localhost:28443/api"
	}
	var out [][2]string
	for _, part := range strings.Split(spec, ",") {
		name, url, _ := strings.Cut(part, "=")
		out = append(out, [2]string{name, url})
	}
	return out
}

type lab_ struct {
	t   *testing.T
	url string
	c   *engine.Client
	dir string
}

func open(t *testing.T, url string) *lab_ {
	t.Helper()
	c, err := engine.New(engine.Options{URL: url, InsecureTLS: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Login("admin", "admin"); err != nil {
		t.Fatalf("the test engine at %s is not reachable. Run scripts/engines-up.sh first. %v", url, err)
	}
	return &lab_{t: t, url: url, c: c}
}

func (l *lab_) must(err error) {
	l.t.Helper()
	if err != nil {
		l.t.Fatal(err)
	}
}

func (l *lab_) state() state.State {
	l.t.Helper()
	raw, err := l.c.Fetch()
	l.must(err)
	s, err := state.FromServer(raw)
	l.must(err)
	return s
}

func (l *lab_) deployed() []string {
	l.t.Helper()
	b, err := l.c.Statuses()
	l.must(err)
	root, err := xmlx.Parse(b)
	l.must(err)
	var ids []string
	for _, st := range root.Children {
		ids = append(ids, st.Child("channelId").Value())
	}
	sort.Strings(ids)
	return ids
}

// reset empties the engine.
func (l *lab_) reset() {
	l.t.Helper()
	if ids := l.deployed(); len(ids) > 0 {
		l.must(l.c.Undeploy(ids))
	}
	s := l.state()
	removed := "<set>"
	for _, g := range s.Of(state.Group) {
		removed += "<string>" + g.ID + "</string>"
	}
	l.must(l.c.SaveGroups([]byte("<set/>"), []byte(removed+"</set>")))
	for _, o := range s.Of(state.Channel) {
		l.must(l.c.DeleteChannel(o.ID))
	}
	l.must(l.c.SaveLibraries([]byte("<list/>")))
	for _, o := range s.Of(state.Template) {
		l.must(l.c.DeleteTemplate(o.ID))
	}
	for _, o := range s.Of(state.Alert) {
		l.must(l.c.DeleteAlert(o.ID))
	}
	l.must(l.c.SaveConfigMap([]byte("<map/>")))
	l.must(l.c.SaveGlobalScripts([]byte(defaultGlobals)))
	if left := l.state(); len(left.Objects) != 2 {
		l.t.Fatalf("reset left %d objects on the engine", len(left.Objects))
	}
}

func seedFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("seed", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// fresh resets the engine, loads the seed content, and imports it into a new
// project folder.
func (l *lab_) fresh() {
	l.t.Helper()
	l.reset()
	l.must(l.c.SaveChannel(adt, seedFile(l.t, "channel-adt.xml"), false))
	l.must(l.c.SaveChannel(lab, seedFile(l.t, "channel-lab.xml"), false))
	l.must(l.c.SaveGroups(seedFile(l.t, "groups.xml"), []byte("<set/>")))
	l.must(l.c.SaveTemplate(template, seedFile(l.t, "template.xml")))
	l.must(l.c.SaveLibraries(seedFile(l.t, "libraries.xml")))
	l.must(l.c.SaveAlert(alert, seedFile(l.t, "alert.xml"), false))
	l.must(l.c.SaveConfigMap(seedFile(l.t, "configmap.xml")))
	l.must(l.c.Deploy([]string{adt}))
	l.dir = l.t.TempDir()
	l.ok("init", "--server", l.url, "--insecure-tls")
	l.ok("import")
}

type result struct {
	code        int
	out, errOut string
}

func (l *lab_) run(args ...string) result {
	l.t.Helper()
	var out, errOut bytes.Buffer
	full := append([]string{args[0], "--dir", l.dir}, args[1:]...)
	code := cli.Run(full, &out, &errOut, func(k string) string {
		if k == "MIRTHCI_PASSWORD" {
			return "admin"
		}
		return os.Getenv(k)
	})
	return result{code, out.String(), errOut.String()}
}

func (l *lab_) ok(args ...string) result {
	l.t.Helper()
	r := l.run(args...)
	if r.code != cli.ExitOK {
		l.t.Fatalf("mirthci %s: exit %d\nstdout: %s\nstderr: %s", strings.Join(args, " "), r.code, r.out, r.errOut)
	}
	return r
}

func (l *lab_) fails(want string, args ...string) result {
	l.t.Helper()
	r := l.run(args...)
	if r.code != cli.ExitFailed || !strings.Contains(r.errOut, want) || strings.Count(strings.TrimSpace(r.errOut), "\n") > 0 {
		l.t.Fatalf("mirthci %s: exit %d, want exit 1 and one line with %q\nstdout: %s\nstderr: %s", strings.Join(args, " "), r.code, want, r.out, r.errOut)
	}
	return r
}

func (l *lab_) path(rel string) string { return filepath.Join(l.dir, filepath.FromSlash(rel)) }

func (l *lab_) write(rel, content string) {
	l.t.Helper()
	l.must(os.MkdirAll(filepath.Dir(l.path(rel)), 0o755))
	l.must(os.WriteFile(l.path(rel), []byte(content), 0o644))
}

func (l *lab_) read(rel string) string {
	l.t.Helper()
	b, err := os.ReadFile(l.path(rel))
	l.must(err)
	return string(b)
}

func (l *lab_) plan() string { return filepath.Join(l.dir, "plan.json") }

// tree returns path -> content hash for the folders MirthCI owns.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, root := range []string{"channels", "templates", "alerts", "globals", "environments/dev/config-map.xml"} {
		filepath.WalkDir(filepath.Join(dir, filepath.FromSlash(root)), func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			b, _ := os.ReadFile(p)
			sum := sha256.Sum256(b)
			rel, _ := filepath.Rel(dir, p)
			out[filepath.ToSlash(rel)] = hex.EncodeToString(sum[:])
			return nil
		})
	}
	return out
}

func sameTree(t *testing.T, got, want map[string]string, what string) {
	t.Helper()
	for p, h := range want {
		if got[p] != h {
			t.Errorf("%s: %s differs or is missing", what, p)
		}
	}
	for p := range got {
		if _, ok := want[p]; !ok {
			t.Errorf("%s: unexpected file %s", what, p)
		}
	}
}

func sameState(t *testing.T, got, want state.State, what string) {
	t.Helper()
	if len(got.Objects) != len(want.Objects) {
		t.Errorf("%s: %d objects, want %d", what, len(got.Objects), len(want.Objects))
	}
	for _, w := range want.Objects {
		if g, ok := got.Get(w.Kind, w.ID); !ok || g.Hash() != w.Hash() {
			t.Errorf("%s: %s %q differs", what, w.Kind, w.Name)
		}
	}
}

func TestEngines(t *testing.T) {
	for _, e := range engines() {
		t.Run(e[0], func(t *testing.T) {
			l := open(t, e[1])
			scenarios := []struct {
				name string
				fn   func(*testing.T, *lab_)
			}{
				{"1 import everything", scenarioImport},
				{"2 one edit is one change", scenarioOneEdit},
				{"3 delete needs leave", scenarioDelete},
				{"4 rename keeps one folder", scenarioRename},
				{"5 stale plan is refused", scenarioStale},
				{"6 hand edit shows as drift", scenarioDrift},
				{"7 rollback restores the engine", scenarioRollback},
				{"8 hard names and characters", scenarioHardNames},
				{"10 failures are one line", scenarioFailures},
				{"every kind can be created", scenarioCreateEveryKind},
			}
			for _, s := range scenarios {
				t.Run(s.name, func(t *testing.T) {
					l.t = t
					l.fresh()
					s.fn(t, l)
				})
			}
		})
	}
}

func scenarioImport(t *testing.T, l *lab_) {
	for _, f := range []string{adtDir + "/channel.xml", adtPre, adtDir + "/scripts/source-transformer-0-Set-patient-id.js", adtDir + "/scripts/dest-1-Log-it-connector.js",
		"channels/Admissions/group.xml", "channels/_ungrouped/Lab-Results-100-ü-v1.2/channel.xml", "templates/Shared-Helpers/library.xml",
		"templates/Shared-Helpers/formatDate/code.js", "alerts/Any-error.xml", "globals/deploy.js", "environments/dev/config-map.xml"} {
		if _, err := os.Stat(l.path(f)); err != nil {
			t.Errorf("missing %s", f)
		}
	}
	if got := l.read("templates/Shared-Helpers/formatDate/code.js"); !strings.Contains(got, `Uses "quotes" & 'apostrophes'.`) {
		t.Errorf("code.js is not plain text:\n%s", got)
	}
	l.ok("validate")
	l.ok("verify")
	if r := l.ok("plan", "--out", l.plan()); !strings.Contains(r.out, "No changes") {
		t.Errorf("plan on an unchanged engine: %s", r.out)
	}
	before := tree(t, l.dir)
	l.ok("import")
	sameTree(t, tree(t, l.dir), before, "second import")
}

func scenarioOneEdit(t *testing.T, l *lab_) {
	l.write(adtPre, "// edited\nreturn message;\n")
	r := l.ok("plan", "--out", l.plan(), "--json")
	var rep cli.Report
	if err := json.Unmarshal([]byte(r.out), &rep); err != nil {
		t.Fatal(err)
	}
	if len(rep.Changes) != 1 || rep.Changes[0].ID != adt || rep.Changes[0].Action != "update" {
		t.Fatalf("plan: %+v", rep.Changes)
	}
	before := l.state()
	r = l.ok("apply", l.plan(), "--deploy")
	if !strings.Contains(r.out, "Applied 1 change(s), deployed 1 channel(s).") || strings.Contains(r.out, "warning") {
		t.Errorf("apply said: %s", r.out)
	}
	after := l.state()
	for _, o := range before.Objects {
		a, _ := after.Get(o.Kind, o.ID)
		if (o.ID == adt) == (a.Hash() == o.Hash()) {
			t.Errorf("%s %q: changed = %v", o.Kind, o.Name, a.Hash() != o.Hash())
		}
	}
	if got := strings.Join(l.deployed(), " "); got != adt {
		t.Errorf("deployed: %s", got)
	}
	l.ok("verify")
	l.ok("drift")
}

func scenarioDelete(t *testing.T, l *lab_) {
	l.must(l.c.Deploy([]string{lab}))
	l.must(os.RemoveAll(l.path("channels/_ungrouped")))
	l.must(os.RemoveAll(l.path("alerts")))
	r := l.ok("plan", "--out", l.plan())
	if !strings.Contains(r.out, "2 change(s), of which 2 delete") {
		t.Fatalf("plan: %s", r.out)
	}
	before := l.state()
	l.fails("this plan deletes from the engine", "apply", l.plan())
	sameState(t, l.state(), before, "after the refused apply")
	l.ok("apply", l.plan(), "--allow-delete")
	after := l.state()
	if _, ok := after.Get(state.Channel, lab); ok {
		t.Error("the channel is still on the engine")
	}
	if _, ok := after.Get(state.Alert, alert); ok {
		t.Error("the alert is still on the engine")
	}
	if got := strings.Join(l.deployed(), " "); got != adt {
		t.Errorf("deployed after deleting a deployed channel: %s", got)
	}
	l.ok("verify")
}

func scenarioRename(t *testing.T, l *lab_) {
	renamed := strings.Replace(string(seedFile(t, "channel-adt.xml")), "<name>ADT Inbound</name>", "<name>ADT Feed</name>", 1)
	l.must(l.c.SaveChannel(adt, []byte(renamed), true))
	l.ok("import")
	entries, _ := os.ReadDir(l.path("channels/Admissions"))
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if got := strings.Join(names, " "); got != "ADT-Feed group.xml" {
		t.Errorf("folders after the rename: %s", got)
	}
	l.ok("validate")
	l.ok("verify")
}

func scenarioStale(t *testing.T, l *lab_) {
	l.write(adtPre, "// edited\nreturn message;\n")
	l.ok("plan", "--out", l.plan())
	byHand := strings.Replace(string(seedFile(t, "channel-adt.xml")), "routes them", "changed by a person", 1)
	l.must(l.c.SaveChannel(adt, []byte(byHand), true))
	before := l.state()
	l.fails("the engine changed after this plan was made", "apply", l.plan())
	sameState(t, l.state(), before, "after the refused apply")
}

func scenarioDrift(t *testing.T, l *lab_) {
	l.write(adtPre, "// edited\nreturn message;\n")
	l.ok("plan", "--out", l.plan())
	l.ok("apply", l.plan())
	l.ok("drift")
	byHand := strings.Replace(string(seedFile(t, "channel-lab.xml")), "routes them", "changed by a person", 1)
	l.must(l.c.SaveChannel(lab, []byte(byHand), true))
	l.must(l.c.DeleteAlert(alert))
	r := l.run("drift")
	if r.code != cli.ExitChanges || !strings.Contains(r.out, "changed  channel") || !strings.Contains(r.out, lab) || !strings.Contains(r.out, "removed  alert") || strings.Contains(r.out, adt) {
		t.Errorf("drift: exit %d\n%s", r.code, r.out)
	}
}

func scenarioRollback(t *testing.T, l *lab_) {
	before := l.state()
	l.write(adtPre, "// edited\nreturn message;\n")
	l.write("templates/Shared-Helpers/formatDate/code.js", "function formatDate(d) { return String(d); }\n")
	l.write("globals/deploy.js", "// changed global\nreturn;\n")
	l.write("environments/dev/config-map.xml", strings.Replace(l.read("environments/dev/config-map.xml"), "lab.internal", "lab.example", 1))
	l.must(os.RemoveAll(l.path("alerts")))
	l.must(os.RemoveAll(l.path("channels/_ungrouped")))
	l.ok("plan", "--out", l.plan())
	r := l.ok("apply", l.plan(), "--allow-delete", "--deploy")
	if !strings.Contains(r.out, "Applied 6 change(s)") {
		t.Fatalf("apply: %s", r.out)
	}
	l.ok("verify")
	l.ok("rollback", "--deploy")
	sameState(t, l.state(), before, "after rollback")
}

func scenarioHardNames(t *testing.T, l *lab_) {
	base := l.read(adtDir + "/channel.xml")
	names := []string{`a/b\c`, "100% done", "ends with dot.", "CON", strings.Repeat("N", 40), "ünï 日本 😀", "tab\there", `amp & <tag> "q" 'a'`, " lead and trail "}
	script := "line one\r\nline two\ttab\n\x01 control \u0085 next-line \u00a0 nbsp\nü 日本 😀 <a href=\"x\">&amp; 'q'</a>\n\n  indented  \n\n"
	for i, n := range names {
		id := "aaaaaaaa-0000-4000-8000-00000000000" + string(rune('0'+i))
		dir := "channels/_ungrouped/hard-" + string(rune('0'+i))
		xml := strings.Replace(strings.ReplaceAll(base, adt, id), "<name>ADT Inbound</name>", "<name>"+xmlx.Escape(n)+"</name>", 1)
		l.write(dir+"/channel.xml", xml)
		for _, f := range []string{"deploy.js", "undeploy.js", "postprocessor.js", "source-filter-0-Only-A01.js", "source-transformer-0-Set-patient-id.js", "dest-1-Log-it-connector.js"} {
			l.write(dir+"/scripts/"+f, l.read(adtDir+"/scripts/"+f))
		}
		l.write(dir+"/scripts/preprocessor.js", "// "+script)
	}
	l.ok("validate")
	l.ok("plan", "--out", l.plan())
	r := l.ok("apply", l.plan())
	if !strings.Contains(r.out, "Applied 9 change(s)") || strings.Contains(r.out, "warning") {
		t.Fatalf("apply: %s", r.out)
	}
	l.ok("verify")
	// A new folder, filled only from the engine, must hold the same names and
	// the same script bytes.
	l.dir = t.TempDir()
	l.ok("init", "--server", l.url, "--insecure-tls")
	l.ok("import")
	l.ok("validate")
	l.ok("verify")
	found := 0
	stored := l.state()
	for i, n := range names {
		o, ok := stored.Get(state.Channel, "aaaaaaaa-0000-4000-8000-00000000000"+string(rune('0'+i)))
		if !ok || o.Name != n {
			t.Errorf("name %q came back as %q", n, o.Name)
		}
	}
	filepath.WalkDir(l.path("channels/_ungrouped"), func(p string, d os.DirEntry, _ error) error {
		if d != nil && d.Name() == "preprocessor.js" {
			b, _ := os.ReadFile(p)
			if string(b) == "// "+script {
				found++
			}
		}
		return nil
	})
	if found != len(names) {
		t.Errorf("%d of %d scripts came back byte for byte", found, len(names))
	}
}

func scenarioFailures(t *testing.T, l *lab_) {
	env := l.read("environments/dev/env.yaml")
	l.write("environments/dev/env.yaml", strings.Replace(env, "username: admin", "username: nobody", 1))
	l.fails("Incorrect username or password", "verify")
	l.write("environments/dev/env.yaml", strings.Replace(env, "/api", "/wrong", 1))
	l.fails("the engine answered HTTP", "verify")
	l.write("environments/dev/env.yaml", "server: https://127.0.0.1:1/api\nusername: admin\n")
	l.fails("no answer from the engine", "verify")
	l.write("environments/dev/env.yaml", strings.Replace(env, "insecure_tls: true", "insecure_tls: false", 1))
	l.fails("no answer from the engine", "verify")
	l.write("environments/dev/env.yaml", env)

	// A name the engine refuses: over 40 characters.
	xml := l.read(adtDir + "/channel.xml")
	l.write(adtDir+"/channel.xml", strings.Replace(xml, "<name>ADT Inbound</name>", "<name>"+strings.Repeat("L", 41)+"</name>", 1))
	l.ok("plan", "--out", l.plan())
	before := l.state()
	l.fails("save channel "+adt, "apply", l.plan())
	sameState(t, l.state(), before, "after the failed apply")
}

func scenarioCreateEveryKind(t *testing.T, l *lab_) {
	l.write("channels/New-Group/group.xml", `<channelGroup version="4.5.2"><id>77777777-7777-4777-8777-777777777777</id><name>New Group</name><revision>0</revision><description>made in files</description></channelGroup>`)
	const copyID = "88888888-8888-4888-8888-888888888888"
	l.write("channels/New-Group/copy/channel.xml", strings.Replace(strings.ReplaceAll(l.read(adtDir+"/channel.xml"), adt, copyID), "<name>ADT Inbound</name>", "<name>Copy</name>", 1))
	entries, _ := os.ReadDir(l.path(adtDir + "/scripts"))
	for _, e := range entries {
		l.write("channels/New-Group/copy/scripts/"+e.Name(), l.read(adtDir+"/scripts/"+e.Name()))
	}
	// Move the existing ungrouped channel into the existing group.
	l.must(os.Rename(l.path("channels/_ungrouped/Lab-Results-100-ü-v1.2"), l.path("channels/Admissions/lab")))
	const newTemplate = "99999999-9999-4999-8999-999999999999"
	l.write("templates/Shared-Helpers/second/template.xml", strings.Replace(strings.ReplaceAll(l.read("templates/Shared-Helpers/formatDate/template.xml"), template, newTemplate), "<name>formatDate</name>", "<name>second</name>", 1))
	l.write("templates/Shared-Helpers/second/code.js", "function second() { return 2; }\n")
	l.write("alerts/second.xml", strings.Replace(strings.ReplaceAll(l.read("alerts/Any-error.xml"), alert, "abababab-abab-4bab-8bab-abababababab"), "<name>Any error</name>", "<name>Second</name>", 1))
	l.ok("validate")
	r := l.ok("plan", "--out", l.plan())
	for _, want := range []string{"create   code-template ", "update   code-template-library", "create   channel ", "create   channel-group", "update   channel-group", "create   alert"} {
		if !strings.Contains(r.out, want) {
			t.Errorf("plan lacks %q:\n%s", want, r.out)
		}
	}
	r = l.ok("apply", l.plan(), "--deploy")
	if strings.Contains(r.out, "warning") {
		t.Errorf("the engine changed what it was sent:\n%s", r.out)
	}
	if got := strings.Join(l.deployed(), " "); got != adt+" "+copyID {
		t.Errorf("deployed: %s", got)
	}
	l.ok("verify")
	before := tree(t, l.dir)
	l.ok("import")
	after := tree(t, l.dir)
	if len(after) != len(before) {
		t.Errorf("import after apply changed the number of files from %d to %d", len(before), len(after))
	}
	l.ok("verify")
}

// The measure in the requirements: import from one engine, apply to an empty
// engine, import from that one. The two sets of files must be equal. With two
// engine products this also shows they store the same thing.
func TestRoundTripAcrossEngines(t *testing.T) {
	es := engines()
	if len(es) < 2 {
		t.Fatal("this test needs two engines in MIRTHCI_TEST_ENGINES")
	}
	src, dst := open(t, es[0][1]), open(t, es[1][1])
	src.fresh()
	dst.reset()
	// Point the same files at the second engine.
	src.write("environments/dev/env.yaml", strings.Replace(src.read("environments/dev/env.yaml"), es[0][1], es[1][1], 1))
	r := src.ok("plan", "--out", src.plan())
	if !strings.Contains(r.out, "7 change(s), of which 0 delete") {
		t.Fatalf("plan for the empty engine:\n%s", r.out)
	}
	r = src.ok("apply", src.plan(), "--deploy")
	if strings.Contains(r.out, "warning") {
		t.Errorf("the second engine changed what it was sent:\n%s", r.out)
	}
	src.ok("verify")
	dst.dir = t.TempDir()
	dst.ok("init", "--server", es[1][1], "--insecure-tls")
	dst.ok("import")
	sameTree(t, tree(t, dst.dir), tree(t, src.dir), "files from the second engine")
	if got := strings.Join(dst.deployed(), " "); got != adt+" "+lab {
		t.Errorf("deployed on the second engine: %s", got)
	}
}
