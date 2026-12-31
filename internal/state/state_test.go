package state

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Nirmitee-tech/mirthci/internal/engine"
	"github.com/Nirmitee-tech/mirthci/internal/xmlx"
)

func raw(t *testing.T) engine.Raw {
	t.Helper()
	rd := func(name string) []byte {
		b, err := os.ReadFile("../xmlx/testdata/" + name + ".xml")
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	return engine.Raw{Channels: rd("channels"), Groups: rd("channelgroups"), Libraries: rd("codeTemplateLibraries"),
		Templates: rd("codeTemplates"), Alerts: rd("alerts"), GlobalScripts: rd("server_globalScripts"), ConfigMap: rd("server_configurationMap")}
}

func TestFromServer(t *testing.T) {
	s, err := FromServer(raw(t))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, o := range s.Objects {
		got = append(got, string(o.Kind)+"="+o.Name)
	}
	want := "code-template=formatDate code-template-library=Shared Helpers channel=ADT Inbound channel=Lab Results 100% (ü) v1.2 " +
		"channel-group=Admissions alert=Any error global-scripts=Global scripts configuration-map=Configuration map"
	if strings.Join(got, " ") != want {
		t.Errorf("objects:\n got %s\nwant %s", strings.Join(got, " "), want)
	}
	for _, o := range s.Objects {
		if strings.Contains(o.XML, "lastModified") {
			t.Errorf("%s keeps lastModified", o.Name)
		}
		if strings.Contains(o.XML, "<revision>") && !strings.Contains(o.XML, "<revision>0</revision>") {
			t.Errorf("%s keeps a revision", o.Name)
		}
	}
	cm, _ := s.Get(ConfigMap, ConfigMapID)
	if strings.Index(cm.XML, "adt.port") > strings.Index(cm.XML, "lab.host") {
		t.Error("configuration map entries are not sorted")
	}
}

// A second save on the engine changes revision, lastModified and set order.
// None of that may count as a change.
func TestVolatileFieldsDoNotCount(t *testing.T) {
	a, _ := FromServer(raw(t))
	r := raw(t)
	rep := strings.NewReplacer("<revision>1</revision>", "<revision>7</revision>", "<revision>2</revision>", "<revision>9</revision>",
		"<time>17986844", "<time>18000000",
		"<contextType>DESTINATION_FILTER_TRANSFORMER</contextType>\n        <contextType>SOURCE_FILTER_TRANSFORMER</contextType>",
		"<contextType>SOURCE_FILTER_TRANSFORMER</contextType>\n        <contextType>DESTINATION_FILTER_TRANSFORMER</contextType>",
		"<metadata>\n        <enabled>true</enabled>", "<metadata>\n        <enabled>true</enabled>\n        <lastModified>\n          <time>1</time>\n        </lastModified>\n        <userId>1</userId>")
	for _, p := range []*[]byte{&r.Channels, &r.Groups, &r.Libraries, &r.Templates} {
		*p = []byte(rep.Replace(string(*p)))
	}
	if string(r.Templates) == string(raw(t).Templates) || string(r.Channels) == string(raw(t).Channels) {
		t.Fatal("the test did not change its input")
	}
	b, err := FromServer(r)
	if err != nil {
		t.Fatal(err)
	}
	for i := range a.Objects {
		if a.Objects[i].Hash() != b.Objects[i].Hash() {
			t.Errorf("%s changed", a.Objects[i].Name)
		}
	}
	// A real change must count.
	r.Channels = []byte(strings.Replace(string(r.Channels), "// pre", "// changed", 1))
	c, _ := FromServer(r)
	if x, _ := c.Get(Channel, "11111111-1111-4111-8111-111111111111"); x.Hash() == a.Objects[2].Hash() {
		t.Error("a script change did not change the hash")
	}
}

func TestMembersReducedToID(t *testing.T) {
	lib, _ := xmlx.Parse([]byte(`<codeTemplateLibrary><id>L</id><name>n</name><revision>4</revision><codeTemplates><codeTemplate><id>b</id><name>full</name></codeTemplate><codeTemplate><id>a</id></codeTemplate><codeTemplate/></codeTemplates></codeTemplateLibrary>`))
	o, err := Canonical(Library, lib)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(o.XML, "full") || strings.Index(o.XML, "<id>a</id>") > strings.Index(o.XML, "<id>b</id>") {
		t.Errorf("library members not reduced and sorted:\n%s", o.XML)
	}
	if lib.Child("revision").Value() != "4" {
		t.Error("Canonical changed its input")
	}
	g, _ := xmlx.Parse([]byte(`<channelGroup><id>G</id><channels><channel><id>c</id><revision>5</revision></channel></channels></channelGroup>`))
	o, _ = Canonical(Group, g)
	if !strings.Contains(o.XML, "<revision>0</revision>") || strings.Contains(o.XML, "5") {
		t.Errorf("group member revision kept:\n%s", o.XML)
	}
	noList, _ := xmlx.Parse([]byte(`<channelGroup><id>G</id></channelGroup>`))
	if _, err := Canonical(Group, noList); err != nil {
		t.Error(err)
	}
}

func TestErrors(t *testing.T) {
	n, _ := xmlx.Parse([]byte("<channel><name>x</name></channel>"))
	if _, err := Canonical(Channel, n); err == nil {
		t.Error("a channel without id was accepted")
	}
	r := raw(t)
	r.Alerts = []byte("<list><alertModel/></list>")
	if _, err := FromServer(r); err == nil {
		t.Error("an alert without id was accepted")
	}
	r.Alerts = []byte("<broken")
	if _, err := FromServer(r); err == nil || !strings.Contains(err.Error(), "alert") {
		t.Errorf("broken answer: %v", err)
	}
}

func TestSetOperationsAndFile(t *testing.T) {
	var s State
	s.Add(Object{Kind: Alert, ID: "2", XML: "a"})
	s.Add(Object{Kind: Channel, ID: "9", XML: "c"})
	s.Add(Object{Kind: Channel, ID: "1", XML: "b"})
	s.Add(Object{Kind: Kind("future"), ID: "0"})
	s.Add(Object{Kind: Alert, ID: "2", XML: "a2"})
	order := ""
	for _, o := range s.Objects {
		order += string(o.Kind) + o.ID + " "
	}
	if order != "channel1 channel9 alert2 future0 " {
		t.Errorf("order = %q", order)
	}
	if o, ok := s.Get(Alert, "2"); !ok || o.XML != "a2" {
		t.Error("Add did not replace")
	}
	if _, ok := s.Get(Alert, "x"); ok {
		t.Error("Get found a missing object")
	}
	if len(s.Of(Channel)) != 2 || len(s.Without(Channel).Objects) != 2 {
		t.Error("Of or Without is wrong")
	}
	s.Remove(Channel, "1")
	s.Remove(Channel, "nope")
	if len(s.Objects) != 3 {
		t.Error("Remove is wrong")
	}
	path := filepath.Join(t.TempDir(), "a", "b", "state.json")
	if err := Save(path, s); err != nil {
		t.Fatal(err)
	}
	back, err := Load(path)
	if err != nil || len(back.Objects) != 3 || back.Objects[0].Hash() != s.Objects[0].Hash() {
		t.Errorf("Load: %v %v", back, err)
	}
	if _, err := Load(path + ".missing"); err == nil {
		t.Error("missing file gave no error")
	}
	os.WriteFile(path, []byte("{"), 0o600)
	if _, err := Load(path); err == nil {
		t.Error("broken file gave no error")
	}
	if err := Save(filepath.Join(path, "x", "y.json"), s); err == nil {
		t.Error("Save under a file gave no error")
	}
}
