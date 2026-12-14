package convert

import (
	"fmt"
	"strconv"
	"strings"
)

// Hybrid format: markdown wherever that is exact, raw storage everywhere
// else. ToHybrid never loses anything: a piece of storage becomes markdown
// only if converting that markdown back gives a Normalize-equal result, and
// the whole output is verified the same way before it is returned.
//
// Syntax (top level only, never inside lists or quotes):
//
//	```storage            an island: one or more complete storage elements
//	<ac:structured-macro ac:name="toc" />
//	```
//
//	```storage open       the start of a split container (layout, panel,
//	<ac:structured-macro ac:name="info"><ac:rich-text-body>
//	```
//	...hybrid blocks (markdown or islands)...
//	```storage close      its end; tags must balance across open/close fences
//	</ac:rich-text-body></ac:structured-macro>
//	```
//
// A fence is longer than any backtick run in its content. Which id
// attributes are left out is set by the strip table below.

// Strip rules for ToHybrid (probe: "Hybrid format probe" in
// docs/confluence-probe-2026-12-14.md). Normalize and Equal still ignore all
// four attributes for the nothing-to-do comparison; these rules only decide
// what the hybrid text shows.
//
//	attribute           on                         action  reason
//	local-id            XHTML elements (p, li,     strip   the server never re-adds it and accepts
//	                    ul, ol, h1-h6, td, th,             bodies without it (probe Q2)
//	                    tr, table, ...)
//	local-id            ac: elements               keep    not probed there
//	ac:local-id         XHTML elements (tr, td,    strip   same as local-id (probe Q2)
//	                    th, table, ...)
//	ac:local-id         ac: elements (macros,      keep    not probed there; the id may be referenced
//	                    layouts, ...)
//	ac:macro-id         anywhere                   keep    some Marketplace macros key their stored data
//	                                                       on it and the server would mint a new one
//	ac:schema-version   anywhere, value exactly 1  strip   the server re-adds it (probe Q5)
//	ac:schema-version   any other value            keep    the server would not restore it
//
// A markdown block is only used when none of these attributes is left in its
// storage, so markdown never loses a kept id.
// tagAttr is one attribute of a tag: its lower-cased name and unquoted
// value, and the byte range [ws, end) of the attribute with the whitespace
// in front of it.
type tagAttr struct {
	name, val string
	ws, end   int
}

// tagAttrs lists the attributes of one open or self-closing tag, honouring
// quotes, so text inside another attribute's value is never mistaken for an
// attribute.
func tagAttrs(tag string) []tagAttr {
	isWS := func(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }
	i := 1 // after '<'
	for i < len(tag) && !isWS(tag[i]) && tag[i] != '/' && tag[i] != '>' {
		i++
	}
	var out []tagAttr
	for i < len(tag) {
		ws := i
		for i < len(tag) && isWS(tag[i]) {
			i++
		}
		if i >= len(tag) || tag[i] == '/' || tag[i] == '>' {
			break
		}
		ns := i
		for i < len(tag) && !isWS(tag[i]) && tag[i] != '=' && tag[i] != '/' && tag[i] != '>' {
			i++
		}
		a := tagAttr{name: strings.ToLower(tag[ns:i]), ws: ws}
		j := i
		for j < len(tag) && isWS(tag[j]) {
			j++
		}
		if j < len(tag) && tag[j] == '=' {
			j++
			for j < len(tag) && isWS(tag[j]) {
				j++
			}
			if j < len(tag) && (tag[j] == '"' || tag[j] == '\'') {
				k := strings.IndexByte(tag[j+1:], tag[j])
				if k < 0 {
					break
				}
				a.val = tag[j+1 : j+1+k]
				j += k + 2
			} else {
				vs := j
				for j < len(tag) && !isWS(tag[j]) && tag[j] != '>' {
					j++
				}
				a.val = tag[vs:j]
			}
			i = j
		}
		a.end = i
		out = append(out, a)
	}
	return out
}

// strippable reports whether the table above strips attribute a on an
// element called name.
func strippable(a tagAttr, name string) bool {
	switch a.name {
	case "local-id", "ac:local-id":
		return !strings.HasPrefix(name, "ac:")
	case "ac:schema-version":
		return a.val == "1"
	}
	return false
}

