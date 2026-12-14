// Package convert turns Confluence storage format (XHTML with ac:/ri:
// elements) into lean markdown for agents. It is pure: no I/O.
package convert

import (
	"sort"
	"strconv"
	"strings"
)

// Result is the outcome of a conversion.
type Result struct {
	Markdown   string
	Unrendered []string // macro names not rendered, sorted, deduplicated
	Notes      []string // other losses, e.g. "table with merged cells simplified"
}

// StorageToMarkdown converts a storage fragment. The error is only for input
// that cannot be parsed at all; malformed input otherwise yields best-effort
// output plus a Note.
func StorageToMarkdown(storage string) (Result, error) {
	root, truncated, err := parse(storage)
	if err != nil {
		return Result{}, err
	}
	c := &conv{unrendered: map[string]bool{}, noteSet: map[string]bool{}}
	blocks := c.blocks(root.kids)
	if truncated {
		c.note("input malformed; output is best-effort")
	}
	res := Result{Markdown: finalize(blocks), Notes: c.notes}
	for n := range c.unrendered {
		res.Unrendered = append(res.Unrendered, n)
	}
	sort.Strings(res.Unrendered)
	return res, nil
}

type conv struct {
	unrendered map[string]bool
	notes      []string
	noteSet    map[string]bool
	tableDepth int
	heading    int
	inCell     int
}

// brMark tags a <br /> in running text. A paragraph turns it into a trailing
// backslash (a CommonMark hard break); headings, link text and table cells
// drop it and keep only the newline.
const brMark = "\x01"

