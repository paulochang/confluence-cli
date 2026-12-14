package convert

import (
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

func hybridFixtures(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, n := range []string{"page-storage-1", "page-storage-2", "page-storage-3", "page-live"} {
		out[n] = fixtureBody(t, n)
	}
	return out
}

func TestHybridMeasure(t *testing.T) {
	for _, name := range []string{"page-storage-1", "page-storage-2", "page-storage-3", "page-live"} {
		s := fixtureBody(t, name)
		h := ToHybrid(s)
		toks, match, _ := scanXML(s, true)
		hh := &hy{src: s, toks: toks, match: match, containers: true, strip: true}
		segs := hh.segments(0, len(toks), 0)
		var mdB, isB int
		roots := map[string]int{}
		for _, g := range segs {
			if g.kind == "md" {
				mdB += len(g.raw)
			} else {
				isB += len(g.text)
				if g.kind == "island" {
					if tt, _, e := scanXML(g.text, true); e == nil && len(tt) > 0 {
						roots[tt[0].name] += len(g.text)
					}
				}
			}
		}
		var rs []string
		for k, v := range roots {
			rs = append(rs, fmt.Sprintf("%s=%d", k, v))
		}
		sort.Strings(rs)
		if back, err := FromHybrid(h); err != nil || !Equal(back, s) {
			t.Errorf("%s: hybrid does not round trip: %v", name, err)
		}
		if len(h) > len(s) {
			t.Errorf("%s: hybrid (%d bytes) is larger than raw (%d bytes)", name, len(h), len(s))
		}
		t.Logf("%s: raw %d bytes, hybrid %d bytes; storage in markdown %d, in islands/fragments %d; island roots %s", name, len(s), len(h), mdB, isB, strings.Join(rs, " "))
	}
}

func sortedJoin(ss []string) string {
	c := append([]string(nil), ss...)
	sort.Strings(c)
	return strings.Join(c, "\n")
}

var hybridNames = []string{"page-storage-1", "page-storage-2", "page-storage-3", "page-live"}

func roundTrip(t *testing.T, label, s string) string {
	t.Helper()
	h := ToHybrid(s)
	back, err := FromHybrid(h)
	if err != nil {
		t.Errorf("%s: FromHybrid(ToHybrid) failed: %v\nhybrid:\n%s", label, err, h)
		return h
	}
	if Normalize(back) != Normalize(s) {
		t.Errorf("%s: round trip differs\nin:   %s\nback: %s\nhybrid:\n%s", label, Normalize(s), Normalize(back), h)
	}
	if h2 := ToHybrid(s); h2 != h {
		t.Errorf("%s: output is not deterministic", label)
	}
	if a, b := sortedJoin(KeptIDs(s)), sortedJoin(KeptIDs(back)); a != b {
		t.Errorf("%s: kept ids differ\nin:   %s\nback: %s\nhybrid:\n%s", label, a, b, h)
	}
	return h
}

func TestHybridRoundTripFixtures(t *testing.T) {
	for _, n := range hybridNames {
		s := fixtureBody(t, n)
		h := roundTrip(t, n, s)
		for _, re := range []string{`<(?:p|li|ul|ol|h[1-6]|td|th|tr|table)\b[^>]*\blocal-id=`, `ac:schema-version="1"`} {
			if regexp.MustCompile(re).MatchString(h) {
				t.Errorf("%s: hybrid still matches %s", n, re)
			}
		}
		// kept ids survive
		raw := fixtureBody(t, n)
		for _, a := range []string{"ac:macro-id=", `ac:local-id=`} {
			if c := strings.Count(raw, a); c > 0 && strings.Count(h, a) == 0 {
				t.Errorf("%s: %s dropped (%d in storage)", n, a, c)
			}
		}
		// the hybrid of the hybrid's storage is stable
		back, _ := FromHybrid(h)
		if h2 := ToHybrid(back); h2 != h {
			t.Errorf("%s: ToHybrid(FromHybrid(h)) != h", n)
		}
	}
}

func TestHybridGoldens(t *testing.T) {
	for _, n := range hybridNames {
		got := ToHybrid(fixtureBody(t, n))
		path := filepath.Join("..", "..", "testdata", "convert", "hybrid-"+n+".md")
		if *update {
			if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%v (run with -update)", err)
		}
		if string(want) != got {
			t.Errorf("hybrid golden mismatch for %s (run with -update and review the diff)", n)
		}
	}
}

// fixtureBlocks returns the top-level blocks of the fixture bodies.
func fixtureBlocks(t *testing.T) []string {
	var out []string
	for _, n := range hybridNames {
		s := fixtureBody(t, n)
		toks, match, err := scanXML(s, true)
		if err != nil {
			t.Fatal(err)
		}
		h := &hy{src: s, toks: toks, match: match}
		for _, nd := range h.nodes(0, len(toks)) {
			if nd.block {
				out = append(out, s[toks[nd.lo].s:toks[nd.hi].e])
			}
		}
	}
	return out
}

var extraFragments = []string{
	`<p>plain <strong>bold</strong> and <em>it</em> with <a href="https://e.com/?a=1&amp;b=2">link</a></p>`,
	`<h2 local-id="x">Heading</h2>`,
	`<ul local-id="u"><li local-id="l">one</li><li>two<ul><li>deep</li></ul></li></ul>`,
	`<ol><li>a</li><li>b</li></ol>`,
	`<ul><li>second list right after the first</li></ul>`,
	`<ac:task-list><ac:task><ac:task-id>1</ac:task-id><ac:task-status>incomplete</ac:task-status><ac:task-body>do it</ac:task-body></ac:task></ac:task-list>`,
	`<p>Alpha <ac:inline-comment-marker ac:ref="00000000-0000-4000-8000-0000000000aa">gamma</ac:inline-comment-marker> delta.</p>`,
	"<ac:structured-macro ac:name=\"code\" ac:schema-version=\"1\" ac:macro-id=\"m1\"><ac:parameter ac:name=\"language\">go</ac:parameter><ac:plain-text-body><![CDATA[a := \"```\" + \"]]]]><![CDATA[>\"]]></ac:plain-text-body></ac:structured-macro>",
	`<ac:structured-macro ac:name="code"><ac:parameter ac:name="language">storage</ac:parameter><ac:plain-text-body><![CDATA[<p>x</p>]]></ac:plain-text-body></ac:structured-macro>`,
	`<ac:structured-macro ac:name="code"><ac:parameter ac:name="title">T</ac:parameter><ac:plain-text-body><![CDATA[	tab
  two spaces]]></ac:plain-text-body></ac:structured-macro>`,
	`<ac:structured-macro ac:name="toc" ac:macro-id="x" />`,
	`<table><tbody><tr><th>A</th><th>B</th></tr><tr><td>1</td><td>2</td></tr></tbody></table>`,
	`<table class="c"><tbody><tr><th colspan="2">A</th></tr><tr><td>1</td><td>x | y</td></tr></tbody></table>`,
	`<blockquote><p>quoted</p></blockquote>`,
	`<hr />`,
	`<p />`,
	`<p><br /></p>`,
	`<p>a&nbsp;b &lt; c &amp; d &quot;q&quot;</p>`,
	`bare text at top level`,
	`<ac:image><ri:attachment ri:filename="a.png" /></ac:image> <strong>inline run</strong>`,
	`<pre>pre
  text</pre>`,
	"<p>line one<br />line two</p>",
	`<ac:emoticon ac:name="smile" />`,
	`<p>---</p><p>1. not a list</p>`,
	`<p>` + "```storage" + `</p>`,
}

func wrap(r *rand.Rand, inner string, depth int) string {
	if depth > 3 || r.Intn(4) != 0 {
		return inner
	}
	switch r.Intn(4) {
	case 0:
		return `<ac:structured-macro ac:name="info" ac:schema-version="1" ac:macro-id="i"><ac:parameter ac:name="title">T</ac:parameter><ac:rich-text-body>` + wrap(r, inner, depth+1) + `</ac:rich-text-body></ac:structured-macro>`
	case 1:
		return `<ac:structured-macro ac:name="expand"><ac:rich-text-body>` + wrap(r, inner, depth+1) + `</ac:rich-text-body></ac:structured-macro>`
	case 2:
		return `<ac:layout><ac:layout-section ac:type="two_equal"><ac:layout-cell>` + wrap(r, inner, depth+1) + `</ac:layout-cell><ac:layout-cell>` + wrap(r, inner, depth+1) + `</ac:layout-cell></ac:layout-section></ac:layout>`
	}
	return `<ac:structured-macro ac:name="panel"><ac:rich-text-body></ac:rich-text-body></ac:structured-macro>` + inner
}

func TestHybridRandomMixes(t *testing.T) {
	frags := append(append([]string{}, extraFragments...), fixtureBlocks(t)...)
	r := rand.New(rand.NewSource(7))
	seps := []string{"", "\n", "  ", "\n\n"}
	for it := 0; it < 400; it++ {
		var sb strings.Builder
		n := 1 + r.Intn(8)
		for k := 0; k < n; k++ {
			sb.WriteString(wrap(r, frags[r.Intn(len(frags))], 0))
			sb.WriteString(seps[r.Intn(len(seps))])
		}
		roundTrip(t, fmt.Sprintf("mix %d", it), sb.String())
	}
	for i, f := range frags {
		roundTrip(t, fmt.Sprintf("fragment %d", i), f)
	}
}

func TestHybridIslandFences(t *testing.T) {
	code := `<ac:structured-macro ac:name="code"><ac:parameter ac:name="language">storage</ac:parameter><ac:plain-text-body><![CDATA[x ` + "``` y ```` z" + ` ]]]]><![CDATA[> end]]></ac:plain-text-body></ac:structured-macro>`
	h := roundTrip(t, "code in island", code)
	if !strings.HasPrefix(h, "`````storage\n") {
		t.Errorf("fence must be longer than the longest backtick run:\n%s", h)
	}
	for _, s := range []string{
		`<p>` + "`` ``` ````` ```storage" + `</p><ac:structured-macro ac:name="toc" />`,
		`<ac:structured-macro ac:name="x"><ac:plain-text-body><![CDATA[]]></ac:plain-text-body></ac:structured-macro>`,
		`<ac:structured-macro ac:name="x"><ac:plain-text-body><![CDATA[` + "\n```\n\n  ```storage\n" + `]]></ac:plain-text-body></ac:structured-macro>`,
		"<ac:structured-macro ac:name=\"x\"><ac:plain-text-body><![CDATA[\ttabbed\n\t\tmore\r\nwin]]></ac:plain-text-body></ac:structured-macro>",
	} {
		roundTrip(t, s, s)
	}
}

func TestHybridMarkdownBlocksAndEdits(t *testing.T) {
	s := `<h1 local-id="1">Title</h1><p local-id="2">Hello brave world</p><ac:structured-macro ac:name="toc" ac:macro-id="m" /><ul><li>one</li><li>two</li></ul><ac:layout><ac:layout-section ac:type="single"><ac:layout-cell><p>in a cell</p></ac:layout-cell></ac:layout-section></ac:layout>`
	h := ToHybrid(s)
	want := "# Title\n\nHello brave world\n\n```storage\n<ac:structured-macro ac:name=\"toc\" ac:macro-id=\"m\" />\n```\n\n- one\n- two\n\n" +
		"```storage open\n<ac:layout>\n<ac:layout-section ac:type=\"single\">\n<ac:layout-cell>\n```\n\nin a cell\n\n```storage close\n</ac:layout-cell>\n</ac:layout-section>\n</ac:layout>\n```\n"
	if h != want {
		t.Fatalf("hybrid:\n%s\nwant:\n%s", h, want)
	}
	// change one word
	back, err := FromHybrid(strings.Replace(h, "brave", "bold", 1))
	if err != nil {
		t.Fatal(err)
	}
	if !Equal(back, strings.Replace(s, "brave", "bold", 1)) {
		t.Errorf("edit not exact: %s", back)
	}
	// delete the island
	del := strings.Replace(h, "```storage\n<ac:structured-macro ac:name=\"toc\" ac:macro-id=\"m\" />\n```\n\n", "", 1)
	back, err = FromHybrid(del)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(back, "toc") || !strings.Contains(back, "<h1>Title</h1>") || !strings.Contains(back, "<li>two</li>") {
		t.Errorf("island not deleted cleanly: %s", back)
	}
	// edit inside a container
	back, _ = FromHybrid(strings.Replace(h, "in a cell", "edited **cell**", 1))
	if !strings.Contains(back, "<ac:layout-cell><p>edited <strong>cell</strong></p></ac:layout-cell>") {
		t.Errorf("container edit: %s", back)
	}
}

func TestHybridRefusals(t *testing.T) {
	cases := []struct {
		name, in string
		line     int
		frag     string
	}{
		{"malformed island", "text\n\n```storage\n<p>a</p>\n<p>b\n```\n", 5, "not well-formed"},
		{"island line inside", "```storage\n<p>a</p>\n\n<b>x</i>\n```\n", 4, "not well-formed"},
		{"unclosed open", "a\n\n```storage open\n<ac:layout>\n```\n\nb\n", 3, "never closed"},
		{"close without open", "a\n\n```storage close\n</ac:layout>\n```\n", 4, "no matching opening"},
		{"close mismatch", "```storage open\n<ac:layout>\n```\n\n```storage close\n</p>\n```\n", 6, "does not match"},
		{"open that opens nothing", "```storage open\n<p>x</p>\n```\n", 1, "leave at least one tag open"},
		{"unknown storage fence", "```storage nope\n```\n", 1, "unknown storage fence"},
		{"island in list", "- a\n  ```storage\n  <p>x</p>\n  ```\n", 2, "top level"},
		{"island in quote", "> ```storage\n> <p>x</p>\n> ```\n", 1, "top level"},
		{"unclosed island", "a\n\n```storage\n<p>x</p>\n", 3, "unclosed"},
		{"markdown error keeps line", "a\n\n<div>x</div>\n", 3, "raw HTML"},
		{"fragment bad tag", "```storage open\n<ac:layout\n```\n", 2, "unterminated"},
	}
	for _, c := range cases {
		_, err := FromHybrid(c.in)
		var me *MarkdownError
		if !errors.As(err, &me) || me.Line != c.line || !strings.Contains(me.Msg, c.frag) {
			t.Errorf("%s: got %v, want line %d containing %q", c.name, err, c.line, c.frag)
		}
	}
	// removing only the closing island of a container is refused
	h := ToHybrid(`<ac:layout><ac:layout-section><ac:layout-cell><p>x</p></ac:layout-cell></ac:layout-section></ac:layout>`)
	if i := strings.LastIndex(h, "```storage close"); i > 0 {
		if _, err := FromHybrid(h[:i]); err == nil {
			t.Error("missing close island must be refused")
		}
	}
}

func TestHybridPlainMarkdown(t *testing.T) {
	for _, md := range []string{
		"", "# H\n\ntext **b** and `c`\n\n- a\n  - b\n\n1. x\n2. y\n", "```go\nx := 1\n```\n", "```storagex\ncode\n```\n",
		"> q\n\n| A | B |\n| - | - |\n| 1 | 2 |\n\n***\n", "- [ ] t\n- [x] d\n", "a\\\nb  \nc\nd\n",
		"```text\n\ttab kept?\n```\n",
	} {
		want, err1 := MarkdownToStorage(md)
		got, err2 := FromHybrid(md)
		if (err1 == nil) != (err2 == nil) || want != got {
			t.Errorf("%q: MarkdownToStorage %q %v, FromHybrid %q %v", md, want, err1, got, err2)
		}
	}
	// the convert goldens are markdown pages: whatever MarkdownToStorage accepts, FromHybrid accepts identically
	for _, n := range hybridNames {
		b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "convert", n+".md"))
		if err != nil {
			t.Fatal(err)
		}
		want, err1 := MarkdownToStorage(string(b))
		got, err2 := FromHybrid(string(b))
		if (err1 == nil) != (err2 == nil) || want != got {
			t.Errorf("%s.md differs between MarkdownToStorage and FromHybrid", n)
		}
	}
}

