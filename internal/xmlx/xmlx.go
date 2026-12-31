// Package xmlx reads and writes the XML that the engine produces without
// modelling it. Element names, attributes and text are kept as the bytes the
// engine sent, so a field this tool does not know (a plugin's, for example)
// passes through unchanged.
//
// It handles the shape the engine's serializer writes: an element holds either
// child elements or text, never both. Comments, processing instructions and
// the XML declaration are dropped on read, because the engine drops them too.
package xmlx

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Node is one element.
type Node struct {
	Name       string
	Attrs      string // raw text after the name, with its leading space
	Text       string // raw text, still escaped; used only when there are no children
	Children   []*Node
	SelfClosed bool // written as <a/> when it has no text and no children
}

// Parse reads one document and returns its root element.
func Parse(src []byte) (*Node, error) {
	p := &parser{s: bytes.TrimPrefix(src, []byte("\xef\xbb\xbf"))}
	if err := p.skipMisc(); err != nil {
		return nil, err
	}
	if p.i >= len(p.s) {
		return nil, errors.New("xml: no root element")
	}
	n, err := p.element()
	if err != nil {
		return nil, err
	}
	if err := p.skipMisc(); err != nil {
		return nil, err
	}
	if p.i < len(p.s) {
		return nil, p.errf("content after the root element")
	}
	return n, nil
}

type parser struct {
	s []byte
	i int
}

func (p *parser) errf(format string, a ...any) error {
	line := 1 + bytes.Count(p.s[:min(p.i, len(p.s))], []byte("\n"))
	return fmt.Errorf("xml: line %d: %s", line, fmt.Sprintf(format, a...))
}

func (p *parser) has(prefix string) bool { return bytes.HasPrefix(p.s[p.i:], []byte(prefix)) }

// skipTo moves past the next occurrence of end.
func (p *parser) skipTo(end, what string) error {
	j := bytes.Index(p.s[p.i:], []byte(end))
	if j < 0 {
		return p.errf("%s is not closed", what)
	}
	p.i += j + len(end)
	return nil
}

// skipMisc skips white space, comments, declarations and doctype.
func (p *parser) skipMisc() error {
	for p.i < len(p.s) {
		switch {
		case isSpace(p.s[p.i]):
			p.i++
		case p.has("<!--"):
			if err := p.skipTo("-->", "comment"); err != nil {
				return err
			}
		case p.has("<?"):
			if err := p.skipTo("?>", "processing instruction"); err != nil {
				return err
			}
		case p.has("<!DOCTYPE"):
			if err := p.skipTo(">", "doctype"); err != nil {
				return err
			}
		default:
			if p.s[p.i] != '<' {
				return p.errf("text outside the root element")
			}
			return nil
		}
	}
	return nil
}

func isSpace(c byte) bool { return c == ' ' || c == '\n' || c == '\t' || c == '\r' }

func (p *parser) element() (*Node, error) {
	p.i++ // '<'
	start := p.i
	for p.i < len(p.s) && !isSpace(p.s[p.i]) && p.s[p.i] != '>' && p.s[p.i] != '/' {
		p.i++
	}
	n := &Node{Name: string(p.s[start:p.i])}
	if n.Name == "" {
		return nil, p.errf("element without a name")
	}
	// Attributes: keep the raw bytes, but respect quotes when looking for '>'.
	astart := p.i
	var quote byte
	for {
		if p.i >= len(p.s) {
			return nil, p.errf("<%s> is not closed", n.Name)
		}
		c := p.s[p.i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
		} else if c == '"' || c == '\'' {
			quote = c
		} else if c == '>' {
			break
		}
		p.i++
	}
	raw := string(p.s[astart:p.i])
	p.i++ // '>'
	if strings.HasSuffix(raw, "/") {
		n.Attrs = strings.TrimRight(raw[:len(raw)-1], " \t\r\n")
		n.SelfClosed = true
		return n, nil
	}
	n.Attrs = strings.TrimRight(raw, " \t\r\n")

	var text strings.Builder
	for {
		j := bytes.IndexByte(p.s[p.i:], '<')
		if j < 0 {
			return nil, p.errf("<%s> is not closed", n.Name)
		}
		text.Write(p.s[p.i : p.i+j])
		p.i += j
		switch {
		case p.has("<!--"):
			if err := p.skipTo("-->", "comment"); err != nil {
				return nil, err
			}
		case p.has("<?"):
			if err := p.skipTo("?>", "processing instruction"); err != nil {
				return nil, err
			}
		case p.has("<![CDATA["):
			p.i += len("<![CDATA[")
			k := bytes.Index(p.s[p.i:], []byte("]]>"))
			if k < 0 {
				return nil, p.errf("CDATA is not closed")
			}
			text.WriteString(Escape(string(p.s[p.i : p.i+k])))
			p.i += k + 3
		case p.has("</"):
			p.i += 2
			k := bytes.IndexByte(p.s[p.i:], '>')
			if k < 0 {
				return nil, p.errf("</%s is not closed", n.Name)
			}
			if got := strings.TrimSpace(string(p.s[p.i : p.i+k])); got != n.Name {
				return nil, p.errf("</%s> closes <%s>", got, n.Name)
			}
			p.i += k + 1
			if len(n.Children) > 0 {
				if strings.TrimSpace(text.String()) != "" {
					return nil, p.errf("<%s> mixes text and child elements, which is not supported", n.Name)
				}
			} else {
				n.Text = text.String()
			}
			return n, nil
		default:
			c, err := p.element()
			if err != nil {
				return nil, err
			}
			n.Children = append(n.Children, c)
		}
	}
}