// hardBreaks renders the br marks of one paragraph.
func (c *conv) hardBreaks(s string) string {
	if c.inCell > 0 {
		return strings.ReplaceAll(s, brMark, "")
	}
	for {
		t := strings.TrimLeft(s, " \n")
		t = strings.TrimPrefix(t, brMark)
		t = strings.TrimRight(t, " \n")
		t = strings.TrimSuffix(t, brMark)
		if t == s {
			break
		}
		s = t
	}
	s = strings.ReplaceAll(s, " "+brMark, brMark)
	return strings.ReplaceAll(s, brMark, `\`)
}

func (c *conv) note(s string) {
	if !c.noteSet[s] {
		c.noteSet[s] = true
		c.notes = append(c.notes, s)
	}
}

// Element classes.
var (
	skipped = map[string]bool{
		"ac:parameter": true, "ac:task-id": true, "ac:task-uuid": true, "ac:task-status": true,
		"ac:plain-text-body": true, "style": true, "script": true, "colgroup": true,
		"ac:link-body": true, "ac:plain-text-link-body": true, "ri:page": true,
	}
	// transparent containers rendered as blocks in order
	flowBlocks = map[string]bool{
		"div": true, "ac:layout": true, "ac:layout-section": true, "ac:layout-cell": true,
		"ac:rich-text-body": true, "section": true, "article": true, "header": true, "footer": true,
		"body": true, "html": true, "ac:task-body": true,
	}
	hardMacros   = map[string]bool{"code": true, "info": true, "note": true, "warning": true, "tip": true, "panel": true, "expand": true}
	inlineMacros = map[string]bool{"status": true, "view-file": true, "viewpdf": true, "multimedia": true}
	panelLabels  = map[string]string{"info": "Info", "note": "Note", "warning": "Warning", "tip": "Tip", "panel": "Panel"}
)

func isHeading(name string) int {
	if len(name) == 2 && name[0] == 'h' && name[1] >= '1' && name[1] <= '6' {
		return int(name[1] - '0')
	}
	return 0
}

// hardBlock: elements that always break the paragraph flow.
func hardBlock(n *node) bool {
	if n.name == "" {
		return false
	}
	if isHeading(n.name) > 0 || flowBlocks[n.name] {
		return true
	}
	switch n.name {
	case "p", "ul", "ol", "li", "table", "pre", "hr", "blockquote", "ac:task-list":
		return true
	case "ac:structured-macro":
		return hardMacros[n.attr("ac:name")]
	}
	return false
}

// blocks renders nodes as a list of markdown blocks (paragraph-like units).
func (c *conv) blocks(nodes []*node) []string {
	var out []string
	var run []*node
	flush := func() {
		if len(run) == 0 {
			return
		}
		s := c.hardBreaks(escapeLines(tidy(c.inline(run))))
		run = nil
		if s != "" {
			out = append(out, s)
		}
	}
	for _, n := range nodes {
		switch {
		case n.name == "":
			run = append(run, n)
		case skipped[n.name]:
		case n.name == "ac:structured-macro":
			if inlineMacros[n.attr("ac:name")] {
				run = append(run, n)
			} else {
				flush()
				out = append(out, c.macroBlock(n)...)
			}
		case hardBlock(n):
			flush()
			out = append(out, c.block(n)...)
		default:
			run = append(run, n)
		}
	}
	flush()
	return out
}

func (c *conv) block(n *node) []string {
	if lvl := isHeading(n.name); lvl > 0 {
		c.heading++
		s := tidy(c.inline(n.kids))
		c.heading--
		s = escapeLines(strings.Join(strings.Fields(strings.ReplaceAll(s, brMark, "")), " "))
		if s == "" {
			return nil
		}
		return []string{strings.Repeat("#", lvl) + " " + s}
	}
	if flowBlocks[n.name] {
		return c.blocks(n.kids)
	}
	switch n.name {
	case "p":
		for _, k := range n.kids {
			if hardBlock(k) {
				return c.blocks(n.kids)
			}
		}
		if s := c.hardBreaks(escapeLines(tidy(c.inline(n.kids)))); s != "" {
			return []string{s}
		}
		return nil
	case "ul", "ol":
		return nonEmpty(strings.Join(c.listLines(n), "\n"))
	case "li":
		return nonEmpty(strings.Join(c.item("- ", 2, n.kids), "\n"))
	case "ac:task-list":
		return nonEmpty(strings.Join(c.taskLines(n), "\n"))
	case "table":
		return nonEmpty(c.table(n))
	case "pre":
		return []string{fence("", rawText(n))}
	case "hr":
		return []string{"***"}
	case "blockquote":
		return nonEmpty(quote(strings.Join(c.blocks(n.kids), "\n\n")))
	}
	return c.blocks(n.kids)
}

func nonEmpty(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return []string{s}
}

// inline renders nodes as running text.
func (c *conv) inline(nodes []*node) string {
	var sb strings.Builder
	for _, n := range nodes {
		sb.WriteString(c.inl(n))
	}
	return sb.String()
}

func (c *conv) inl(n *node) string {
	if n.name == "" {
		return squash(n.text)
	}
	if skipped[n.name] {
		return ""
	}
	switch n.name {
	case "br":
		return brMark + "\n"
	case "strong", "b":
		if c.heading > 0 {
			return c.inline(n.kids)
		}
		return mark("**", c.inline(n.kids))
	case "em", "i":
		return mark("*", c.inline(n.kids))
	case "s", "del", "strike":
		return mark("~~", c.inline(n.kids))
	case "code":
		t := strings.TrimSpace(squash(rawText(n)))
		if t == "" {
			return ""
		}
		if strings.Contains(t, "`") {
			return "`` " + t + " ``"
		}
		return "`" + t + "`"
	case "a":
		text := strings.Join(strings.Fields(strings.ReplaceAll(c.inline(n.kids), brMark, "")), " ")
		href := n.attr("href")
		switch {
		case href == "":
			return text
		case text == "" || text == href:
			return text + hrefIfEmpty(text, href)
		}
		return "[" + text + "](" + escDest(href) + ")"
	case "img":
		src := n.attr("src")
		if src == "" {
			return ""
		}
		return "![" + n.attr("alt") + "](" + escDest(src) + ")"
	case "ac:link":
		return c.link(n)
	case "ac:image":
		return image(n)
	case "ac:emoticon":
		name := n.attr("ac:name")
		if name == "" {
			return n.attr("ac:emoji-fallback")
		}
		return ":" + name + ":"
	case "time":
		if d := n.attr("datetime"); d != "" {
			return d
		}
		return c.inline(n.kids)
	case "ac:structured-macro":
		if hardMacros[n.attr("ac:name")] {
			return "\n" + strings.Join(c.macroBlock(n), "\n\n") + "\n"
		}
		return c.macroInline(n)
	}
	if hardBlock(n) {
		return "\n" + strings.Join(c.block(n), "\n\n") + "\n"
	}
	return c.inline(n.kids)
}

