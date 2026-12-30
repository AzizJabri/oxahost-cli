package portal

import (
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// node is an element of a page, or a piece of text (tag == "").
//
// The tree is built straight from the tokenizer: a tag is closed by its end tag
// or by the end of an enclosing element. The full HTML5 algorithm is not wanted
// here, as it moves forms and rows of sloppy tables around.
type node struct {
	tag      string
	text     string
	attrs    []html.Attribute
	parent   *node
	children []*node
}

func parseHTML(page string) *node {
	root := &node{tag: "#root"}
	cur := root
	z := html.NewTokenizer(strings.NewReader(page))
	for {
		switch tt := z.Next(); tt {
		case html.ErrorToken: // end of the page
			return root
		case html.TextToken:
			cur.children = append(cur.children, &node{text: string(z.Text()), parent: cur})
		case html.StartTagToken, html.SelfClosingTagToken:
			tok := z.Token()
			n := &node{tag: tok.Data, attrs: tok.Attr, parent: cur}
			cur.children = append(cur.children, n)
			if tt == html.StartTagToken && !isVoid(tok.DataAtom) {
				cur = n
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			for n := cur; n != root; n = n.parent {
				if n.tag == string(name) {
					cur = n.parent
					break
				}
			}
		}
	}
}

func isVoid(a atom.Atom) bool {
	switch a {
	case atom.Area, atom.Base, atom.Br, atom.Col, atom.Embed, atom.Hr, atom.Img, atom.Input,
		atom.Link, atom.Meta, atom.Param, atom.Source, atom.Track, atom.Wbr:
		return true
	}
	return false
}

// attr returns the value of an attribute and whether it is present.
func (n *node) attr(key string) (string, bool) {
	for _, a := range n.attrs {
		if a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

func (n *node) get(key string) string {
	v, _ := n.attr(key)
	return v
}

func (n *node) hasClass(class string) bool {
	for _, c := range strings.Fields(n.get("class")) {
		if c == class {
			return true
		}
	}
	return false
}

// walk calls fn for every element below n in document order until fn returns false.
func (n *node) walk(fn func(*node) bool) bool {
	for _, c := range n.children {
		if c.tag != "" && (!fn(c) || !c.walk(fn)) {
			return false
		}
	}
	return true
}

func (n *node) findAll(match func(*node) bool) []*node {
	var out []*node
	n.walk(func(c *node) bool {
		if match(c) {
			out = append(out, c)
		}
		return true
	})
	return out
}

func (n *node) find(match func(*node) bool) *node {
	var out *node
	n.walk(func(c *node) bool {
		if match(c) {
			out = c
		}
		return out == nil
	})
	return out
}

// childrenOf returns the direct children with the given tag.
func (n *node) childrenOf(tag string) []*node {
	var out []*node
	for _, c := range n.children {
		if c.tag == tag {
			out = append(out, c)
		}
	}
	return out
}

// closest returns the nearest ancestor with the given tag, or nil.
func (n *node) closest(tag string) *node {
	for p := n.parent; p != nil; p = p.parent {
		if p.tag == tag {
			return p
		}
	}
	return nil
}

func tag(name string) func(*node) bool {
	return func(n *node) bool { return n.tag == name }
}

func named(tag, name string) func(*node) bool {
	return func(n *node) bool { return (tag == "" || n.tag == tag) && n.get("name") == name }
}

// link matches <a> elements whose href satisfies ok.
func link(ok func(href string) bool) func(*node) bool {
	return func(n *node) bool {
		if n.tag != "a" {
			return false
		}
		href, has := n.attr("href")
		return has && ok(href)
	}
}

// rawText joins the text pieces below n with sep, leaving out scripts and styles.
func (n *node) rawText(sep string) string {
	var parts []string
	var visit func(*node)
	visit = func(n *node) {
		for _, c := range n.children {
			switch c.tag {
			case "":
				parts = append(parts, c.text)
			case "script", "style", "template":
			default:
				visit(c)
			}
		}
	}
	if n != nil {
		visit(n)
	}
	return strings.Join(parts, sep)
}

// line is the text of n with every run of white space made a single space.
func (n *node) line() string { return squash(n.rawText(" ")) }

// value is the text of n on one line, keeping runs of spaces (they matter in TXT records).
func (n *node) value() string { return joinLines(n.rawText(" ")) }

// formValue is what a browser would submit for an input or textarea.
func (n *node) formValue() string {
	if n.tag != "textarea" {
		return n.get("value")
	}
	text := strings.TrimPrefix(n.rawText(""), "\r")
	return strings.TrimPrefix(text, "\n") // HTML ignores a newline right after <textarea>
}

func squash(s string) string { return strings.Join(strings.Fields(s), " ") }

// joinLines replaces each line break, with the white space around it, by one space.
func joinLines(s string) string {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "\n") {
		return s
	}
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, " ")
}
