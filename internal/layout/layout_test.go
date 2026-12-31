package layout

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/Nirmitee-tech/mirthci/internal/engine"
	"github.com/Nirmitee-tech/mirthci/internal/state"
)

func engineState(t *testing.T) state.State {
	t.Helper()
	rd := func(name string) []byte {
		b, err := os.ReadFile("../xmlx/testdata/" + name + ".xml")
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	s, err := state.FromServer(engine.Raw{Channels: rd("channels"), Groups: rd("channelgroups"), Libraries: rd("codeTemplateLibraries"),
		Templates: rd("codeTemplates"), Alerts: rd("alerts"), GlobalScripts: rd("server_globalScripts"), ConfigMap: rd("server_configurationMap")})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func tree(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(dir, func(p string, d os.DirEntry, _ error) error {
		if !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(out)
	return out
}

func same(t *testing.T, got, want state.State) {
	t.Helper()
	if len(got.Objects) != len(want.Objects) {
		t.Fatalf("got %d objects, want %d", len(got.Objects), len(want.Objects))
	}
	for i, w := range want.Objects {
		if g := got.Objects[i]; g.Kind != w.Kind || g.ID != w.ID || g.XML != w.XML {
			t.Errorf("%s %q differs after the round trip:\n got %s\nwant %s", w.Kind, w.Name, g.XML, w.XML)
		}
	}
}

// What a real engine returned must come back from the files byte for byte.
func TestRoundTripEngineState(t *testing.T) {
	want := engineState(t)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "channels", "old", "gone"), 0o755)
	os.WriteFile(filepath.Join(dir, "channels", "old", "gone", "channel.xml"), []byte("<channel><id>stale</id></channel>"), 0o644)
	os.WriteFile(filepath.Join(dir, "README.md"), []byte("keep"), 0o644)
	if err := Write(dir, "dev", want); err != nil {
		t.Fatal(err)
	}
	files := strings.Join(tree(t, dir), "\n")
	for _, f := range []string{
		"README.md",
		"channels/Admissions/group.xml",
		"channels/Admissions/ADT-Inbound/channel.xml",
		"channels/Admissions/ADT-Inbound/scripts/preprocessor.js",
		"channels/Admissions/ADT-Inbound/scripts/source-transformer-0-Set-patient-id.js",
		"channels/Admissions/ADT-Inbound/scripts/source-filter-0-Only-A01.js",
		"channels/Admissions/ADT-Inbound/scripts/dest-1-Log-it-connector.js",
		"channels/_ungrouped/Lab-Results-100-ü-v1.2/channel.xml",
		"templates/Shared-Helpers/library.xml",
		"templates/Shared-Helpers/formatDate/template.xml",
		"templates/Shared-Helpers/formatDate/code.js",
		"alerts/Any-error.xml",
		"globals/deploy.js", "globals/undeploy.js", "globals/preprocessor.js", "globals/postprocessor.js",
		"environments/dev/config-map.xml",
	} {
		if !strings.Contains("\n"+files+"\n", "\n"+f+"\n") {
			t.Errorf("missing file %s", f)
		}
	}
	if strings.Contains(files, "gone") {
		t.Error("a stale channel folder survived Write")
	}
	code, _ := os.ReadFile(filepath.Join(dir, "templates/Shared-Helpers/formatDate/code.js"))
	if !strings.Contains(string(code), `Uses "quotes" & 'apostrophes'.`) || !strings.HasSuffix(string(code), "}\n") {
		t.Errorf("code.js is not plain text:\n%s", code)
	}
	xml, _ := os.ReadFile(filepath.Join(dir, "channels/Admissions/ADT-Inbound/channel.xml"))
	if !strings.Contains(string(xml), "<preprocessingScript>mirthci:file:scripts/preprocessor.js</preprocessingScript>") {
		t.Error("channel.xml does not reference the script file")
	}
	group, _ := os.ReadFile(filepath.Join(dir, "channels/Admissions/group.xml"))
	if !strings.Contains(string(group), "<channels/>") {
		t.Error("group.xml lists its channels, but folders decide membership")
	}
	got, problems := Read(dir, "dev")
	if len(problems) != 0 {
		t.Fatalf("problems: %v", problems)
	}
	same(t, got, want)

	// Another environment has no configuration map file, so it has none.
	other, _ := Read(dir, "prod")
	if _, ok := other.Get(state.ConfigMap, state.ConfigMapID); ok {
		t.Error("prod got the configuration map of dev")
	}
}

// Moving a channel folder into a group folder changes the group.
func TestFoldersDecideMembership(t *testing.T) {
	dir := t.TempDir()
	if err := Write(dir, "dev", engineState(t)); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "channels/_ungrouped/Lab-Results-100-ü-v1.2"), filepath.Join(dir, "channels/Admissions/lab")); err != nil {
		t.Fatal(err)
	}
	got, problems := Read(dir, "dev")
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	g, _ := got.Get(state.Group, "33333333-3333-4333-8333-333333333333")
	if strings.Count(g.XML, "<channel version=\"4.5.2\">") != 2 || !strings.Contains(g.XML, "22222222-2222-4222-8222-222222222222") {
		t.Errorf("group did not gain the channel:\n%s", g.XML)
	}
}