// stripTag removes the strippable attributes from one open or self-closing
// tag (see the table above).
func stripTag(tag, name string) string {
	var sb strings.Builder
	last := 0
	for _, a := range tagAttrs(tag) {
		if strippable(a, name) {
			sb.WriteString(tag[last:a.ws])
			last = a.end
		}
	}
	sb.WriteString(tag[last:])
	return sb.String()
}

// KeptIDs lists the id attributes of storage that ToHybrid must not lose
// (everything the table above does not strip: ac:macro-id, ids on ac:
// elements, schema-version other than 1), as "element attr=value" strings
// in document order. Callers compare them as a multiset.
func KeptIDs(storage string) []string {
	toks, _, err := scanXML(storage, false)
	if err != nil {
		return nil
	}
	var out []string
	for _, t := range toks {
		if t.kind != kOpen && t.kind != kSelf {
			continue
		}
		for _, a := range tagAttrs(storage[t.s:t.e]) {
			switch a.name {
			case "ac:macro-id", "local-id", "ac:local-id", "ac:schema-version":
				if !strippable(a, t.name) {
					out = append(out, t.name+" "+a.name+"="+a.val)
				}
			}
		}
	}
	return out
}

func itoa(n int) string { return strconv.Itoa(n) }

// ---- tag scanner ----

type tk struct {
	kind byte
	name string // lower-case tag name
	s, e int
}

const (
	kText  = 't'
	kOpen  = 'o'
	kClose = 'c'
	kSelf  = 's'
	kOther = 'x' // CDATA, comment, processing instruction, doctype
)

type scanErr struct {
	pos int
	msg string
}

// scanXML splits src into tags and text. strict also checks that tags
// balance and returns, for each open tag, the index of its closing tag.
func scanXML(src string, strict bool) ([]tk, []int, *scanErr) {
	var toks []tk
	for i := 0; i < len(src); {
		if src[i] != '<' {
			j := strings.IndexByte(src[i:], '<')
			if j < 0 {
				j = len(src) - i
			}
			toks = append(toks, tk{kText, "", i, i + j})
			i += j
			continue
		}
		rest := src[i:]
		end := func(term string, skip int) (int, bool) {
			j := strings.Index(rest[skip:], term)
			if j < 0 {
				return 0, false
			}
			return i + skip + j + len(term), true
		}
		var e int
		var ok bool
		switch {
		case strings.HasPrefix(rest, "<![CDATA["):
			e, ok = end("]]>", 9)
		case strings.HasPrefix(rest, "<!--"):
			e, ok = end("-->", 4)
		case strings.HasPrefix(rest, "<?"):
			e, ok = end("?>", 2)
		case strings.HasPrefix(rest, "<!"):
			e, ok = end(">", 2)
		default:
			j := i + 1
			closing := j < len(src) && src[j] == '/'
			if closing {
				j++
			}
			ns := j
			for j < len(src) && !strings.ContainsRune(" \t\r\n/>", rune(src[j])) {
				j++
			}
			name := strings.ToLower(src[ns:j])
			if name == "" {
				return nil, nil, &scanErr{i, "tag without a name"}
			}
			for j < len(src) && src[j] != '>' {
				if src[j] == '"' || src[j] == '\'' {
					k := strings.IndexByte(src[j+1:], src[j])
					if k < 0 {
						return nil, nil, &scanErr{i, "unterminated attribute value"}
					}
					j += k + 2
					continue
				}
				j++
			}
			if j >= len(src) {
				return nil, nil, &scanErr{i, "unterminated tag"}
			}
			e = j + 1
			kind := byte(kOpen)
			switch {
			case closing:
				kind = kClose
			case src[j-1] == '/':
				kind = kSelf
			}
			toks = append(toks, tk{kind, name, i, e})
			i = e
			continue
		}
		if !ok {
			return nil, nil, &scanErr{i, "unterminated markup"}
		}
		toks = append(toks, tk{kOther, "", i, e})
		i = e
	}
	if !strict {
		return toks, nil, nil
	}
	match := make([]int, len(toks))
	var stack []int
	for i, t := range toks {
		match[i] = -1
		switch t.kind {
		case kOpen:
			stack = append(stack, i)
		case kClose:
			n := len(stack)
			if n == 0 || toks[stack[n-1]].name != t.name {
				return nil, nil, &scanErr{t.s, "unbalanced closing tag </" + t.name + ">"}
			}
			match[stack[n-1]] = i
			stack = stack[:n-1]
		}
	}
	if len(stack) > 0 {
		return nil, nil, &scanErr{toks[stack[len(stack)-1]].s, "unclosed tag <" + toks[stack[len(stack)-1]].name + ">"}
	}
	return toks, match, nil
}

