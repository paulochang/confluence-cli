package convert

import "strings"

// storageFence classifies the info string of a fence in hybrid text:
// "storage" is an island, "storage open" / "storage close" are the two halves
// of a split container. Other info strings are ordinary code fences.
func storageFence(info string, no int) (kind string, ok bool, err error) {
	f := strings.Fields(info)
	if len(f) == 0 || f[0] != "storage" {
		return "", false, nil
	}
	switch {
	case len(f) == 1:
		return "island", true, nil
	case len(f) == 2 && (f[1] == "open" || f[1] == "close"):
		return f[1], true, nil
	}
	return "", false, &MarkdownError{no, "unknown storage fence " + "\"" + info + "\" (use ```storage, ```storage open or ```storage close)"}
}

// island reads a ```storage fence (any kind) and returns its storage.
func (p *mdp) island(ls []line, i, n int, kind string) (block, int, error) {
	open := ls[i]
	ind := indentOf(open.text)
	var code []string
	for j := i + 1; j < len(ls); j++ {
		if k, rest, ok := fenceOpen(ls[j].text); ok && k >= n && rest == "" {
			content := strings.Join(code, "\n")
			if err := p.noFences(content, open.no, n); err != nil {
				return block{}, 0, err
			}
			if kind == "island" {
				if err := CheckStorage(content); err != nil {
					se := err.(*StorageError)
					return block{}, 0, &MarkdownError{open.no + se.Line, "storage island is not well-formed: " + se.Msg}
				}
				return block{"island", content, open.no}, j + 1, nil
			}
			if err := p.fragment(content, open.no, kind); err != nil {
				return block{}, 0, err
			}
			return block{"frag", content, open.no}, j + 1, nil
		}
		code = append(code, dedent(ls[j].raw, ind))
	}
	return block{}, 0, &MarkdownError{open.no, "unclosed ```storage fence"}
}

// noFences refuses fence-looking lines in the text of a storage island or
// fragment (CDATA is skipped: code bodies may hold anything). ToHybrid picks
// a fence longer than every backtick run in the content, so a line of n or
// more backticks can only mean that a closing fence went missing above it.
// So can a shorter ```storage fence line between elements (not inside one,
// where it would be text of a paragraph).
func (p *mdp) noFences(content string, no, n int) error {
	toks, _, err := scanXML(content, false)
	if err != nil {
		return nil // reported by the well-formedness check
	}
	elems := false
	for _, t := range toks {
		if t.kind == kOpen || t.kind == kSelf {
			elems = true
		}
	}
	depth := 0
	for _, t := range toks {
		switch t.kind {
		case kOpen:
			depth++
		case kClose:
			depth--
		}
		if t.kind != kText {
			continue
		}
		text := content[t.s:t.e]
		for off, ln := 0, 0; off <= len(text); ln++ {
			e := strings.IndexByte(text[off:], '\n')
			var l string
			if e < 0 {
				l, e = text[off:], len(text)-off
			} else {
				l = text[off : off+e]
			}
			// the first line of a token continues a line that started in a tag
			if ln > 0 || t.s == 0 || content[t.s-1] == '\n' {
				if k, info, ok := fenceOpen(l); ok && (k >= n || (elems && depth <= 0 && isStorageInfo(info))) {
					at := no + 1 + strings.Count(content[:t.s], "\n") + ln
					return &MarkdownError{at, "fence line inside a storage island; a closing ``` is probably missing above"}
				}
			}
			off += e + 1
		}
	}
	return nil
}

// isStorageInfo reports whether info is the info string of one of the three
// storage fences.
func isStorageInfo(info string) bool {
	f := strings.Fields(info)
	return len(f) > 0 && f[0] == "storage" && len(f) <= 2
}

// fragment checks one half of a split container against the stack of tags
// opened by earlier ```storage open fences.
func (p *mdp) fragment(content string, no int, kind string) error {
	toks, _, err := scanXML(content, false)
	if err != nil {
		return &MarkdownError{no + 1 + strings.Count(content[:err.pos], "\n"), "storage fragment: " + err.msg}
	}
	before := len(p.stack)
	local := 0 // depth of tags opened inside this fragment
	for _, t := range toks {
		at := no + 1 + strings.Count(content[:t.s], "\n")
		switch t.kind {
		case kText:
			if local == 0 && strings.TrimSpace(content[t.s:t.e]) != "" {
				txt := content[t.s:t.e]
				at += strings.Count(txt[:len(txt)-len(strings.TrimLeft(txt, " \t\r\n"))], "\n")
				return &MarkdownError{at, "text outside tags in a storage fragment; a fence line is probably missing or misplaced"}
			}
		case kOpen:
			local++
			p.stack = append(p.stack, frame{t.name, at, no})
		case kClose:
			if local > 0 {
				local--
			}
			n := len(p.stack)
			if n == 0 {
				return &MarkdownError{at, "closing tag </" + t.name + "> has no matching opening fragment"}
			}
			if p.stack[n-1].name != t.name {
				return &MarkdownError{at, "closing tag </" + t.name + "> does not match <" + p.stack[n-1].name + "> opened at line " + itoa(p.stack[n-1].line)}
			}
			p.stack = p.stack[:n-1]
		}
	}
	switch {
	case kind == "open" && len(p.stack) <= before:
		return &MarkdownError{no, "a ```storage open fence must leave at least one tag open"}
	case kind == "close" && len(p.stack) >= before:
		return &MarkdownError{no, "a ```storage close fence must close at least one tag"}
	}
	return nil
}
