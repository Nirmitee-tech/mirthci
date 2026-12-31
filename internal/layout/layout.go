// Package layout stores a state as files that people can read, review and
// edit, and reads those files back.
//
// Folder and file names are labels for people. They are never used to identify
// an object: the id inside each XML file does that. So a name can be shortened
// or cleaned for the file system without losing anything.
//
// MirthCI owns the folders channels, templates, alerts and globals. Write
// replaces their whole content.
package layout

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"github.com/Nirmitee-tech/mirthci/internal/state"
	"github.com/Nirmitee-tech/mirthci/internal/xmlx"
)

// Problem is something wrong in the files that a person must fix.
type Problem struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

func (p Problem) String() string { return p.Path + ": " + p.Message }

const (
	ungrouped  = "_ungrouped"
	unassigned = "_unassigned"
	marker     = "mirthci:file:"
)

var ownedRoots = []string{"channels", "templates", "alerts", "globals"}

// ConfigMapPath is where the configuration map of an environment is kept. It
// sits with the environment because its values differ per server.
func ConfigMapPath(env string) string {
	return filepath.Join("environments", env, "config-map.xml")
}

var windowsReserved = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true}

// Slug turns any name into a short label that is a legal file name on Linux,
// macOS and Windows.
func Slug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '_' {
			b.WriteRune(r)
			dash = false
		} else if !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	s := strings.Trim(b.String(), "-._")
	if r := []rune(s); len(r) > 80 {
		s = strings.TrimRight(string(r[:80]), "-._")
	}
	if s == "" {
		return "unnamed"
	}
	stem, _, _ := strings.Cut(s, ".")
	if windowsReserved[strings.ToUpper(stem)] {
		s = "x-" + s
	}
	return s
}

// namer hands out labels that are unique in one folder, also on file systems
// that ignore case.
type namer map[string]bool

func (n namer) pick(name, id string) string {
	s := Slug(name)
	if n[strings.ToLower(s)] && id != "" {
		short := id
		if len(short) > 8 {
			short = short[:8]
		}
		s += "~" + Slug(short)
	}
	for base, i := s, 2; n[strings.ToLower(s)]; i++ {
		s = fmt.Sprintf("%s~%d", base, i)
	}
	n[strings.ToLower(s)] = true
	return s
}

var globalFiles = map[string]string{"Deploy": "deploy.js", "Undeploy": "undeploy.js", "Preprocessor": "preprocessor.js", "Postprocessor": "postprocessor.js"}

var channelScripts = map[string]string{"preprocessingScript": "preprocessor", "postprocessingScript": "postprocessor", "deployScript": "deploy", "undeployScript": "undeploy"}

var sections = map[string]string{"transformer": "transformer", "responseTransformer": "response", "filter": "filter"}

// scriptName builds the file label for a <script> element from where it sits.
func scriptName(n *xmlx.Node, path []*xmlx.Node) string {
	conn, section := "", "connector"
	for _, a := range path {
		switch {
		case a.Name == "sourceConnector":
			conn = "source"
		case a.Name == "connector":
			conn = "dest-" + Slug(a.Child("metaDataId").Value()) + "-" + Slug(a.Child("name").Value())
		case sections[a.Name] != "":
			section = sections[a.Name]
		}
	}
	if conn == "" {
		return "script"
	}
	name := conn + "-" + section
	if parent := path[len(path)-1]; parent.Child("sequenceNumber") != nil {
		name += "-" + Slug(parent.Child("sequenceNumber").Value()) + "-" + Slug(parent.Child("name").Value())
	}
	return name
}

// split moves script text out of a parsed document into files and leaves a
// reference behind. Empty scripts stay where they are.
func split(kind state.Kind, root *xmlx.Node) map[string]string {
	files := map[string]string{}
	names := namer{}
	move := func(n *xmlx.Node, file string) {
		if n == nil || n.Text == "" || len(n.Children) > 0 {
			return
		}
		files[file] = n.Value() + "\n"
		n.Text = marker + file
	}
	switch kind {
	case state.Template:
		move(root.Path("properties", "code"), "code.js")
	case state.Channel:
		for el, label := range channelScripts {
			names[label] = true
			move(root.Child(el), "scripts/"+label+".js")
		}
		root.Walk(func(n *xmlx.Node, path []*xmlx.Node) {
			if n.Name == "script" && len(path) > 0 && n.Text != "" && len(n.Children) == 0 {
				move(n, "scripts/"+names.pick(scriptName(n, path), "")+".js")
			}
		})
	}
	return files
}

type writer struct {
	files map[string]string
}

func (w *writer) object(dir, file string, o state.Object, empty string) error {
	root, err := xmlx.Parse([]byte(o.XML))
	if err != nil {
		return fmt.Errorf("%s %q: %w", o.Kind, o.Name, err)
	}
	if list := root.Child(empty); empty != "" && list != nil {
		list.Children, list.Text, list.SelfClosed = nil, "", true
	}
	for f, content := range split(o.Kind, root) {
		w.files[filepath.Join(dir, filepath.FromSlash(f))] = content
	}
	w.files[filepath.Join(dir, file)] = string(xmlx.Format(root)) + "\n"
	return nil
}

