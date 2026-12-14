package convert

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
)

// StorageError is a well-formedness error in a storage fragment. Line and
// Column are 1-based and refer to the caller's text.
type StorageError struct {
	Line, Column int
	Msg          string
}

func (e *StorageError) Error() string {
	return fmt.Sprintf("storage is not well-formed at line %d, column %d: %s", e.Line, e.Column, e.Msg)
}

const wrapPrefix = `<root xmlns:ac="urn:ac" xmlns:ri="urn:ri" xmlns:at="urn:at">`

// CheckStorage verifies that s is a well-formed XML fragment, the way
// Confluence requires for storage format. The ac:, ri: and at: prefixes need
// no declaration, and the HTML entities Confluence accepts (&nbsp; ...) are
// allowed. Void HTML tags must be closed (<br />). It returns a *StorageError
// with line and column, or nil.
func CheckStorage(s string) error {
	d := xml.NewDecoder(strings.NewReader(wrapPrefix + s + "</root>"))
	d.Entity = xml.HTMLEntity
	depth := 0
	fail := func(err error) error {
		msg := err.Error()
		var se *xml.SyntaxError
		if errors.As(err, &se) {
			msg = se.Msg
		}
		l, c := d.InputPos()
		if l == 1 {
			c -= len(wrapPrefix)
		}
		if c < 1 {
			c = 1
		}
		return &StorageError{l, c, msg}
	}
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fail(err)
		}
		switch tok.(type) {
		case xml.StartElement:
			depth++
		case xml.EndElement:
			depth--
			if depth == 0 {
				if _, err := d.Token(); !errors.Is(err, io.EOF) {
					return fail(errors.New("content after the end of the fragment (stray closing tag)"))
				}
				return nil
			}
		}
	}
}

// ---- normalisation ----

// Normalisation rules live here so they are easy to extend.
var (
	// dropAttrs are attributes the server adds or rewrites on save; they
	// are ignored when deciding whether a body changed.
	dropAttrs = map[string]bool{
		"ac:local-id":       true,
		"ac:macro-id":       true,
		"ac:schema-version": true,
		"local-id":          true,
	}
	// verbatimElems keep their text exactly (whitespace is significant).
	verbatimElems = map[string]bool{"pre": true, "ac:plain-text-body": true, "ac:parameter": true, "ac:plain-text-link-body": true}
	// blockElems: whitespace-only text next to them is formatting, not content.
	blockElems = map[string]bool{
		"p": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
		"ul": true, "ol": true, "li": true, "table": true, "thead": true, "tbody": true, "tfoot": true,
		"tr": true, "td": true, "th": true, "colgroup": true, "col": true, "div": true, "blockquote": true,
		"hr": true, "pre": true, "ac:structured-macro": true, "ac:rich-text-body": true,
		"ac:task-list": true, "ac:task": true, "ac:task-body": true, "ac:task-id": true, "ac:task-status": true,
		"ac:layout": true, "ac:layout-section": true, "ac:layout-cell": true, "ac:parameter": true,
		"ac:plain-text-body": true,
	}
)

// Normalize returns a canonical form of a storage fragment for comparing two
// bodies. It is deliberately conservative, since the server preserves text,
// whitespace, entities and attribute order exactly: the attributes in
// dropAttrs are removed, attributes are sorted, element names are
// lower-cased, entities and CDATA become the same escaped text, and an empty
// element compares equal in both forms (<x/>, <x></x>). Text is never folded
// or trimmed; the only whitespace dropped is whitespace-only text that sits
// next to a block element (formatting between blocks). Input that cannot be
// parsed is returned unchanged.
func Normalize(storage string) string {
	root, truncated, err := parse(storage)
	if err != nil || truncated {
		return storage
	}
	var sb strings.Builder
	writeNorm(&sb, root.kids, false)
	return sb.String()
}

// Equal reports whether two storage bodies are the same after Normalize.
func Equal(a, b string) bool { return a == b || Normalize(a) == Normalize(b) }

func writeNorm(sb *strings.Builder, kids []*node, verbatim bool) {
	for i, k := range kids {
		if k.name == "" {
			if !verbatim && strings.Trim(k.text, " \t\r\n") == "" &&
				(i > 0 && blockElems[kids[i-1].name] || i+1 < len(kids) && blockElems[kids[i+1].name]) {
				continue
			}
			sb.WriteString(escText(k.text))
			continue
		}
		sb.WriteString("<" + k.name)
		names := make([]string, 0, len(k.attrs))
		for a := range k.attrs {
			if !dropAttrs[a] {
				names = append(names, a)
			}
		}
		sort.Strings(names)
		for _, a := range names {
			sb.WriteString(" " + a + `="` + escAttr(k.attrs[a]) + `"`)
		}
		var inner strings.Builder
		writeNorm(&inner, k.kids, verbatim || verbatimElems[k.name])
		if inner.Len() == 0 {
			sb.WriteString("/>")
			continue
		}
		sb.WriteString(">" + inner.String() + "</" + k.name + ">")
	}
}

// ---- macro accounting ----

// Macros lists, in document order and with repeats, the elements of a storage
// body that markdown cannot represent and that a markdown update therefore
// drops or flattens:
//   - every ac:structured-macro, by its ac:name (including info/note/panel,
//     which markdown reduces to a plain blockquote; code is listed too);
//   - ac:link to a page, blog post, attachment, user or space, as
//     "link:page", "link:blog-post", "link:attachment", "link:user",
//     "link:space" (links to a plain URL are rebuilt as <a> and not counted);
//   - ac:emoticon, ac:inline-comment-marker, ac:layout, ac:placeholder,
//     ac:adf-extension and time, by name without the prefix.
//
// Unparseable input yields nil.
func Macros(storage string) []string { return collect(storage, false) }

