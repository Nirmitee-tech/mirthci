package xmlx

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every file in testdata is an answer a real engine (4.5.2) gave. Reading and
// writing it must give the same bytes.
func TestRoundTripEngineOutput(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.xml")
	if len(files) < 8 {
		t.Fatalf("expected 8 engine files, found %d", len(files))
	}
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		n, err := Parse(src)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if got := Format(n); !bytes.Equal(got, src) {
			t.Errorf("%s: output differs from engine bytes (%d vs %d)", f, len(got), len(src))
		}
		if got := Format(n.Clone()); !bytes.Equal(got, src) {
			t.Errorf("%s: clone differs", f)
		}
	}
}

// An item taken out of a list must format the same as the engine's answer for
// that single item.
func TestListItemEqualsSingle(t *testing.T) {
	list, _ := os.ReadFile("testdata/channels.xml")
	single, _ := os.ReadFile("testdata/channel-single.xml")
	n, err := Parse(list)
	if err != nil {
		t.Fatal(err)
	}
	if got := Format(n.Children[0]); !bytes.Equal(got, single) {
		t.Error("first list item differs from the single channel answer")
	}
}

func TestUnknownElementsSurvive(t *testing.T) {
	src := `<channel version="4.5.2">
  <id>x</id>
  <vendor.plugin.Thing version="9" odd='a>b'>
    <deep><![CDATA[1 < 2 & "q"]]></deep>
    <empty/>
    <blank></blank>
  </vendor.plugin.Thing>
</channel>`
	n, err := Parse([]byte("\xef\xbb\xbf<?xml version=\"1.0\"?>\n<!-- c -->" + src + "\n<!-- end -->\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(src, `<![CDATA[1 < 2 & "q"]]>`, `1 &lt; 2 &amp; &quot;q&quot;`, 1)
	if got := string(Format(n)); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	thing := n.Child("vendor.plugin.Thing")
	if thing.Attrs != ` version="9" odd='a>b'` {
		t.Errorf("attrs = %q", thing.Attrs)
	}
	if v := thing.Child("deep").Value(); v != `1 < 2 & "q"` {
		t.Errorf("value = %q", v)
	}
}

func TestEscapeUnescape(t *testing.T) {
	cases := []string{"", "plain", `a<b && c>"d" 'e'`, "line1\r\nline2\ttab", "ctl\x01\x1f\u0085", "ü 日本 😀", "&amp; literal"}
	for _, c := range cases {
		if got := Unescape(Escape(c)); got != c {
			t.Errorf("round trip of %q gave %q", c, got)
		}
	}
	if got := Escape("a\rb'\x01"); got != "a&#xd;b&apos;&#x1;" {
		t.Errorf("Escape = %q", got)
	}
	for in, want := range map[string]string{"&#65;&#x42;": "AB", "&bogus; & &#xZZ; &#;": "&bogus; & &#xZZ; &#;", "a &": "a &", "&#x110000;": "&#x110000;"} {
		if got := Unescape(in); got != want {
			t.Errorf("Unescape(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEdit(t *testing.T) {
	n, err := Parse([]byte(`<a><b>1</b><c><z>2</z><y>1</y></c><b>3</b><d/></a>`))
	if err != nil {
		t.Fatal(err)
	}
	if len(n.Child("c").Children0()) != 2 || n.Child("zz").Children0() != nil {
		t.Error("Children0 is wrong")
	}
	if n.Path("c", "y").Value() != "1" || n.Path("nope", "y") != nil || n.Path("nope").Value() != "" {
		t.Error("Path or Value is wrong")
	}
	n.Child("c").SortChildren()
	if n.Child("c").Children[0].Name != "y" {
		t.Error("SortChildren did not order by written form")
	}
	n.Child("d").SetValue("x<y")
	if n.Remove("b") != 2 || n.Remove("b") != 0 {
		t.Error("Remove count is wrong")
	}
	c := n.Child("c")
	c.Remove("y")
	c.Remove("z")
	var names []string
	n.Walk(func(x *Node, path []*Node) { names = append(names, strings.Repeat(">", len(path))+x.Name) })
	if got := strings.Join(names, " "); got != "a >c >d" {
		t.Errorf("walk = %q", got)
	}
	if got := string(Format(n)); got != "<a>\n  <c/>\n  <d>x&lt;y</d>\n</a>" {
		t.Errorf("format = %q", got)
	}
}

func TestParseErrors(t *testing.T) {
	for _, src := range []string{
		"", "   ", "text", "<a>", "<a></b>", "<a><b></a>", "<>", "<a", "<a b='1>", "<a>x<b/></a>",
		"<a/><b/>", "<a/>tail", "<!-- open", "<?pi", "<!DOCTYPE x", "<a><!-- x</a>", "<a><?x</a>",
		"<a><![CDATA[x</a>", "<a></a", "<a><b>",
	} {
		if _, err := Parse([]byte(src)); err == nil {
			t.Errorf("Parse(%q) gave no error", src)
		} else if !strings.HasPrefix(err.Error(), "xml: ") {
			t.Errorf("Parse(%q) error %q lacks the prefix", src, err)
		}
	}
	if _, err := Parse([]byte("<!DOCTYPE a>\n<a>ok<!-- c --><?p?></a>")); err != nil {
		t.Errorf("valid document rejected: %v", err)
	}
}