func hrefIfEmpty(text, href string) string {
	if text == "" {
		return href
	}
	return ""
}

// ---- macros ----

func (c *conv) params(n *node) map[string]string {
	m := map[string]string{}
	for _, k := range n.kids {
		if k.name == "ac:parameter" {
			name := k.attr("ac:name")
			if _, ok := m[name]; !ok {
				m[name] = strings.TrimSpace(rawText(k))
			}
		}
	}
	return m
}

func child(n *node, name string) *node {
	for _, k := range n.kids {
		if k.name == name {
			return k
		}
	}
	return nil
}

func find(n *node, name string) *node {
	for _, k := range n.kids {
		if k.name == name {
			return k
		}
		if f := find(k, name); f != nil {
			return f
		}
	}
	return nil
}

func (c *conv) macroInline(n *node) string {
	name := n.attr("ac:name")
	p := c.params(n)
	switch name {
	case "status":
		if t := p["title"]; t != "" {
			return "[" + t + "]"
		}
		return ""
	case "view-file", "viewpdf", "multimedia":
		f := ""
		if a := find(n, "ri:attachment"); a != nil {
			f = a.attr("ri:filename")
		}
		if f == "" {
			f = p["name"]
		}
		if f == "" {
			return "[file]"
		}
		return "[file: " + f + "]"
	case "":
		return ""
	}
	c.unrendered[name] = true
	return "[macro: " + name + "]"
}

func (c *conv) macroBlock(n *node) []string {
	name := n.attr("ac:name")
	p := c.params(n)
	body := func() []string {
		if b := child(n, "ac:rich-text-body"); b != nil {
			return c.blocks(b.kids)
		}
		return nil
	}
	switch name {
	case "code":
		code := ""
		if b := child(n, "ac:plain-text-body"); b != nil {
			code = rawText(b)
		}
		return []string{fence(p["language"], code)}
	case "expand":
		title := p["title"]
		if title == "" {
			title = "Details"
		}
		return append([]string{"**" + title + "**"}, body()...)
	case "info", "note", "warning", "tip", "panel":
		head := "**" + panelLabels[name] + ":**"
		if t := p["title"]; t != "" {
			head += " " + t
		}
		return []string{quote(strings.Join(append([]string{head}, body()...), "\n\n"))}
	}
	if inlineMacros[name] {
		return nonEmpty(c.macroInline(n))
	}
	if name == "" {
		return body()
	}
	c.unrendered[name] = true
	return append([]string{"[macro: " + name + "]"}, body()...)
}

// ---- links and images ----

func image(n *node) string {
	alt := n.attr("ac:alt")
	if a := find(n, "ri:attachment"); a != nil {
		if f := a.attr("ri:filename"); f != "" {
			if alt == "" {
				alt = f
			}
			return "![" + alt + "](" + escDest(f) + ")"
		}
	}
	if u := find(n, "ri:url"); u != nil {
		if v := u.attr("ri:value"); v != "" {
			return "![" + alt + "](" + escDest(v) + ")"
		}
	}
	return ""
}