func memberIDs(o state.Object, list string) []string {
	root, err := xmlx.Parse([]byte(o.XML))
	if err != nil {
		return nil
	}
	var ids []string
	for _, m := range root.Path(list).Children0() {
		ids = append(ids, m.Child("id").Value())
	}
	return ids
}

// nested writes containers (groups or libraries) and their members.
func (w *writer) nested(root string, containers, members []state.Object, list, containerFile, memberFile, loose string) error {
	home := map[string]string{} // member id -> folder
	tops := namer{loose: true}
	for _, c := range containers {
		dir := filepath.Join(root, tops.pick(c.Name, c.ID))
		if err := w.object(dir, containerFile, c, list); err != nil {
			return err
		}
		for _, id := range memberIDs(c, list) {
			home[id] = dir
		}
	}
	inside := map[string]namer{}
	for _, m := range members {
		dir, ok := home[m.ID]
		if !ok {
			dir = filepath.Join(root, loose)
		}
		if inside[dir] == nil {
			inside[dir] = namer{}
		}
		if err := w.object(filepath.Join(dir, inside[dir].pick(m.Name, m.ID)), memberFile, m, ""); err != nil {
			return err
		}
	}
	return nil
}

// Write stores the state under dir. It replaces everything in the folders
// MirthCI owns and the configuration map of the environment.
func Write(dir, env string, s state.State) error {
	w := &writer{files: map[string]string{}}
	if err := w.nested("channels", s.Of(state.Group), s.Of(state.Channel), "channels", "group.xml", "channel.xml", ungrouped); err != nil {
		return err
	}
	if err := w.nested("templates", s.Of(state.Library), s.Of(state.Template), "codeTemplates", "library.xml", "template.xml", unassigned); err != nil {
		return err
	}
	alerts := namer{}
	for _, a := range s.Of(state.Alert) {
		w.files[filepath.Join("alerts", alerts.pick(a.Name, a.ID)+".xml")] = a.XML + "\n"
	}
	if g, ok := s.Get(state.Globals, state.GlobalsID); ok {
		root, err := xmlx.Parse([]byte(g.XML))
		if err != nil {
			return err
		}
		for _, e := range root.Children {
			if len(e.Children) != 2 {
				continue
			}
			key := e.Children[0].Value()
			file := globalFiles[key]
			if file == "" {
				file = key + ".js"
			}
			w.files[filepath.Join("globals", file)] = e.Children[1].Value() + "\n"
		}
	}
	if c, ok := s.Get(state.ConfigMap, state.ConfigMapID); ok {
		w.files[ConfigMapPath(env)] = c.XML + "\n"
	}
	for _, r := range ownedRoots {
		if err := os.RemoveAll(filepath.Join(dir, r)); err != nil {
			return err
		}
	}
	paths := make([]string, 0, len(w.files))
	for p := range w.files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		full := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(full, []byte(w.files[p]), 0o644); err != nil {
			return err
		}
	}
	return nil
}

type reader struct {
	dir      string
	state    state.State
	problems []Problem
	seen     map[string]string // kind+id -> path
}

func (r *reader) problem(path, format string, a ...any) {
	r.problems = append(r.problems, Problem{Path: filepath.ToSlash(path), Message: fmt.Sprintf(format, a...)})
}

func (r *reader) parse(path string) *xmlx.Node {
	b, err := os.ReadFile(filepath.Join(r.dir, path))
	if err != nil {
		r.problem(path, "cannot be read: %v", err)
		return nil
	}
	n, err := xmlx.Parse(b)
	if err != nil {
		r.problem(path, "%v", err)
		return nil
	}
	return n
}

// join puts script files back into the document and reports files nobody uses.
func (r *reader) join(objDir, xmlPath string, root *xmlx.Node, scriptDir string) {
	used := map[string]bool{}
	root.Walk(func(n *xmlx.Node, _ []*xmlx.Node) {
		if len(n.Children) > 0 || !strings.HasPrefix(n.Text, marker) {
			return
		}
		ref := strings.TrimPrefix(n.Text, marker)
		if !filepath.IsLocal(filepath.FromSlash(ref)) {
			r.problem(xmlPath, "script reference %q points outside the folder", ref)
			return
		}
		b, err := os.ReadFile(filepath.Join(r.dir, objDir, filepath.FromSlash(ref)))
		if err != nil {
			r.problem(xmlPath, "script file %s is missing", ref)
			return
		}
		used[ref] = true
		n.SetValue(strings.TrimSuffix(string(b), "\n"))
	})
	entries, _ := os.ReadDir(filepath.Join(r.dir, objDir, scriptDir))
	for _, e := range entries {
		ref := e.Name()
		if scriptDir != "" {
			ref = scriptDir + "/" + e.Name()
		}
		if strings.HasSuffix(ref, ".js") && !used[ref] {
			r.problem(filepath.Join(objDir, filepath.FromSlash(ref)), "no element in %s uses this script file", filepath.Base(xmlPath))
		}
	}
}