func TestHybridMalformedAndEmpty(t *testing.T) {
	if ToHybrid("") != "" {
		t.Error("empty")
	}
	for _, s := range []string{"<p>x", "</p>", "<p a=\"x>y</p>", "<!-- open", "<![CDATA[x", "<a><b></a></b>", "  ", "text only", "<p>a</p></p>"} {
		h := ToHybrid(s) // must not panic
		if _, err := FromHybrid(h); err != nil && (strings.TrimSpace(s) == "" || !strings.HasPrefix(h, "```storage")) {
			t.Errorf("%q: %v", s, err)
		}
	}
	h := ToHybrid("<p>unclosed")
	if _, err := FromHybrid(h); err == nil {
		t.Error("an island holding malformed XML must be refused")
	}
}

func TestHybridBigPage(t *testing.T) {
	var sb strings.Builder
	bodies := []string{fixtureBody(t, "page-storage-2"), fixtureBody(t, "page-storage-3"), fixtureBody(t, "page-storage-1")}
	for sb.Len() < 1<<20 {
		for _, b := range bodies {
			sb.WriteString(b)
		}
	}
	s := sb.String()
	start := time.Now()
	h := ToHybrid(s)
	d1 := time.Since(start)
	start = time.Now()
	back, err := FromHybrid(h)
	d2 := time.Since(start)
	if err != nil || !Equal(back, s) {
		t.Fatalf("big page round trip failed: %v", err)
	}
	t.Logf("%d bytes: ToHybrid %v, FromHybrid %v, hybrid %d bytes", len(s), d1, d2, len(h))
	if d1 > 10*time.Second || d2 > 5*time.Second {
		t.Errorf("too slow: %v %v", d1, d2)
	}
}