func (c *conv) link(n *node) string {
	body := ""
	if b := child(n, "ac:link-body"); b != nil {
		body = strings.Join(strings.Fields(strings.ReplaceAll(c.inline(b.kids), brMark, "")), " ")
	} else if b := child(n, "ac:plain-text-link-body"); b != nil {
		body = strings.Join(strings.Fields(rawText(b)), " ")
	}
	for _, k := range n.kids {
		switch k.name {
		case "ri:page", "ri:blog-post":
			title := k.attr("ri:content-title")
			if body == "" {
				body = title
			}
			kind := "page"
			if k.name == "ri:blog-post" {
				kind = "blog"
			}
			dest := kind + ": " + title
			if sp := k.attr("ri:space-key"); sp != "" {
				dest = kind + ": " + sp + ":" + title
			}
			return "[" + body + "](" + dest + ")"
		case "ri:attachment":
			f := k.attr("ri:filename")
			if body == "" {
				body = f
			}
			return "[" + body + "](attachment: " + f + ")"
		case "ri:user":
			id := k.attr("ri:account-id")
			if id == "" {
				id = k.attr("ri:userkey")
			}
			return "@user:" + id
		case "ri:space":
			if body == "" {
				body = k.attr("ri:space-key")
			}
			return "[" + body + "](space: " + k.attr("ri:space-key") + ")"
		case "ri:url":
			if body == "" {
				body = k.attr("ri:value")
			}
			return "[" + body + "](" + escDest(k.attr("ri:value")) + ")"
		}
	}
	return body
}

// ---- lists ----

func (c *conv) listLines(n *node) []string {
	ordered := n.name == "ol"
	num := 1
	if v, err := strconv.Atoi(strings.TrimSpace(n.attr("start"))); err == nil && v >= 0 {
		num = v
	}
	var lines []string
	for _, li := range n.kids {
		if li.name != "li" {
			continue
		}
		marker := "- "
		if ordered {
			marker = strconv.Itoa(num) + ". "
			num++
		}
		lines = append(lines, c.item(marker, len(marker), li.kids)...)
	}
	return lines
}

func isList(n *node) bool { return n.name == "ul" || n.name == "ol" || n.name == "ac:task-list" }

// item renders one list item: content first, nested lists below, indented
// by width.
func (c *conv) item(marker string, width int, kids []*node) []string {
	var content, lists []*node
	for _, k := range kids {
		if isList(k) {
			lists = append(lists, k)
		} else {
			content = append(content, k)
		}
	}
	text := strings.Join(c.blocks(content), "\n")
	pad := strings.Repeat(" ", width)
	var lines []string
	if text == "" {
		if len(lists) == 0 {
			return nil
		}
		lines = append(lines, strings.TrimRight(marker, " "))
	} else {
		for i, l := range strings.Split(text, "\n") {
			switch {
			case i == 0:
				lines = append(lines, marker+l)
			case l == "":
				lines = append(lines, "")
			default:
				lines = append(lines, pad+l)
			}
		}
	}
	for _, l := range lists {
		var sub []string
		if l.name == "ac:task-list" {
			sub = c.taskLines(l)
		} else {
			sub = c.listLines(l)
		}
		for _, s := range sub {
			lines = append(lines, pad+s)
		}
	}
	return lines
}

func (c *conv) taskLines(n *node) []string {
	var lines []string
	for _, k := range n.kids {
		switch k.name {
		case "ac:task":
			marker := "- [ ] "
			if st := child(k, "ac:task-status"); st != nil && strings.TrimSpace(rawText(st)) == "complete" {
				marker = "- [x] "
			}
			var body []*node
			if b := child(k, "ac:task-body"); b != nil {
				body = b.kids
			} else {
				for _, x := range k.kids {
					if !skipped[x.name] {
						body = append(body, x)
					}
				}
			}
			lines = append(lines, c.item(marker, 2, body)...)
		case "ac:task-list":
			for _, s := range c.taskLines(k) {
				lines = append(lines, "  "+s)
			}
		}
	}
	return lines
}

// ---- tables ----

func collectRows(n *node, out *[]*node) {
	for _, k := range n.kids {
		switch k.name {
		case "tr":
			*out = append(*out, k)
		case "thead", "tbody", "tfoot":
			collectRows(k, out)
		}
	}
}

func spanAttr(n *node, name string, max int) int {
	v, err := strconv.Atoi(strings.TrimSpace(n.attr(name)))
	if err != nil || v < 1 {
		return 1
	}
	if v > max {
		return max
	}
	return v
}