func obj(kind state.Kind, id, name, body string) state.Object {
	tag := map[state.Kind]string{state.Channel: "channel", state.Group: "channelGroup", state.Template: "codeTemplate", state.Library: "codeTemplateLibrary", state.Alert: "alertModel"}[kind]
	return state.Object{Kind: kind, ID: id, Name: name, XML: "<" + tag + ">\n  <id>" + id + "</id>\n  <name>" + name + "</name>" + body + "\n</" + tag + ">"}
}

// Names that are hard for file systems. The name inside the XML is what counts.
func TestHardNames(t *testing.T) {
	names := []string{"a/b\\c", "100% done", "ends with dot.", "CON", "com1.txt", strings.Repeat("long ", 60), "ünï 日本", "ctl\x01\x7f", "same", "SAME", "same", "", "...", "_ungrouped"}
	var s state.State
	for i, n := range names {
		id := string(rune('a'+i)) + "0000000-0000"
		esc := strings.NewReplacer("&", "&amp;", "\x01", "&#x1;", "\x7f", "&#x7f;").Replace(n)
		s.Add(obj(state.Channel, id, esc, "\n  <deployScript>x</deployScript>"))
		s.Add(obj(state.Alert, id, esc, ""))
	}
	dir := t.TempDir()
	if err := Write(dir, "dev", s); err != nil {
		t.Fatal(err)
	}
	for _, f := range tree(t, dir) {
		for _, part := range strings.Split(f, "/") {
			stem, _, _ := strings.Cut(part, ".")
			if len(part) > 120 || strings.HasSuffix(part, ".") || strings.ContainsAny(part, `\:*?"<>|%`) || windowsReserved[strings.ToUpper(stem)] {
				t.Errorf("unsafe path part %q in %s", part, f)
			}
		}
	}
	if got := len(subdirs(filepath.Join(dir, "channels", ungrouped))); got != len(names) {
		t.Errorf("%d channel folders for %d channels", got, len(names))
	}
	got, problems := Read(dir, "dev")
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	same(t, got, s)
	for in, want := range map[string]string{"": "unnamed", "CON": "x-CON", "a  b": "a-b", "__x__": "x", "nul.tar.gz": "x-nul.tar.gz"} {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
	n := namer{}
	if a, b, c := n.pick("x", ""), n.pick("x", ""), n.pick("X", "12345678-9"); a != "x" || b != "x~2" || c != "X~12345678" {
		t.Errorf("namer gave %q %q %q", a, b, c)
	}
}

func TestProblems(t *testing.T) {
	dir := t.TempDir()
	put := func(path, content string) {
		full := filepath.Join(dir, filepath.FromSlash(path))
		os.MkdirAll(filepath.Dir(full), 0o755)
		os.WriteFile(full, []byte(content), 0o644)
	}
	put("channels/G/one/channel.xml", "<channel><id>1</id><deployScript>mirthci:file:scripts/missing.js</deployScript><undeployScript>mirthci:file:../../x.js</undeployScript></channel>")
	put("channels/G/one/scripts/orphan.js", "x")
	put("channels/G/one/scripts/notes.txt", "x")
	put("channels/G/two/channel.xml", "<channel><id>1</id></channel>")
	put("channels/G/three/readme.txt", "x")
	put("channels/G/four/channel.xml", "<channel><name>no id</name></channel>")
	put("channels/G/five/channel.xml", "<broken")
	put("channels/H/group.xml", "<broken")
	put("channels/_ungrouped/group.xml", "<channelGroup><id>g</id></channelGroup>")
	put("channels/I/group.xml", "<channelGroup><id>i</id></channelGroup>")
	put("alerts/a.xml", "<alertModel/>")
	put("alerts/skip.txt", "x")
	put("alerts/dir/x.xml", "x")
	put("globals/custom.js", "return 1;\n")
	put("globals/readme.md", "x")
	put("globals/sub/x.js", "x")
	put("environments/dev/config-map.xml", "<broken")
	s, problems := Read(dir, "dev")
	var got []string
	for _, p := range problems {
		got = append(got, p.String())
	}
	want := []string{
		"alerts/a.xml: this alert has no <id>",
		"channels/G/five/channel.xml: xml: line 1: <broken> is not closed",
		"channels/G/four/channel.xml: this channel has no <id>",
		"channels/G/one/channel.xml: script file scripts/missing.js is missing",
		"channels/G/one/channel.xml: script reference \"../../x.js\" points outside the folder",
		"channels/G/one/scripts/orphan.js: no element in channel.xml uses this script file",
		"channels/G/three: has no channel.xml",
		"channels/G/two/channel.xml: has the same id as channels/G/one/channel.xml (1)",
		"channels/G: has no group.xml. Put loose items in _ungrouped",
		"channels/H/group.xml: xml: line 1: <broken> is not closed",
		"channels/_ungrouped/group.xml: _ungrouped is for items without a container, so it cannot have group.xml",
		"environments/dev/config-map.xml: xml: line 1: <broken> is not closed",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("problems:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	g, ok := s.Get(state.Globals, state.GlobalsID)
	if !ok || !strings.Contains(g.XML, "<string>custom</string>") || !strings.Contains(g.XML, "<string>return 1;</string>") {
		t.Errorf("custom global script not read: %v", g.XML)
	}
	if i, ok := s.Get(state.Group, "i"); !ok || !strings.Contains(i.XML, "<channels/>") {
		t.Errorf("empty group not read: %v", i.XML)
	}
}

func TestWriteErrors(t *testing.T) {
	bad := state.State{Objects: []state.Object{{Kind: state.Channel, ID: "1", Name: "n", XML: "<broken"}}}
	if err := Write(t.TempDir(), "dev", bad); err == nil {
		t.Error("broken channel XML was written")
	}
	for _, k := range []state.Kind{state.Library, state.Group} {
		if err := Write(t.TempDir(), "dev", state.State{Objects: []state.Object{{Kind: k, ID: "1", XML: "<broken"}}}); err == nil {
			t.Errorf("broken %s XML was written", k)
		}
	}
	if err := Write(t.TempDir(), "dev", state.State{Objects: []state.Object{{Kind: state.Globals, ID: state.GlobalsID, XML: "<broken"}}}); err == nil {
		t.Error("broken globals were written")
	}
	odd := state.State{Objects: []state.Object{{Kind: state.Globals, ID: state.GlobalsID, XML: "<map><entry><string>Deploy</string></entry><entry><string>Mine</string><string>x</string></entry></map>"}}}
	dir := t.TempDir()
	if err := Write(dir, "dev", odd); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(tree(t, dir), " "); got != "globals/Mine.js" {
		t.Errorf("files = %q", got)
	}
	// A file where a folder must go.
	block := t.TempDir()
	os.WriteFile(filepath.Join(block, "environments"), []byte("x"), 0o644)
	if err := Write(block, "dev", engineState(t)); err == nil {
		t.Error("Write over a blocking file gave no error")
	}
}