// Items is Macros plus the formatting a markdown update loses (see Dropped).
func Items(storage string) []string { return collect(storage, true) }

func collect(storage string, formatting bool) []string {
	root, _, err := parse(storage)
	if err != nil {
		return nil
	}
	var out []string
	var walk func(*node)
	walk = func(n *node) {
		switch n.name {
		case "ac:structured-macro":
			if name := n.attr("ac:name"); name != "" {
				out = append(out, name)
				if formatting && name == "code" {
					for _, k := range n.kids {
						if p := k.attr("ac:name"); k.name == "ac:parameter" && p != "language" && p != "" {
							out = append(out, "code "+p)
						}
					}
				}
			}
		case "ac:link":
			for _, k := range n.kids {
				switch k.name {
				case "ri:page", "ri:blog-post", "ri:attachment", "ri:user", "ri:space":
					out = append(out, "link:"+strings.TrimPrefix(k.name, "ri:"))
				default:
					continue
				}
				break
			}
		case "ac:emoticon", "ac:inline-comment-marker", "ac:layout", "ac:placeholder", "ac:adf-extension":
			out = append(out, strings.TrimPrefix(n.name, "ac:"))
		case "time":
			out = append(out, "time")
		}
		if formatting {
			out = append(out, lostFormatting(n)...)
		}
		for _, k := range n.kids {
			walk(k)
		}
	}
	walk(root)
	return out
}

// lostFormatting names what a markdown round trip loses on n itself.
//
//	underline            <u>
//	subscript, superscript   <sub>, <sup>
//	colour               <span> or <font> with a colour (style color/background-color, color attribute)
//	span style           <span> with any other style attribute
//	alignment            style text-align on p, h1-h6, td, th
//	image size           ac:image with width or height
//	image attributes     ac:image with any other attribute besides ac:alt
//	                     (align, border, thumbnail, title, ...)
//	merged cells         td/th with colspan or rowspan above 1
//	cell attributes      td/th with any other attribute (background, ...)
//	code <param>         code macro parameter other than language
//	                     (code title, code theme, code collapse, code linenumbers, ...)
func lostFormatting(n *node) []string {
	switch n.name {
	case "u":
		return []string{"underline"}
	case "sub":
		return []string{"subscript"}
	case "sup":
		return []string{"superscript"}
	case "span", "font":
		st := strings.ToLower(n.attr("style"))
		switch {
		case strings.Contains(st, "color") || n.attr("color") != "":
			return []string{"colour"}
		case st != "":
			return []string{"span style"}
		}
	case "p", "h1", "h2", "h3", "h4", "h5", "h6":
		if strings.Contains(strings.ToLower(n.attr("style")), "text-align") {
			return []string{"alignment"}
		}
	case "ac:image":
		var out []string
		other := false
		size := false
		for a := range n.attrs {
			switch a {
			case "ac:alt", "ac:src", "ac:local-id", "ac:macro-id":
			case "ac:width", "ac:height", "width", "height":
				size = true
			default:
				other = true
			}
		}
		if size {
			out = append(out, "image size")
		}
		if other {
			out = append(out, "image attributes")
		}
		return out
	case "td", "th":
		var out []string
		merged, other := false, false
		for a, v := range n.attrs {
			switch {
			case a == "colspan" || a == "rowspan":
				if v != "" && strings.Trim(v, "1") != "" {
					merged = true
				}
			case dropAttrs[a]:
			case a == "style" && strings.Contains(strings.ToLower(v), "text-align"):
				out = append(out, "alignment")
			default:
				other = true
			}
		}
		if merged {
			out = append(out, "merged cells")
		}
		if other {
			out = append(out, "cell attributes")
		}
		return out
	}
	return nil
}

// recreated lists macros MarkdownToStorage produces itself.
var recreated = map[string]bool{"code": true}

// Dropped returns the entries of Items(oldStorage) that newStorage does not
// account for (compared as a multiset, so one lost of two "toc" macros is
// reported once), in the order of the old body. Entries are macro names,
// the link:/emoticon/... names of Macros, and these formatting items:
// underline, subscript, superscript, colour, span style, alignment,
// image size, image attributes, merged cells, cell attributes and
// "code <param>" (code title, code theme, code collapse, ...). The code macro
// itself is never reported, since markdown recreates it. len(result) is the N
// of "update drops N macros".
func Dropped(oldStorage, newStorage string) []string { return dropped(oldStorage, newStorage, true) }

// DroppedExact is Dropped for bodies that are sent as they are (raw and
// hybrid): it does not skip the code macro, because deleting one there is a
// real loss. Everything else is the same.
func DroppedExact(oldStorage, newStorage string) []string {
	return dropped(oldStorage, newStorage, false)
}

func dropped(oldStorage, newStorage string, skipRecreated bool) []string {
	have := map[string]int{}
	for _, m := range Items(newStorage) {
		have[m]++
	}
	var out []string
	for _, m := range Items(oldStorage) {
		if skipRecreated && recreated[m] {
			continue
		}
		if have[m] > 0 {
			have[m]--
			continue
		}
		out = append(out, m)
	}
	return out
}