func (c *conv) cell(n *node) string {
	c.inCell++
	defer func() { c.inCell-- }()
	bl := c.blocks(n.kids)
	if c.tableDepth > 1 { // inside a nested table: plain text, escaped by the outer cell
		return strings.Join(strings.Fields(strings.Join(bl, " ")), " ")
	}
	s := strings.ReplaceAll(strings.Join(bl, "\n"), "|", `\|`)
	s = strings.Join(strings.Split(s, "\n"), "<br>")
	for strings.Contains(s, "<br><br>") {
		s = strings.ReplaceAll(s, "<br><br>", "<br>")
	}
	return strings.TrimSuffix(strings.TrimPrefix(s, "<br>"), "<br>")
}

func (c *conv) table(n *node) string {
	nested := c.tableDepth > 0
	if nested {
		c.note("nested table flattened")
	}
	c.tableDepth++
	defer func() { c.tableDepth-- }()

	var trs []*node
	collectRows(n, &trs)
	var rows [][]*node
	for _, tr := range trs {
		var cells []*node
		for _, k := range tr.kids {
			if k.name == "td" || k.name == "th" {
				cells = append(cells, k)
			}
		}
		if len(cells) > 0 {
			rows = append(rows, cells)
		}
	}
	if len(rows) == 0 {
		return ""
	}
	if nested {
		var lines []string
		for _, r := range rows {
			var parts []string
			for _, cl := range r {
				if t := c.cell(cl); t != "" {
					parts = append(parts, t)
				}
			}
			if len(parts) > 0 {
				lines = append(lines, strings.Join(parts, " "))
			}
		}
		return strings.Join(lines, "\n")
	}

	grid := make([][]string, len(rows))
	occ := map[[2]int]bool{}
	ncols := 0
	merged := false
	set := func(r, col int, v string) {
		for len(grid[r]) <= col {
			grid[r] = append(grid[r], "")
		}
		grid[r][col] = v
	}
	for ri, cells := range rows {
		col := 0
		for _, cl := range cells {
			for occ[[2]int{ri, col}] {
				col++
			}
			cs := spanAttr(cl, "colspan", 200)
			rs := spanAttr(cl, "rowspan", len(rows)-ri)
			if cs > 1 || rs > 1 {
				merged = true
			}
			set(ri, col, c.cell(cl))
			for dr := 0; dr < rs; dr++ {
				for dc := 0; dc < cs; dc++ {
					occ[[2]int{ri + dr, col + dc}] = true
					if dr > 0 || dc > 0 {
						set(ri+dr, col+dc, "")
					}
				}
			}
			col += cs
		}
	}
	for _, r := range grid {
		if len(r) > ncols {
			ncols = len(r)
		}
	}
	if merged {
		c.note("table with merged cells simplified")
	}
	line := func(r []string) string {
		cells := make([]string, ncols)
		copy(cells, r)
		return strings.TrimRight("| "+strings.Join(cells, " | ")+" |", " ")
	}
	var sb strings.Builder
	sb.WriteString(line(grid[0]))
	sb.WriteString("\n|")
	for i := 0; i < ncols; i++ {
		sb.WriteString(" --- |")
	}
	for _, r := range grid[1:] {
		sb.WriteString("\n" + line(r))
	}
	return sb.String()
}

// ---- helpers ----

// rawText concatenates all text under n, br as newline, no whitespace folding.
func rawText(n *node) string {
	var sb strings.Builder
	var walk func(*node)
	walk = func(x *node) {
		if x.name == "" {
			sb.WriteString(x.text)
			return
		}
		if x.name == "br" {
			sb.WriteString("\n")
		}
		for _, k := range x.kids {
			walk(k)
		}
	}
	for _, k := range n.kids {
		walk(k)
	}
	return sb.String()
}

// squash folds whitespace runs (including nbsp) to one space.
func squash(s string) string {
	var sb strings.Builder
	space := false
	for _, r := range s {
		switch r {
		case ' ', '\t', '\n', '\r', ' ', '​':
			if r != '​' {
				space = true
			}
			continue
		}
		if space {
			sb.WriteByte(' ')
			space = false
		}
		sb.WriteRune(r)
	}
	if space {
		sb.WriteByte(' ')
	}
	return sb.String()
}