// Format writes the node the way the engine writes it: two spaces per level,
// one element per line, no trailing newline.
func Format(n *Node) []byte {
	var b bytes.Buffer
	write(&b, n, 0)
	return b.Bytes()
}

func write(b *bytes.Buffer, n *Node, depth int) {
	indent := strings.Repeat("  ", depth)
	b.WriteString(indent)
	b.WriteByte('<')
	b.WriteString(n.Name)
	b.WriteString(n.Attrs)
	switch {
	case len(n.Children) > 0:
		b.WriteString(">\n")
		for _, c := range n.Children {
			write(b, c, depth+1)
			b.WriteByte('\n')
		}
		b.WriteString(indent)
		b.WriteString("</" + n.Name + ">")
	case n.Text == "" && n.SelfClosed:
		b.WriteString("/>")
	default:
		b.WriteString(">" + n.Text + "</" + n.Name + ">")
	}
}

// Clone returns a deep copy.
func (n *Node) Clone() *Node {
	c := *n
	c.Children = make([]*Node, len(n.Children))
	for i, ch := range n.Children {
		c.Children[i] = ch.Clone()
	}
	if len(c.Children) == 0 {
		c.Children = nil
	}
	return &c
}

// Child returns the first child with the name, or nil.
func (n *Node) Child(name string) *Node {
	if n == nil {
		return nil
	}
	for _, c := range n.Children {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// Path follows first children by name. It returns nil when a step is missing.
func (n *Node) Path(names ...string) *Node {
	for _, name := range names {
		n = n.Child(name)
	}
	return n
}

// Value returns the unescaped text of the node, or "" for nil.
func (n *Node) Value() string {
	if n == nil {
		return ""
	}
	return Unescape(n.Text)
}

// SetValue replaces the text of a node that holds text.
func (n *Node) SetValue(s string) {
	n.Text = Escape(s)
	n.Children = nil
	n.SelfClosed = false
}

// Remove deletes every direct child with the name and reports how many.
func (n *Node) Remove(name string) int {
	kept := n.Children[:0]
	removed := 0
	for _, c := range n.Children {
		if c.Name == name {
			removed++
			continue
		}
		kept = append(kept, c)
	}
	n.Children = kept
	if len(kept) == 0 {
		n.Children = nil
		if removed > 0 {
			n.SelfClosed = true
		}
	}
	return removed
}

// Walk calls fn for the node and every descendant, parents first. The path
// holds the ancestors, root first, and must not be kept.
func (n *Node) Walk(fn func(n *Node, path []*Node)) { n.walk(nil, fn) }

func (n *Node) walk(path []*Node, fn func(*Node, []*Node)) {
	fn(n, path)
	path = append(path, n)
	for _, c := range n.Children {
		c.walk(path, fn)
	}
}

// SortChildren orders the direct children by their written form. Use it only
// on collections the engine keeps in no fixed order.
func (n *Node) SortChildren() {
	keys := make(map[*Node]string, len(n.Children))
	for _, c := range n.Children {
		keys[c] = string(Format(c))
	}
	sort.SliceStable(n.Children, func(i, j int) bool { return keys[n.Children[i]] < keys[n.Children[j]] })
}

// Escape writes text the way the engine's serializer does.
func Escape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '&':
			b.WriteString("&amp;")
		case r == '<':
			b.WriteString("&lt;")
		case r == '>':
			b.WriteString("&gt;")
		case r == '"':
			b.WriteString("&quot;")
		case r == '\'':
			b.WriteString("&apos;")
		case r == '\r':
			b.WriteString("&#xd;")
		case r < 0x20 && r != '\t' && r != '\n', r >= 0x7f && r <= 0x9f:
			b.WriteString("&#x" + strconv.FormatInt(int64(r), 16) + ";")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

var named = map[string]string{"amp": "&", "lt": "<", "gt": ">", "quot": `"`, "apos": "'"}

// Unescape turns entity and character references back into text. A reference
// it does not know is left as written.
func Unescape(s string) string {
	if !strings.Contains(s, "&") {
		return s
	}
	var b strings.Builder
	for {
		i := strings.IndexByte(s, '&')
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		s = s[i:]
		j := strings.IndexByte(s, ';')
		if j < 0 || j > 12 {
			b.WriteByte('&')
			s = s[1:]
			continue
		}
		ref := s[1:j]
		if v, ok := named[ref]; ok {
			b.WriteString(v)
		} else if r, ok := charRef(ref); ok {
			b.WriteRune(r)
		} else {
			b.WriteByte('&')
			s = s[1:]
			continue
		}
		s = s[j+1:]
	}
}

func charRef(ref string) (rune, bool) {
	if !strings.HasPrefix(ref, "#") {
		return 0, false
	}
	base, digits := 10, ref[1:]
	if strings.HasPrefix(digits, "x") || strings.HasPrefix(digits, "X") {
		base, digits = 16, digits[1:]
	}
	v, err := strconv.ParseInt(digits, base, 32)
	if err != nil || v < 0 || v > 0x10ffff {
		return 0, false
	}
	return rune(v), true
}

// Children0 returns the children, or nil for a nil node.
func (n *Node) Children0() []*Node {
	if n == nil {
		return nil
	}
	return n.Children
}
