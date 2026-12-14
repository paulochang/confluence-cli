package convert

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
)

// node is a parsed element or text run. Text nodes have an empty name.
type node struct {
	name  string // lower-case qualified name ("p", "ac:link"); "" for text
	text  string
	attrs map[string]string
	kids  []*node
}

func (n *node) attr(k string) string { return n.attrs[k] }

const maxDepth = 400

// autoClose is xml.HTMLAutoClose minus "link": the decoder matches void
// elements on the local name only, which would make <ac:link> a void element.
var autoClose = func() []string {
	var out []string
	for _, n := range xml.HTMLAutoClose {
		if n != "link" {
			out = append(out, n)
		}
	}
	return out
}()

func qname(n xml.Name) string {
	switch n.Space {
	case "":
		return strings.ToLower(n.Local)
	case "urn:ac", "ac":
		return "ac:" + strings.ToLower(n.Local)
	case "urn:ri", "ri":
		return "ri:" + strings.ToLower(n.Local)
	case "urn:at", "at":
		return "at:" + strings.ToLower(n.Local)
	}
	return strings.ToLower(n.Space + ":" + n.Local)
}

// parse builds a tree from a storage fragment. truncated reports a parse
// error after at least some content was read (output is best-effort).
func parse(s string) (root *node, truncated bool, err error) {
	wrapped := `<root xmlns:ac="urn:ac" xmlns:ri="urn:ri" xmlns:at="urn:at">` + s + `</root>`
	d := xml.NewDecoder(strings.NewReader(wrapped))
	d.Strict = false
	d.AutoClose = autoClose
	d.Entity = xml.HTMLEntity

	root = &node{name: "#root"}
	stack := []*node{root}
	seenWrapper := false
	for {
		tok, terr := d.Token()
		if terr != nil {
			if errors.Is(terr, io.EOF) {
				return root, false, nil
			}
			if len(root.kids) == 0 {
				return nil, false, fmt.Errorf("cannot parse storage: %w", terr)
			}
			return root, !strings.Contains(terr.Error(), "unexpected EOF"), nil
		}
		cur := stack[len(stack)-1]
		switch t := tok.(type) {
		case xml.StartElement:
			if !seenWrapper {
				seenWrapper = true
				continue
			}
			n := &node{name: qname(t.Name)}
			if len(t.Attr) > 0 {
				n.attrs = make(map[string]string, len(t.Attr))
				for _, a := range t.Attr {
					if a.Name.Space == "xmlns" || a.Name.Local == "xmlns" {
						continue
					}
					n.attrs[qname(a.Name)] = a.Value
				}
			}
			cur.kids = append(cur.kids, n)
			if len(stack) >= maxDepth {
				return nil, false, errors.New("cannot parse storage: nesting too deep")
			}
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if k := len(cur.kids); k > 0 && cur.kids[k-1].name == "" {
				cur.kids[k-1].text += string(t)
			} else {
				cur.kids = append(cur.kids, &node{text: string(t)})
			}
		}
	}
}