// mark wraps inner in a markdown mark, keeping edge whitespace outside.
func mark(m, inner string) string {
	t := strings.Trim(inner, " \n")
	if strings.Trim(t, brMark) == "" {
		return inner
	}
	lead := inner[:strings.Index(inner, t)]
	trail := inner[len(lead)+len(t):]
	if len(t) > 2*len(m) && strings.HasPrefix(t, m) && strings.HasSuffix(t, m) {
		return inner
	}
	return lead + m + t + m + trail
}

// tidy trims each line, folds repeated spaces and blank lines, and trims the
// ends of an inline run.
func tidy(s string) string {
	lines := strings.Split(s, "\n")
	var out []string
	for _, l := range lines {
		l = strings.Join(strings.Fields(l), " ")
		if l == "" && (len(out) == 0 || out[len(out)-1] == "") {
			continue
		}
		out = append(out, l)
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n")
}

func escDest(s string) string {
	return strings.NewReplacer(" ", "%20", "(", "%28", ")", "%29").Replace(strings.TrimSpace(s))
}

func quote(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if l == "" {
			lines[i] = ">"
		} else {
			lines[i] = "> " + l
		}
	}
	return strings.Join(lines, "\n")
}

func fence(lang, code string) string {
	code = strings.ReplaceAll(code, "\r\n", "\n")
	code = strings.TrimRight(code, "\n")
	code = strings.Trim(strings.TrimLeft(code, "\n"), "\r")
	if f := strings.Fields(lang); len(f) > 0 {
		lang = strings.ReplaceAll(f[0], "`", "")
	} else {
		lang = ""
	}
	f := "```"
	for strings.Contains(code, f) {
		f += "`"
	}
	return f + lang + "\n" + code + "\n" + f
}

func fenceLen(line string) (n int, rest string) {
	t := strings.TrimLeft(line, " >")
	k := 0
	for k < len(t) && t[k] == '`' {
		k++
	}
	if k < 3 {
		return 0, ""
	}
	return k, strings.TrimSpace(t[k:])
}

// finalize joins blocks, strips trailing spaces, collapses blank runs
// (outside fenced code) and ends with exactly one newline.
func finalize(blocks []string) string {
	s := strings.ReplaceAll(strings.Join(blocks, "\n\n"), "\r", "")
	var out []string
	open := 0
	for _, l := range strings.Split(s, "\n") {
		if open > 0 {
			out = append(out, l)
			if n, rest := fenceLen(l); n >= open && rest == "" {
				open = 0
			}
			continue
		}
		l = strings.TrimRight(l, " \t")
		if n, _ := fenceLen(l); n > 0 {
			open = n
		} else if l == "" && (len(out) == 0 || out[len(out)-1] == "") {
			continue
		}
		out = append(out, l)
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, "\n") + "\n"
}

// escapeLines backslash-escapes line starts of running text that markdown
// (or the page-view record separator) would read as syntax. Applied to text
// only, never to code or to the converter's own markers.
func escapeLines(s string) string {
	if s == "" {
		return s
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if needsEscape(l) {
			lines[i] = "\\" + l
		}
	}
	return strings.Join(lines, "\n")
}

func needsEscape(l string) bool {
	t := strings.TrimSpace(l)
	if t == "" {
		return false
	}
	if len(t) >= 3 && strings.Trim(t, t[:1]) == "" && strings.ContainsAny(t[:1], "-*_") {
		return true
	}
	switch t[0] {
	case '#', '>', '\\':
		return true
	case '-', '+', '*':
		return len(t) == 1 || t[1] == ' '
	}
	k := 0
	for k < len(t) && t[k] >= '0' && t[k] <= '9' {
		k++
	}
	if k > 0 && k < len(t) && (t[k] == '.' || t[k] == ')') {
		return k+1 == len(t) || t[k+1] == ' '
	}
	return false
}