func (r *reader) add(kind state.Kind, path string, root *xmlx.Node) string {
	o, err := state.Canonical(kind, root)
	if err != nil {
		r.problem(path, "%v", err)
		return ""
	}
	key := string(kind) + " " + o.ID
	if first, dup := r.seen[key]; dup {
		r.problem(path, "has the same id as %s (%s)", filepath.ToSlash(first), o.ID)
		return ""
	}
	r.seen[key] = path
	r.state.Add(o)
	return o.ID
}

func subdirs(dir string) []string {
	entries, _ := os.ReadDir(dir)
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out
}

func (r *reader) nested(root string, containerKind, memberKind state.Kind, list, memberTag, containerFile, memberFile, loose, scriptDir string, revision bool) {
	for _, top := range subdirs(filepath.Join(r.dir, root)) {
		topDir := filepath.Join(root, top)
		var ids []string
		for _, sub := range subdirs(filepath.Join(r.dir, topDir)) {
			objDir := filepath.Join(topDir, sub)
			xmlPath := filepath.Join(objDir, memberFile)
			if _, err := os.Stat(filepath.Join(r.dir, xmlPath)); err != nil {
				r.problem(objDir, "has no %s", memberFile)
				continue
			}
			n := r.parse(xmlPath)
			if n == nil {
				continue
			}
			r.join(objDir, xmlPath, n, scriptDir)
			if id := r.add(memberKind, xmlPath, n); id != "" {
				ids = append(ids, id)
			}
		}
		cPath := filepath.Join(topDir, containerFile)
		if _, err := os.Stat(filepath.Join(r.dir, cPath)); err != nil {
			if top != loose {
				r.problem(topDir, "has no %s. Put loose items in %s", containerFile, loose)
			}
			continue
		}
		if top == loose {
			r.problem(cPath, "%s is for items without a container, so it cannot have %s", loose, containerFile)
			continue
		}
		c := r.parse(cPath)
		if c == nil {
			continue
		}
		members := c.Child(list)
		if members == nil {
			members = &xmlx.Node{Name: list}
			c.Children = append(c.Children, members)
		}
		members.Children, members.Text, members.SelfClosed = nil, "", true
		for _, id := range ids {
			m := &xmlx.Node{Name: memberTag, Attrs: c.Attrs, Children: []*xmlx.Node{{Name: "id", Text: xmlx.Escape(id)}}}
			if revision {
				m.Children = append(m.Children, &xmlx.Node{Name: "revision", Text: "0"})
			}
			members.Children = append(members.Children, m)
		}
		r.add(containerKind, cPath, c)
	}
}

// Read loads the files under dir. Problems are things a person must fix in the
// files. The state is not safe to use when there are problems.
func Read(dir, env string) (state.State, []Problem) {
	r := &reader{dir: dir, seen: map[string]string{}}
	r.nested("channels", state.Group, state.Channel, "channels", "channel", "group.xml", "channel.xml", ungrouped, "scripts", true)
	r.nested("templates", state.Library, state.Template, "codeTemplates", "codeTemplate", "library.xml", "template.xml", unassigned, "", false)

	entries, _ := os.ReadDir(filepath.Join(dir, "alerts"))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".xml") {
			path := filepath.Join("alerts", e.Name())
			if n := r.parse(path); n != nil {
				r.add(state.Alert, path, n)
			}
		}
	}

	entries, _ = os.ReadDir(filepath.Join(dir, "globals"))
	keys := map[string]string{}
	for k, f := range globalFiles {
		keys[f] = k
	}
	root := &xmlx.Node{Name: "map"}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".js") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, "globals", e.Name()))
		if err != nil {
			r.problem(filepath.Join("globals", e.Name()), "cannot be read: %v", err)
			continue
		}
		key := keys[e.Name()]
		if key == "" {
			key = strings.TrimSuffix(e.Name(), ".js")
		}
		root.Children = append(root.Children, &xmlx.Node{Name: "entry", Children: []*xmlx.Node{
			{Name: "string", Text: xmlx.Escape(key)},
			{Name: "string", Text: xmlx.Escape(strings.TrimSuffix(string(b), "\n"))},
		}})
	}
	if len(root.Children) > 0 {
		r.add(state.Globals, "globals", root)
	}

	if _, err := os.Stat(filepath.Join(dir, ConfigMapPath(env))); err == nil {
		if n := r.parse(ConfigMapPath(env)); n != nil {
			r.add(state.ConfigMap, ConfigMapPath(env), n)
		}
	}
	sort.Slice(r.problems, func(i, j int) bool { return r.problems[i].String() < r.problems[j].String() })
	return r.state, r.problems
}