// ---- storage -> hybrid ----

type seg struct {
	kind string // md, island, open, close
	text string // markdown, or storage for the other kinds
	raw  string // storage of an md segment
	list bool
}

type hy struct {
	src        string
	toks       []tk
	match      []int
	containers bool
	strip      bool
}

func (h *hy) text(a, b int) string { // tokens a..b inclusive, ids stripped
	if !h.strip {
		return h.src[h.toks[a].s:h.toks[b].e]
	}
	var sb strings.Builder
	for i := a; i <= b; i++ {
		t := h.toks[i]
		raw := h.src[t.s:t.e]
		if t.kind == kOpen || t.kind == kSelf {
			raw = stripTag(raw, t.name)
		}
		sb.WriteString(raw)
	}
	return sb.String()
}

type hnode struct {
	lo, hi int
	block  bool
	ws     bool
}

func (h *hy) nodes(lo, hi int) []hnode {
	var ns []hnode
	for i := lo; i < hi; {
		t := h.toks[i]
		n := hnode{lo: i, hi: i}
		switch t.kind {
		case kOpen:
			n.hi = h.match[i]
			n.block = blockElems[t.name]
		case kSelf:
			n.block = blockElems[t.name]
		case kText:
			n.ws = strings.Trim(h.src[t.s:t.e], " \t\r\n") == ""
		}
		ns = append(ns, n)
		i = n.hi + 1
	}
	return ns
}

func (h *hy) segments(lo, hi, depth int) []seg {
	ns := h.nodes(lo, hi)
	var out []seg
	for i := 0; i < len(ns); {
		n := ns[i]
		if n.block {
			out = append(out, h.block(n, depth)...)
			i++
			continue
		}
		if n.ws && (i > 0 && ns[i-1].block || i+1 < len(ns) && ns[i+1].block) {
			i++
			continue
		}
		j := i
		for j+1 < len(ns) && !ns[j+1].block {
			if nx := ns[j+1]; nx.ws && j+2 < len(ns) && ns[j+2].block {
				break
			}
			j++
		}
		out = append(out, h.unit(ns[i].lo, ns[j].hi, ""))
		i = j + 1
	}
	return out
}

// unit tries markdown for tokens a..b, else makes an island.
func (h *hy) unit(a, b int, root string) seg {
	raw := h.text(a, b)
	if md, ok := tryMarkdown(raw); ok {
		return seg{kind: "md", text: md, raw: raw, list: root == "ul" || root == "ol" || root == "ac:task-list"}
	}
	return seg{kind: "island", text: raw}
}

func tryMarkdown(raw string) (string, bool) {
	res, err := StorageToMarkdown(raw)
	if err != nil || len(res.Unrendered) > 0 || len(KeptIDs(raw)) > 0 {
		return "", false // a kept id would be lost in markdown
	}
	md := strings.TrimRight(res.Markdown, "\n")
	if md == "" {
		return "", false
	}
	back, err := md2storage(md, true)
	if err != nil || !Equal(back, raw) {
		return "", false
	}
	return md, true
}

func (h *hy) block(n hnode, depth int) []seg {
	name := h.toks[n.lo].name
	if h.containers && n.hi > n.lo && depth < maxBlockDepth {
		if segs, ok := h.container(n, name, depth); ok {
			return segs
		}
		if name == "ac:layout" || name == "ac:layout-section" || name == "ac:layout-cell" || h.hasRichBody(n) {
			return []seg{{kind: "island", text: h.text(n.lo, n.hi)}}
		}
	}
	return []seg{h.unit(n.lo, n.hi, name)}
}

