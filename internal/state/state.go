// Package state holds one model for two things: what the files say the engine
// must look like, and what the engine looks like now. Both sides are reduced to
// the same canonical XML, so two objects are equal exactly when their XML is.
package state

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/Nirmitee-tech/mirthci/internal/engine"
	"github.com/Nirmitee-tech/mirthci/internal/xmlx"
)

// Kind names a type of managed object.
type Kind string

// The managed kinds.
const (
	Template  Kind = "code-template"
	Library   Kind = "code-template-library"
	Channel   Kind = "channel"
	Group     Kind = "channel-group"
	Alert     Kind = "alert"
	Globals   Kind = "global-scripts"
	ConfigMap Kind = "configuration-map"
)

// Order is the order in which kinds are saved: what others refer to comes first.
var Order = []Kind{Template, Library, Channel, Group, Alert, Globals, ConfigMap}

func rank(k Kind) int {
	for i, o := range Order {
		if o == k {
			return i
		}
	}
	return len(Order)
}

// Object is one managed object in canonical form.
type Object struct {
	Kind Kind   `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
	XML  string `json:"xml"`
}

// Hash identifies the content of the object.
func (o Object) Hash() string { return Hash(o.XML) }

// Hash returns the SHA-256 of the text in hex.
func Hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// State is a set of objects, kept sorted by kind and then id.
type State struct {
	Objects []Object `json:"objects"`
}

// Add inserts or replaces an object.
func (s *State) Add(o Object) {
	for i := range s.Objects {
		if s.Objects[i].Kind == o.Kind && s.Objects[i].ID == o.ID {
			s.Objects[i] = o
			return
		}
	}
	s.Objects = append(s.Objects, o)
	sort.SliceStable(s.Objects, func(i, j int) bool {
		a, b := s.Objects[i], s.Objects[j]
		if a.Kind != b.Kind {
			return rank(a.Kind) < rank(b.Kind)
		}
		return a.ID < b.ID
	})
}

// Remove deletes an object if it is there.
func (s *State) Remove(kind Kind, id string) {
	for i, o := range s.Objects {
		if o.Kind == kind && o.ID == id {
			s.Objects = append(s.Objects[:i:i], s.Objects[i+1:]...)
			return
		}
	}
}

// Get returns the object with the kind and id.
func (s State) Get(kind Kind, id string) (Object, bool) {
	for _, o := range s.Objects {
		if o.Kind == kind && o.ID == id {
			return o, true
		}
	}
	return Object{}, false
}

// Of returns the objects of one kind.
func (s State) Of(kind Kind) []Object {
	var out []Object
	for _, o := range s.Objects {
		if o.Kind == kind {
			out = append(out, o)
		}
	}
	return out
}

// Without returns a copy that leaves one kind out.
func (s State) Without(kind Kind) State {
	var out State
	for _, o := range s.Objects {
		if o.Kind != kind {
			out.Objects = append(out.Objects, o)
		}
	}
	return out
}

// Fixed ids for the two objects the engine has exactly one of.
const (
	GlobalsID   = "global-scripts"
	ConfigMapID = "configuration-map"
)

// Collections the engine keeps in no fixed order, by element name. They are
// sorted so that two reads of an unchanged engine compare equal. The list comes
// from what 4.5.2 engines returned in tests, so it may be incomplete for
// plugins this tool has not seen.
var unordered = map[string]bool{
	"delegate": true, "enabledChannelIds": true, "disabledChannelIds": true,
	"dependentIds": true, "dependencyIds": true, "channelTags": true, "channelIds": true,
	"enabledChannels": true, "disabledChannels": true,
}

// Canonical reduces an engine or file document to the form used for compare.
// It works on a copy. It sets every revision to 0 and removes lastModified and
// the last editor, because the engine changes those on each save.
func Canonical(kind Kind, src *xmlx.Node) (Object, error) {
	n := src.Clone()
	// Write text the way the engine does, so a file a person typed with a plain
	// quote compares equal to the engine's copy with &apos;.
	n.Walk(func(x *xmlx.Node, _ []*xmlx.Node) {
		if len(x.Children) == 0 && x.Text != "" {
			x.Text = xmlx.Escape(xmlx.Unescape(x.Text))
		}
	})
	o := Object{Kind: kind}
	switch kind {
	case Globals:
		o.ID, o.Name = GlobalsID, "Global scripts"
		n.SortChildren()
	case ConfigMap:
		o.ID, o.Name = ConfigMapID, "Configuration map"
		n.SortChildren()
	default:
		o.ID, o.Name = n.Child("id").Value(), n.Child("name").Value()
		if o.ID == "" {
			return o, fmt.Errorf("this %s has no <id>", kind)
		}
		if rev := n.Child("revision"); rev != nil {
			rev.SetValue("0")
		}
		n.Remove("lastModified")
		if md := n.Path("exportData", "metadata"); md != nil {
			md.Remove("lastModified")
			md.Remove("userId")
		}
		switch kind {
		case Library:
			keepIDOnly(n.Child("codeTemplates"), false)
		case Group:
			keepIDOnly(n.Child("channels"), true)
		}
		n.Walk(func(x *xmlx.Node, _ []*xmlx.Node) {
			if unordered[x.Name] {
				x.SortChildren()
			}
		})
	}
	o.XML = string(xmlx.Format(n))
	return o, nil
}

// keepIDOnly reduces member entries to their id, plus a revision of 0 where the
// engine expects one, and sorts them.
func keepIDOnly(list *xmlx.Node, revision bool) {
	if list == nil {
		return
	}
	for _, m := range list.Children {
		id := m.Child("id")
		m.Children = nil
		if id != nil {
			m.Children = append(m.Children, id)
		}
		if revision {
			m.Children = append(m.Children, &xmlx.Node{Name: "revision", Text: "0"})
		}
	}
	list.SortChildren()
}

// FromServer builds the state from the engine's answers.
func FromServer(raw engine.Raw) (State, error) {
	var s State
	for _, part := range []struct {
		kind Kind
		data []byte
		list bool
	}{
		{Template, raw.Templates, true}, {Library, raw.Libraries, true}, {Channel, raw.Channels, true},
		{Group, raw.Groups, true}, {Alert, raw.Alerts, true}, {Globals, raw.GlobalScripts, false}, {ConfigMap, raw.ConfigMap, false},
	} {
		root, err := xmlx.Parse(part.data)
		if err != nil {
			return s, fmt.Errorf("the engine's answer for %s cannot be read: %w", part.kind, err)
		}
		items := []*xmlx.Node{root}
		if part.list {
			items = root.Children
		}
		for _, it := range items {
			o, err := Canonical(part.kind, it)
			if err != nil {
				return s, err
			}
			s.Add(o)
		}
	}
	return s, nil
}

// Save writes the state as JSON, creating the folder.
func Save(path string, s State) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(s, "", " ")
	return os.WriteFile(path, b, 0o600)
}

// Load reads a state written by Save.
func Load(path string) (State, error) {
	var s State
	b, err := os.ReadFile(path)
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return s, fmt.Errorf("%s is not a state file: %w", path, err)
	}
	return s, nil
}
