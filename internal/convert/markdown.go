package convert

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MarkdownError reports markdown that is outside the supported subset (or a
// forbidden construct such as a javascript: link). Line is 1-based.
type MarkdownError struct {
	Line int
	Msg  string
}

func (e *MarkdownError) Error() string {
	return fmt.Sprintf("line %d: %s; use --format raw", e.Line, e.Msg)
}

// MarkdownToStorage converts a small, strict markdown subset to Confluence
// storage format.
//
// Supported: ATX headings, paragraphs (CommonMark line breaks: a plain newline
// is a space; two or more trailing spaces or a trailing backslash is a hard
// break, <br />), **bold** / __bold__, *em* / _em_,
// ~~strike~~, `code`, [text](http|https|mailto URL), ![alt](attachment-file
// or http(s) URL), nested bullet and ordered lists, task lists (- [ ] / - [x]),
// fenced code (```lang), blockquotes, thematic breaks (---, ***, ___) and GFM
// tables (alignment ignored; <br> inside a cell is a line break).
//
// Everything else is refused with a *MarkdownError: raw HTML, setext
// headings, indented code, ~~~ fences, footnotes, reference-style links and
// definitions, link titles, relative or other-scheme links, and anything but
// one paragraph plus nested lists inside a list item.
//
// Canonical markdown (what StorageToMarkdown(MarkdownToStorage(md)) returns):
// "-" bullets, sequential "N." numbering from the first number, two-space
// (bullet) or marker-width (ordered) nesting, "***" for thematic breaks, "*"
// for emphasis and "**" for bold, "![file](file)" when an attachment image
// has no alt text, one blank line between blocks, fenced code with ```.
func MarkdownToStorage(md string) (string, error) { return md2storage(md, false) }

func md2storage(md string, hybrid bool) (string, error) {
	md = strings.TrimPrefix(md, "\xef\xbb\xbf")
	md = strings.ReplaceAll(md, "\r\n", "\n")
	md = strings.ReplaceAll(md, "\r", "\n")
	raw := strings.Split(md, "\n")
	ls := make([]line, len(raw))
	for i, t := range raw {
		if err := checkChars(t, i+1); err != nil {
			return "", err
		}
		ls[i] = line{expandTabs(t), i + 1, t}
	}
	p := &mdp{hybrid: hybrid}
	bs, err := p.blocks(ls)
	if err != nil {
		return "", err
	}
	if n := len(p.stack); n > 0 {
		f := p.stack[n-1]
		return "", &MarkdownError{f.open, "storage fragment opens <" + f.name + "> that is never closed (missing ```storage close)"}
	}
	var sb strings.Builder
	for _, b := range bs {
		sb.WriteString(b.xml)
	}
	return sb.String(), nil
}

// checkChars refuses what XML 1.0 cannot carry: control characters other than
// tab, U+FFFE, U+FFFF and invalid UTF-8 (which includes surrogates).
func checkChars(t string, no int) error {
	for k := 0; k < len(t); {
		r, size := utf8.DecodeRuneInString(t[k:])
		switch {
		case r == utf8.RuneError && size == 1:
			return &MarkdownError{no, "invalid UTF-8 is not allowed"}
		case r < 0x20 && r != '\t', r == 0xFFFE, r == 0xFFFF:
			return &MarkdownError{no, fmt.Sprintf("character U+%04X is not allowed in XML", r)}
		}
		k += size
	}
	return nil
}

type line struct {
	text string
	no   int
	raw  string // text before tab expansion (code and storage islands keep tabs)
}

type block struct {
	kind string // p h code quote hr table ul ol tasks
	xml  string
	no   int
}

type mdp struct {
	taskID, depth, idepth int
	inLink                bool
	hybrid                bool
	stack                 []frame // open ```storage open fragments
}

type frame struct {
	name       string
	line, open int // line of the tag, line of its fence
}

const (
	maxBlockDepth  = 20
	maxInlineDepth = 32
)

func expandTabs(t string) string {
	n := 0
	for n < len(t) && (t[n] == ' ' || t[n] == '\t') {
		n++
	}
	if !strings.Contains(t[:n], "\t") {
		return t
	}
	return strings.ReplaceAll(t[:n], "\t", "    ") + t[n:]
}

func indentOf(t string) int {
	n := 0
	for n < len(t) && t[n] == ' ' {
		n++
	}
	return n
}

func isBlank(t string) bool { return strings.TrimSpace(t) == "" }

func isHR(t string) bool {
	if indentOf(t) > 3 {
		return false
	}
	s := strings.ReplaceAll(strings.TrimSpace(t), " ", "")
	if len(s) < 3 || !strings.ContainsRune("-*_", rune(s[0])) {
		return false
	}
	return strings.Trim(s, s[:1]) == ""
}

type marker struct {
	w       int // content offset
	ordered bool
	num     int
	rest    string
}

func parseMarker(t string) (marker, bool) {
	ind := indentOf(t)
	if ind > 3 {
		return marker{}, false
	}
	s := t[ind:]
	if s == "" {
		return marker{}, false
	}
	m := marker{}
	mlen := 1
	if !strings.ContainsRune("-+*", rune(s[0])) {
		k := 0
		for k < len(s) && k < 10 && s[k] >= '0' && s[k] <= '9' {
			k++
		}
		if k == 0 || k > 9 || k >= len(s) || (s[k] != '.' && s[k] != ')') {
			return marker{}, false
		}
		m.ordered = true
		m.num, _ = strconv.Atoi(s[:k])
		mlen = k + 1
	}
	after := s[mlen:]
	switch {
	case after == "":
		m.w = ind + mlen + 1
	case after[0] != ' ':
		return marker{}, false
	default:
		sp := 0
		for sp < len(after) && after[sp] == ' ' {
			sp++
		}
		switch {
		case sp == len(after):
			m.w = ind + mlen + 1
		case sp > 4:
			m.w = ind + mlen + 1
			m.rest = after[1:]
		default:
			m.w = ind + mlen + sp
			m.rest = after[sp:]
		}
	}
	return m, true
}

func fenceOpen(t string) (n int, info string, ok bool) {
	if indentOf(t) > 3 {
		return
	}
	s := strings.TrimLeft(t, " ")
	for n < len(s) && s[n] == '`' {
		n++
	}
	if n < 3 {
		return 0, "", false
	}
	info = strings.TrimSpace(s[n:])
	if strings.Contains(info, "`") {
		return 0, "", false
	}
	return n, info, true
}

func atxLevel(t string) int {
	if indentOf(t) > 3 {
		return 0
	}
	s := strings.TrimLeft(t, " ")
	n := 0
	for n < len(s) && s[n] == '#' {
		n++
	}
	if n < 1 || n > 6 || (n < len(s) && s[n] != ' ') {
		return 0
	}
	return n
}

func isQuote(t string) bool {
	return indentOf(t) <= 3 && strings.HasPrefix(strings.TrimLeft(t, " "), ">")
}

// interrupts reports whether t starts a block that may interrupt a paragraph.
func interrupts(t string) bool {
	if _, _, ok := fenceOpen(t); ok || atxLevel(t) > 0 || isHR(t) || isQuote(t) {
		return true
	}
	if m, ok := parseMarker(t); ok && m.rest != "" && (!m.ordered || m.num == 1) {
		return true
	}
	return false
}

func splitRow(t string) []string {
	t = strings.TrimSpace(t)
	t = strings.TrimPrefix(t, "|")
	if strings.HasSuffix(t, "|") && !strings.HasSuffix(t, `\|`) {
		t = t[:len(t)-1]
	}
	var cells []string
	var cur strings.Builder
	for i := 0; i < len(t); i++ {
		if t[i] == '\\' && i+1 < len(t) {
			cur.WriteByte(t[i])
			cur.WriteByte(t[i+1])
			i++
			continue
		}
		if t[i] == '|' {
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(t[i])
	}
	return append(cells, strings.TrimSpace(cur.String()))
}

func isDelimRow(t string, n int) bool {
	if !strings.Contains(t, "-") {
		return false
	}
	cells := splitRow(t)
	if len(cells) != n {
		return false
	}
	for _, c := range cells {
		c = strings.TrimSuffix(strings.TrimPrefix(c, ":"), ":")
		if c == "" || strings.Trim(c, "-") != "" {
			return false
		}
	}
	return true
}

func tableStarts(ls []line, i int) bool {
	return i+1 < len(ls) && strings.Contains(ls[i].text, "|") && isDelimRow(ls[i+1].text, len(splitRow(ls[i].text)))
}

func (p *mdp) blocks(ls []line) ([]block, error) {
	if p.depth >= maxBlockDepth && len(ls) > 0 {
		return nil, &MarkdownError{ls[0].no, "blockquotes and lists are nested too deeply"}
	}
	p.depth++
	defer func() { p.depth-- }()
	var out []block
	for i := 0; i < len(ls); {
		t := ls[i].text
		no := ls[i].no
		if isBlank(t) {
			i++
			continue
		}
		if indentOf(t) >= 4 {
			return nil, &MarkdownError{no, "indented code blocks are not supported (use a ``` fence)"}
		}
		s := strings.TrimSpace(t)
		switch {
		case strings.HasPrefix(s, "~~~"):
			return nil, &MarkdownError{no, "~~~ code fences are not supported (use ```)"}
		case strings.HasPrefix(s, "[^"):
			return nil, &MarkdownError{no, "footnotes are not supported"}
		case isRefDef(s):
			return nil, &MarkdownError{no, "reference-style link definitions are not supported"}
		}
		if n, info, ok := fenceOpen(t); ok {
			if p.hybrid {
				if kind, isStorage, err := storageFence(info, no); err != nil {
					return nil, err
				} else if isStorage {
					if p.depth != 1 {
						return nil, &MarkdownError{no, "storage islands are only allowed at the top level, not inside lists or quotes"}
					}
					b, next, err := p.island(ls, i, n, kind)
					if err != nil {
						return nil, err
					}
					out = append(out, b)
					i = next
					continue
				}
			}
			b, next, err := fenced(ls, i, n, info, p.hybrid)
			if err != nil {
				return nil, err
			}
			out = append(out, b)
			i = next
			continue
		}
		if lvl := atxLevel(t); lvl > 0 {
			txt := strings.TrimSpace(strings.TrimLeft(s, "#"))
			if k := strings.TrimRight(txt, "#"); k != txt && (k == "" || strings.HasSuffix(k, " ")) {
				txt = strings.TrimSpace(k)
			}
			in, err := p.inline(txt, no, false)
			if err != nil {
				return nil, err
			}
			tag := "h" + strconv.Itoa(lvl)
			out = append(out, block{"h", "<" + tag + ">" + in + "</" + tag + ">", no})
			i++
			continue
		}
		if isHR(t) {
			out = append(out, block{"hr", "<hr />", no})
			i++
			continue
		}
		if isQuote(t) {
			var inner []line
			for i < len(ls) && isQuote(ls[i].text) {
				q := strings.TrimPrefix(strings.TrimLeft(ls[i].text, " "), ">")
				inner = append(inner, line{strings.TrimPrefix(q, " "), ls[i].no, strings.TrimPrefix(q, " ")})
				i++
			}
			bs, err := p.blocks(inner)
			if err != nil {
				return nil, err
			}
			out = append(out, block{"quote", "<blockquote>" + join(bs) + "</blockquote>", no})
			continue
		}
		if _, ok := parseMarker(t); ok {
			b, next, err := p.list(ls, i)
			if err != nil {
				return nil, err
			}
			out = append(out, b)
			i = next
			continue
		}
		if tableStarts(ls, i) {
			b, next, err := p.table(ls, i)
			if err != nil {
				return nil, err
			}
			out = append(out, b)
			i = next
			continue
		}
		// paragraph
		var lines []string
		j := i
		for j < len(ls) {
			lt := ls[j].text
			if isBlank(lt) {
				break
			}
			if j > i {
				if st := strings.TrimSpace(lt); indentOf(lt) <= 3 && st != "" && (strings.Trim(st, "=") == "" || strings.Trim(st, "-") == "") {
					return nil, &MarkdownError{ls[j].no, "setext headings are not supported (use # headings)"}
				}
				if interrupts(lt) || tableStarts(ls, j) {
					break
				}
			}
			lines = append(lines, strings.TrimLeft(lt, " \t"))
			j++
		}
		// CommonMark line breaks: a plain newline is a space; two trailing
		// spaces or a trailing backslash make a hard break, encoded for the
		// inline parser as backslash + newline.
		for k := range lines {
			t := strings.TrimRight(lines[k], " \t")
			if k < len(lines)-1 {
				hard := strings.HasSuffix(lines[k], "  ")
				if n := len(t) - len(strings.TrimRight(t, `\`)); n%2 == 1 {
					hard = true
				} else if hard {
					t += `\`
				}
			}
			lines[k] = t
		}
		in, err := p.inline(strings.Join(lines, "\n"), no, false)
		if err != nil {
			return nil, err
		}
		out = append(out, block{"p", "<p>" + in + "</p>", no})
		i = j
	}
	return out, nil
}

func isRefDef(s string) bool {
	if !strings.HasPrefix(s, "[") {
		return false
	}
	k := strings.Index(s, "]:")
	return k > 1 && !strings.Contains(s[1:k], "]") && !strings.Contains(s[1:k], "[")
}

func join(bs []block) string {
	var sb strings.Builder
	for _, b := range bs {
		sb.WriteString(b.xml)
	}
	return sb.String()
}

func fenced(ls []line, i, n int, info string, hybrid bool) (block, int, error) {
	open := ls[i]
	lang := ""
	if f := strings.Fields(info); len(f) > 1 {
		return block{}, 0, &MarkdownError{open.no, "code fence info must be a single language name"}
	} else if len(f) == 1 {
		lang = f[0]
		for _, r := range lang {
			if !(unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("_+#.-", r)) {
				return block{}, 0, &MarkdownError{open.no, "invalid code fence language " + strconv.Quote(lang)}
			}
		}
	}
	ind := indentOf(open.text)
	var code []string
	for j := i + 1; j < len(ls); j++ {
		t := ls[j].text
		if k, rest, ok := fenceOpen(t); ok && k >= n && rest == "" {
			x := "<ac:structured-macro ac:name=\"code\">"
			if lang != "" {
				x += "<ac:parameter ac:name=\"language\">" + escText(lang) + "</ac:parameter>"
			}
			body := strings.ReplaceAll(strings.Join(code, "\n"), "]]>", "]]]]><![CDATA[>")
			x += "<ac:plain-text-body><![CDATA[" + body + "]]></ac:plain-text-body></ac:structured-macro>"
			return block{"code", x, open.no}, j + 1, nil
		}
		if hybrid {
			if k, rest, ok := fenceOpen(t); ok && k >= n && rest != "" {
				return block{}, 0, &MarkdownError{ls[j].no, "fence line inside a code block; a closing ``` is probably missing above"}
			}
		}
		code = append(code, dedent(ls[j].raw, ind))
	}
	return block{}, 0, &MarkdownError{open.no, "unclosed code fence"}
}

type item struct {
	m     marker
	no    int
	lines []line
}

func (p *mdp) list(ls []line, i int) (block, int, error) {
	first, _ := parseMarker(ls[i].text)
	start := ls[i].no
	var items []item
	for i < len(ls) {
		m, ok := parseMarker(ls[i].text)
		if !ok || m.ordered != first.ordered || isHR(ls[i].text) {
			break
		}
		it := item{m: m, no: ls[i].no, lines: []line{{m.rest, ls[i].no, m.rest}}}
		j := i + 1
	scan:
		for j < len(ls) {
			t := ls[j].text
			if isBlank(t) {
				k := j
				for k < len(ls) && isBlank(ls[k].text) {
					k++
				}
				if k < len(ls) && indentOf(ls[k].text) >= m.w {
					for ; j < k; j++ {
						it.lines = append(it.lines, line{"", ls[j].no, ""})
					}
					continue
				}
				j = k
				break scan
			}
			if indentOf(t) >= m.w {
				it.lines = append(it.lines, line{t[m.w:], ls[j].no, t[m.w:]})
				j++
				continue
			}
			if mk, ok2 := parseMarker(t); ok2 && !isHR(t) {
				_ = mk
				break scan // sibling item, or a list of the other kind
			}
			if interrupts(t) || tableStarts(ls, j) {
				break scan
			}
			return block{}, 0, &MarkdownError{ls[j].no, "unindented line after a list item; indent it under the item or add a blank line"}
		}
		items = append(items, it)
		i = j
	}

	tasks := 0
	var parts []string
	for k := range items {
		if !first.ordered {
			if _, _, ok := taskPrefix(items[k].lines[0].text); ok {
				tasks++
			}
		}
	}
	if tasks != 0 && tasks != len(items) {
		return block{}, 0, &MarkdownError{start, "list mixes task items and plain items"}
	}
	for _, it := range items {
		x, err := p.item(it, tasks > 0)
		if err != nil {
			return block{}, 0, err
		}
		parts = append(parts, x)
	}
	body := strings.Join(parts, "")
	switch {
	case tasks > 0:
		return block{"tasks", "<ac:task-list>" + body + "</ac:task-list>", start}, i, nil
	case first.ordered:
		open := "<ol>"
		if first.num != 1 {
			open = `<ol start="` + strconv.Itoa(first.num) + `">`
		}
		return block{"ol", open + body + "</ol>", start}, i, nil
	}
	return block{"ul", "<ul>" + body + "</ul>", start}, i, nil
}

func taskPrefix(t string) (done bool, rest string, ok bool) {
	switch {
	case t == "[ ]" || t == "[x]" || t == "[X]":
		return t != "[ ]", "", true
	case strings.HasPrefix(t, "[ ] "):
		return false, t[4:], true
	case strings.HasPrefix(t, "[x] "), strings.HasPrefix(t, "[X] "):
		return true, t[4:], true
	}
	return false, "", false
}

func (p *mdp) item(it item, task bool) (string, error) {
	done := false
	if task {
		var rest string
		done, rest, _ = taskPrefix(it.lines[0].text)
		it.lines[0].text = rest
	}
	id := 0
	if task {
		p.taskID++
		id = p.taskID
	}
	bs, err := p.blocks(it.lines)
	if err != nil {
		return "", err
	}
	var text, nested string
	for k, b := range bs {
		switch {
		case b.kind == "p" && k == 0:
			text = strings.TrimSuffix(strings.TrimPrefix(b.xml, "<p>"), "</p>")
		case task && b.kind == "tasks":
			nested += b.xml
		case !task && (b.kind == "ul" || b.kind == "ol" || b.kind == "tasks"):
			nested += b.xml
		default:
			return "", &MarkdownError{b.no, "list items may contain only a paragraph and nested lists"}
		}
	}
	if !task {
		return "<li>" + text + nested + "</li>", nil
	}
	status := "incomplete"
	if done {
		status = "complete"
	}
	return "<ac:task><ac:task-id>" + strconv.Itoa(id) + "</ac:task-id><ac:task-status>" + status +
		"</ac:task-status><ac:task-body>" + text + "</ac:task-body></ac:task>" + nested, nil
}

func (p *mdp) table(ls []line, i int) (block, int, error) {
	start := ls[i].no
	head := splitRow(ls[i].text)
	n := len(head)
	row := func(cells []string, tag string, no int) (string, error) {
		var sb strings.Builder
		sb.WriteString("<tr>")
		for c := 0; c < n; c++ {
			in := ""
			if c < len(cells) {
				var err error
				if in, err = p.inline(cells[c], no, true); err != nil {
					return "", err
				}
			}
			if in == "" {
				sb.WriteString("<" + tag + "><p /></" + tag + ">")
			} else {
				sb.WriteString("<" + tag + "><p>" + in + "</p></" + tag + ">")
			}
		}
		sb.WriteString("</tr>")
		return sb.String(), nil
	}
	x, err := row(head, "th", start)
	if err != nil {
		return block{}, 0, err
	}
	var sb strings.Builder
	sb.WriteString("<table><tbody>" + x)
	j := i + 2
	for j < len(ls) && !isBlank(ls[j].text) && !interrupts(ls[j].text) {
		cells := splitRow(ls[j].text)
		if len(cells) > n {
			return block{}, 0, &MarkdownError{ls[j].no, "table row has more cells than the header"}
		}
		x, err := row(cells, "td", ls[j].no)
		if err != nil {
			return block{}, 0, err
		}
		sb.WriteString(x)
		j++
	}
	sb.WriteString("</tbody></table>")
	return block{"table", sb.String(), start}, j, nil
}

// ---- inline ----

func escText(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func escAttr(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;").Replace(s)
}

func isPunct(c byte) bool {
	return c > 32 && c < 127 && !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z')
}
func isAlnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}
func isWS(c byte) bool { return c == ' ' || c == '\t' || c == '\n' }

func unescape(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && isPunct(s[i+1]) {
			i++
		}
		sb.WriteByte(s[i])
	}
	return sb.String()
}

func run(s string, i int) int {
	k := i
	for k < len(s) && s[k] == s[i] {
		k++
	}
	return k - i
}

// scanner holds per-call indexes that keep inline parsing near-linear: code
// span partners, bracket and paren pairs are computed once, and a failed
// search for a closing delimiter is remembered.
type scanner struct {
	s      string
	runs   map[int][]int // backtick run length -> start offsets
	brk    []int32       // offset of '[' -> offset of matching ']' + 1 (0: none)
	par    []int32       // offset of '(' -> offset of matching ')' + 1 (0: none)
	fail   map[[2]int]int
	lnPos  int
	lnLine int
}

func newScanner(s string, no int) *scanner {
	return &scanner{s: s, fail: map[[2]int]int{}, lnLine: no}
}

// ln returns the line number of offset x (callers move mostly forward).
func (sc *scanner) ln(x int) int {
	if x < sc.lnPos {
		sc.lnLine -= strings.Count(sc.s[x:sc.lnPos], "\n")
	} else {
		sc.lnLine += strings.Count(sc.s[sc.lnPos:x], "\n")
	}
	sc.lnPos = x
	return sc.lnLine
}

// skipCode returns the index after a code span starting at i, or i+run when
// the backticks are unmatched.
func (sc *scanner) skipCode(i int) int {
	s := sc.s
	n := run(s, i)
	if sc.runs == nil {
		sc.runs = map[int][]int{}
		for k := 0; k < len(s); {
			if s[k] == '`' {
				m := run(s, k)
				sc.runs[m] = append(sc.runs[m], k)
				k += m
			} else {
				k++
			}
		}
	}
	l := sc.runs[n]
	if k := sort.SearchInts(l, i+n); k < len(l) {
		return l[k] + n
	}
	return i + n
}

// findClose returns the index of the closing delimiter run of length r.
func (sc *scanner) findClose(from int, d byte, r int) int {
	s := sc.s
	key := [2]int{int(d), r}
	if f, ok := sc.fail[key]; ok && from >= f {
		return -1
	}
	for k := from; k < len(s); {
		switch {
		case s[k] == '\\' && k+1 < len(s) && isPunct(s[k+1]):
			k += 2
		case s[k] == '`':
			k = sc.skipCode(k)
		case s[k] == d:
			m := run(s, k)
			if m == r && !isWS(s[k-1]) && (d != '_' || k+m >= len(s) || !isAlnum(s[k+m])) {
				return k
			}
			k += m
		default:
			k++
		}
	}
	if f, ok := sc.fail[key]; !ok || from < f {
		sc.fail[key] = from
	}
	return -1
}

// matchBracket returns the index of the ] that closes the [ at i, or -1.
func (sc *scanner) matchBracket(i int) int {
	s := sc.s
	if sc.brk == nil {
		sc.brk = make([]int32, len(s)+1)
		var stack []int32
		for k := 0; k < len(s); {
			switch s[k] {
			case '\\':
				k += 2
				continue
			case '`':
				k = sc.skipCode(k)
				continue
			case '[':
				stack = append(stack, int32(k))
			case ']':
				if n := len(stack); n > 0 {
					sc.brk[stack[n-1]] = int32(k) + 1
					stack = stack[:n-1]
				}
			}
			k++
		}
	}
	return int(sc.brk[i]) - 1
}

// matchParen returns the index of the ) that closes the ( at i, or -1.
func (sc *scanner) matchParen(i int) int {
	s := sc.s
	if sc.par == nil {
		sc.par = make([]int32, len(s)+1)
		var stack []int32
		for k := 0; k < len(s); k++ {
			switch s[k] {
			case '\\':
				k++
			case '(':
				stack = append(stack, int32(k))
			case ')':
				if n := len(stack); n > 0 {
					sc.par[stack[n-1]] = int32(k) + 1
					stack = stack[:n-1]
				}
			}
		}
	}
	return int(sc.par[i]) - 1
}

func scheme(d string) string {
	k := strings.IndexByte(d, ':')
	if k < 1 || !(d[0] >= 'a' && d[0] <= 'z' || d[0] >= 'A' && d[0] <= 'Z') {
		return ""
	}
	for _, c := range []byte(d[:k]) {
		if !isAlnum(c) && c != '+' && c != '.' && c != '-' {
			return ""
		}
	}
	return strings.ToLower(d[:k])
}

func checkDest(d string, no int, what string) (string, error) {
	d = unescape(strings.TrimSpace(d))
	switch sc := scheme(d); {
	case d == "":
		return "", &MarkdownError{no, "empty " + what + " destination"}
	case sc == "":
		return "", &MarkdownError{no, what + " destination must be an absolute http, https or mailto URL"}
	case sc != "http" && sc != "https" && sc != "mailto":
		return "", &MarkdownError{no, fmt.Sprintf("%s scheme %q is not allowed (only http, https, mailto)", what, sc)}
	case strings.ContainsAny(d, " \t\n"):
		return "", &MarkdownError{no, what + " titles and spaces in destinations are not supported (percent-encode spaces)"}
	}
	return d, nil
}

func (p *mdp) inline(s string, no int, br bool) (string, error) {
	if p.idepth >= maxInlineDepth {
		return "", &MarkdownError{no, "inline nesting is too deep"}
	}
	p.idepth++
	defer func() { p.idepth-- }()
	sc := newScanner(s, no)
	ln := sc.ln
	var sb, lit strings.Builder
	flush := func() {
		sb.WriteString(escText(lit.String()))
		lit.Reset()
	}
	lower := ""
	if br {
		lower = strings.ToLower(s)
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\n': // soft break
			lit.WriteByte(' ')
			i++
		case c == '\\':
			if i+1 < len(s) && s[i+1] == '\n' { // hard break
				flush()
				sb.WriteString("<br />")
				i += 2
			} else if i+1 < len(s) && isPunct(s[i+1]) {
				lit.WriteByte(s[i+1])
				i += 2
			} else {
				lit.WriteByte(c)
				i++
			}
		case c == '`':
			e := sc.skipCode(i)
			n := run(s, i)
			if e == i+n {
				lit.WriteString(s[i:e])
				i = e
				break
			}
			code := strings.ReplaceAll(s[i+n:e-n], "\n", " ")
			if len(code) > 1 && code[0] == ' ' && code[len(code)-1] == ' ' && strings.TrimSpace(code) != "" {
				code = code[1 : len(code)-1]
			}
			flush()
			sb.WriteString("<code>" + escText(code) + "</code>")
			i = e
		case c == '<':
			if br {
				if h := brAt(lower, i); h > 0 {
					flush()
					sb.WriteString("<br />")
					i += h
					break
				}
			}
			if i+1 < len(s) && (s[i+1] >= 'a' && s[i+1] <= 'z' || s[i+1] >= 'A' && s[i+1] <= 'Z' || s[i+1] == '/' || s[i+1] == '!' || s[i+1] == '?') {
				return "", &MarkdownError{ln(i), "raw HTML is not supported"}
			}
			lit.WriteByte(c)
			i++
		case c == '!' && i+1 < len(s) && s[i+1] == '[':
			e := sc.matchBracket(i + 1)
			if e < 0 || e+1 >= len(s) || (s[e+1] != '(' && s[e+1] != '[') {
				lit.WriteByte(c)
				i++
				break
			}
			if s[e+1] == '[' {
				return "", &MarkdownError{ln(i), "reference-style images are not supported"}
			}
			pe := sc.matchParen(e + 1)
			if pe < 0 {
				lit.WriteByte(c)
				i++
				break
			}
			x, err := imageXML(unescape(s[i+2:e]), s[e+2:pe], ln(i))
			if err != nil {
				return "", err
			}
			flush()
			sb.WriteString(x)
			i = pe + 1
		case c == '[':
			if i+1 < len(s) && s[i+1] == '^' {
				return "", &MarkdownError{ln(i), "footnotes are not supported"}
			}
			e := sc.matchBracket(i)
			if e < 0 || e+1 >= len(s) || (s[e+1] != '(' && s[e+1] != '[') {
				lit.WriteByte(c)
				i++
				break
			}
			if s[e+1] == '[' {
				return "", &MarkdownError{ln(i), "reference-style links are not supported"}
			}
			pe := sc.matchParen(e + 1)
			if pe < 0 {
				lit.WriteByte(c)
				i++
				break
			}
			if p.inLink {
				return "", &MarkdownError{ln(i), "links inside link text are not supported"}
			}
			dest, err := checkDest(s[e+2:pe], ln(i), "link")
			if err != nil {
				return "", err
			}
			inner := escText(dest)
			if txt := s[i+1 : e]; txt != "" {
				p.inLink = true
				inner, err = p.inline(txt, ln(i+1), br)
				p.inLink = false
				if err != nil {
					return "", err
				}
			}
			flush()
			sb.WriteString(`<a href="` + escAttr(dest) + `">` + inner + "</a>")
			i = pe + 1
		case c == '*' || c == '_' || c == '~':
			r := run(s, i)
			tag := map[string][2]string{"*": {"<em>", "</em>"}, "**": {"<strong>", "</strong>"}, "***": {"<strong><em>", "</em></strong>"}, "~~": {"<s>", "</s>"}}[strings.Repeat(string(c), r)]
			if c == '_' {
				tag = map[int][2]string{1: {"<em>", "</em>"}, 2: {"<strong>", "</strong>"}}[r]
			}
			ok := tag[0] != "" && i+r < len(s) && !isWS(s[i+r]) && (c != '_' || i == 0 || !isAlnum(s[i-1]))
			e := -1
			if ok {
				e = sc.findClose(i+r, c, r)
			}
			if e < 0 {
				lit.WriteString(s[i : i+r])
				i += r
				break
			}
			inner, err := p.inline(s[i+r:e], ln(i+r), br)
			if err != nil {
				return "", err
			}
			flush()
			sb.WriteString(tag[0] + inner + tag[1])
			i = e + r
		default:
			lit.WriteByte(c)
			i++
		}
	}
	flush()
	return sb.String(), nil
}

func brAt(lower string, i int) int {
	for _, h := range []string{"<br>", "<br/>", "<br />"} {
		if strings.HasPrefix(lower[i:], h) {
			return len(h)
		}
	}
	return 0
}

func imageXML(alt, dest string, no int) (string, error) {
	dest = strings.TrimSpace(dest)
	if strings.ContainsAny(dest, " \t\n") {
		return "", &MarkdownError{no, "image titles and spaces in destinations are not supported (percent-encode spaces)"}
	}
	attr := ""
	if alt != "" {
		attr = ` ac:alt="` + escAttr(alt) + `"`
	}
	if sc := scheme(dest); sc != "" {
		d, err := checkDest(dest, no, "image")
		if err != nil {
			return "", err
		}
		if sc != "http" && sc != "https" {
			return "", &MarkdownError{no, "image URL must be http or https"}
		}
		return "<ac:image" + attr + `><ri:url ri:value="` + escAttr(d) + `" /></ac:image>`, nil
	}
	f := strings.NewReplacer("%20", " ", "%28", "(", "%29", ")").Replace(unescape(dest))
	if f == "" || strings.ContainsAny(f, "/\\") || strings.ContainsAny(f, "\t\n") {
		return "", &MarkdownError{no, "image must be an attachment file name (no path) or an http(s) URL"}
	}
	return "<ac:image" + attr + `><ri:attachment ri:filename="` + escAttr(f) + `" /></ac:image>`, nil
}

// dedent removes up to n leading spaces.
func dedent(t string, n int) string {
	k := 0
	for k < n && k < len(t) && t[k] == ' ' {
		k++
	}
	return t[k:]
}