func (h *hy) hasRichBody(n hnode) bool {
	if h.toks[n.lo].name != "ac:structured-macro" {
		return false
	}
	for _, c := range h.nodes(n.lo+1, n.hi) {
		if h.toks[c.lo].kind == kOpen && h.toks[c.lo].name == "ac:rich-text-body" {
			return true
		}
	}
	return false
}

// container splits layouts and macros with a rich-text body into an opening
// fragment, hybrid inner blocks and a closing fragment.
func (h *hy) container(n hnode, name string, depth int) ([]seg, bool) {
	var openEnd, closeStart, innerLo, innerHi int
	switch name {
	case "ac:layout", "ac:layout-section", "ac:layout-cell":
		openEnd, closeStart, innerLo, innerHi = n.lo, n.hi, n.lo+1, n.hi
	case "ac:structured-macro":
		r := -1
		for _, c := range h.nodes(n.lo+1, n.hi) {
			if h.toks[c.lo].kind == kOpen && h.toks[c.lo].name == "ac:rich-text-body" {
				r = c.lo
				break
			}
		}
		if r < 0 {
			return nil, false
		}
		openEnd, closeStart, innerLo, innerHi = r, h.match[r], r+1, h.match[r]
	default:
		return nil, false
	}
	inner := h.segments(innerLo, innerHi, depth+1)
	md := false
	for _, s := range inner {
		if s.kind == "md" {
			md = true
		}
	}
	if !md {
		return nil, false
	}
	out := []seg{{kind: "open", text: h.text(n.lo, openEnd)}}
	out = append(out, inner...)
	return append(out, seg{kind: "close", text: h.text(closeStart, n.hi)}), true
}

func hybridFence(info, content string) string {
	n := 3
	for i := 0; i < len(content); {
		if content[i] == '`' {
			r := run(content, i)
			if r >= n {
				n = r + 1
			}
			i += r
		} else {
			i++
		}
	}
	f := strings.Repeat("`", n)
	return f + info + "\n" + content + "\n" + f
}

func render(segs []seg) string {
	// Two lists in a row would merge when read back as markdown.
	for i := 1; i < len(segs); i++ {
		if segs[i].kind == "md" && segs[i].list && segs[i-1].kind == "md" && segs[i-1].list {
			segs[i] = seg{kind: "island", text: segs[i].raw}
		}
	}
	// Neighbouring islands, openers and closers share one fence.
	var merged []seg
	for _, g := range segs {
		if n := len(merged); n > 0 && g.kind != "md" && merged[n-1].kind == g.kind {
			merged[n-1].text += "\n" + g.text
			continue
		}
		merged = append(merged, g)
	}
	segs = merged
	parts := make([]string, len(segs))
	for i, s := range segs {
		switch s.kind {
		case "md":
			parts[i] = s.text
		case "island":
			parts[i] = hybridFence("storage", s.text)
		default:
			parts[i] = hybridFence("storage "+s.kind, s.text)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, "\n\n") + "\n"
}

// ToHybrid renders a storage body as hybrid text (see the package notes
// above). It never fails: a body that cannot be split, or whose hybrid
// rendering does not read back Normalize-equal, becomes one island. A body
// that is not well-formed XML yields an island that FromHybrid refuses, and
// so does one with a top-level text line (outside any element) that looks
// like a ```storage fence next to elements.
func ToHybrid(storage string) string {
	if storage == "" {
		return ""
	}
	toks, match, serr := scanXML(storage, true)
	if serr == nil {
		for _, containers := range []bool{true, false} {
			h := &hy{src: storage, toks: toks, match: match, containers: containers, strip: true}
			out := render(h.segments(0, len(toks), 0))
			if back, err := FromHybrid(out); err == nil && Equal(back, storage) {
				return out
			}
		}
	}
	return hybridFence("storage", storage) + "\n"
}

// FromHybrid converts hybrid text back to storage. Plain markdown without
// ```storage fences gives the same result as MarkdownToStorage. Errors are
// *MarkdownError with a line number: unsupported markdown, a malformed
// island, or open/close fences that do not balance.
func FromHybrid(text string) (string, error) {
	out, err := md2storage(text, true)
	if err != nil {
		return "", err
	}
	if err := CheckStorage(out); err != nil {
		return "", fmt.Errorf("assembled storage is not well-formed: %w", err)
	}
	return out, nil
}