var _ = sort.Strings

func TestHybridStripRules(t *testing.T) {
	in := `<p local-id="a">x</p><ul local-id="b"><li local-id="c">i</li></ul>` +
		`<table ac:local-id="t"><tbody><tr ac:local-id="r"><td local-id="d" ac:local-id="e">c</td></tr></tbody></table>` +
		`<ac:structured-macro ac:name="toc" ac:local-id="L1" local-id="L2" ac:macro-id="M1" ac:schema-version="1" />` +
		`<ac:structured-macro ac:name="gliffy" ac:macro-id="M2" ac:schema-version="2" />` +
		`<ac:structured-macro ac:name="x" ac:schema-version='1' />`
	h := ToHybrid(in)
	for _, want := range []string{`ac:local-id="L1"`, `local-id="L2"`, `ac:macro-id="M1"`, `ac:macro-id="M2"`, `ac:schema-version="2"`} {
		if !strings.Contains(h, want) {
			t.Errorf("kept attribute %s missing:\n%s", want, h)
		}
	}
	for _, gone := range []string{`local-id="a"`, `local-id="b"`, `local-id="c"`, `ac:local-id="t"`, `ac:local-id="r"`, `local-id="d"`, `ac:local-id="e"`, `ac:schema-version="1"`, `ac:schema-version='1'`} {
		if strings.Contains(h, gone) {
			t.Errorf("attribute %s should be stripped:\n%s", gone, h)
		}
	}
	// a code macro that carries a macro-id is not turned into markdown
	code := `<ac:structured-macro ac:name="code" ac:macro-id="K"><ac:plain-text-body><![CDATA[x]]></ac:plain-text-body></ac:structured-macro>`
	if h := roundTrip(t, "code macro-id", code); !strings.Contains(h, `ac:macro-id="K"`) || !strings.HasPrefix(h, "```storage") {
		t.Errorf("macro-id lost:\n%s", h)
	}
	roundTrip(t, "strip rules", in)
}
