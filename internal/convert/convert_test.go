package convert

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite golden files in testdata/convert")

func eq(a, b []string) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	return reflect.DeepEqual(a, b)
}

type tc struct {
	name   string
	in     string
	want   string
	unrend []string
	notes  []string
}

func TestStorageToMarkdown(t *testing.T) {
	cases := []tc{
		{name: "headings", in: `<h1>One</h1><h2>Two</h2><h3><strong>Three</strong></h3><h6>Six</h6>`,
			want: "# One\n\n## Two\n\n### Three\n\n###### Six\n"},
		{name: "paragraphs and br", in: `<p>a<br />b</p><p>c</p>`, want: "a\\\nb\n\nc\n"},
		{name: "marks", in: `<p><strong>b</strong> <b>b2</b> <em>e</em> <i>i</i> <code>c</code> <s>s</s> <del>d</del> <u>u</u> <span style="color: red;">sp</span></p>`,
			want: "**b** **b2** *e* *i* `c` ~~s~~ ~~d~~ u sp\n"},
		{name: "empty marks dropped and edge space moved", in: `<p>a<strong> </strong>b<strong> x </strong>c<em></em></p>`,
			want: "a b **x** c\n"},
		{name: "link", in: `<p><a href="https://e.com/x">text</a> and <a href="https://e.com/">https://e.com/</a></p>`,
			want: "[text](https://e.com/x) and https://e.com/\n"},
		{name: "unordered nested", in: `<ul><li>a<ul><li>b<ul><li>c</li></ul></li></ul></li><li>d</li></ul>`,
			want: "- a\n  - b\n    - c\n- d\n"},
		{name: "ordered start and nested", in: `<ol start="3"><li>a<ol><li>x</li><li>y</li></ol></li><li>b</li></ol>`,
			want: "3. a\n   1. x\n   2. y\n4. b\n"},
		{name: "list item with paragraph", in: `<ul><li><p>one</p></li><li><p>two</p></li></ul>`, want: "- one\n- two\n"},
		{name: "task list", in: `<ac:task-list><ac:task><ac:task-id>1</ac:task-id><ac:task-status>incomplete</ac:task-status><ac:task-body>do <strong>this</strong></ac:task-body></ac:task><ac:task><ac:task-id>2</ac:task-id><ac:task-status>complete</ac:task-status><ac:task-body><span>done</span></ac:task-body></ac:task></ac:task-list>`,
			want: "- [ ] do **this**\n- [x] done\n"},
		{name: "blockquote", in: `<blockquote><p>q1</p><p>q2</p></blockquote>`, want: "> q1\n>\n> q2\n"},
		{name: "hr", in: `<p>a</p><hr /><p>b</p>`, want: "a\n\n***\n\nb\n"},
		{name: "pre", in: "<pre>line1\n  line2</pre>", want: "```\nline1\n  line2\n```\n"},
		{name: "table basic", in: `<table><colgroup><col /><col /></colgroup><tbody><tr><th>A</th><th>B</th></tr><tr><td>1</td><td>x | y<br />z</td></tr></tbody></table>`,
			want: "| A | B |\n| --- | --- |\n| 1 | x \\| y<br>z |\n"},
		{name: "table without th uses first row", in: `<table><tbody><tr><td>A</td><td>B</td></tr><tr><td>1</td><td>2</td></tr></tbody></table>`,
			want: "| A | B |\n| --- | --- |\n| 1 | 2 |\n"},
		{name: "table cell with paragraphs and list", in: `<table><tr><th>H</th></tr><tr><td><p>a</p><p>b</p><ul><li>x</li><li>y</li></ul></td></tr></table>`,
			want: "| H |\n| --- |\n| a<br>b<br>- x<br>- y |\n"},
		{name: "table merged cells", in: `<table><tbody><tr><th rowspan="2">A</th><th colspan="2">B</th></tr><tr><td>1</td><td>2</td></tr><tr><td>3</td><td>4</td><td>5</td></tr></tbody></table>`,
			want:  "| A | B |  |\n| --- | --- | --- |\n|  | 1 | 2 |\n| 3 | 4 | 5 |\n",
			notes: []string{"table with merged cells simplified"}},
		{name: "table ragged rows padded", in: `<table><tr><th>A</th><th>B</th></tr><tr><td>1</td></tr></table>`,
			want: "| A | B |\n| --- | --- |\n| 1 |\n"[:0] + "| A | B |\n| --- | --- |\n| 1 |  |\n"},
		{name: "nested table", in: `<table><tr><th>H</th></tr><tr><td>before<table><tr><td>n1</td><td>n2 | q</td></tr><tr><td>n3</td></tr></table></td></tr></table>`,
			want:  "| H |\n| --- |\n| before<br>n1 n2 \\| q<br>n3 |\n",
			notes: []string{"nested table flattened"}},
		{name: "code macro with language and CDATA", in: `<ac:structured-macro ac:name="code" ac:schema-version="1" ac:macro-id="x"><ac:parameter ac:name="language">go</ac:parameter><ac:plain-text-body><![CDATA[if a < b && c {
	x := 1
}]]></ac:plain-text-body></ac:structured-macro>`,
			want: "```go\nif a < b && c {\n\tx := 1\n}\n```\n"},
		{name: "code macro CDATA split on ]]>", in: `<ac:structured-macro ac:name="code"><ac:plain-text-body><![CDATA[a ]]]]><![CDATA[> b]]></ac:plain-text-body></ac:structured-macro>`,
			want: "```\na ]]> b\n```\n"},
		{name: "code macro with fence in body", in: "<ac:structured-macro ac:name=\"code\"><ac:plain-text-body><![CDATA[```\nx\n\n\ny]]></ac:plain-text-body></ac:structured-macro>",
			want: "````\n```\nx\n\n\ny\n````\n"},
		{name: "info macro", in: `<ac:structured-macro ac:name="info"><ac:rich-text-body><p>body</p></ac:rich-text-body></ac:structured-macro>`,
			want: "> **Info:**\n>\n> body\n"},
		{name: "note with title", in: `<ac:structured-macro ac:name="note"><ac:parameter ac:name="title">T</ac:parameter><ac:rich-text-body><p>a</p><ul><li>b</li></ul></ac:rich-text-body></ac:structured-macro>`,
			want: "> **Note:** T\n>\n> a\n>\n> - b\n"},
		{name: "warning", in: `<ac:structured-macro ac:name="warning"><ac:rich-text-body><p>w</p></ac:rich-text-body></ac:structured-macro>`,
			want: "> **Warning:**\n>\n> w\n"},
		{name: "tip", in: `<ac:structured-macro ac:name="tip"><ac:rich-text-body><p>t</p></ac:rich-text-body></ac:structured-macro>`,
			want: "> **Tip:**\n>\n> t\n"},
		{name: "panel", in: `<ac:structured-macro ac:name="panel"><ac:parameter ac:name="title">P</ac:parameter><ac:parameter ac:name="bgColor">#fff</ac:parameter><ac:rich-text-body><p>p</p></ac:rich-text-body></ac:structured-macro>`,
			want: "> **Panel:** P\n>\n> p\n"},
		{name: "expand with title", in: `<ac:structured-macro ac:name="expand"><ac:parameter ac:name="title">More</ac:parameter><ac:rich-text-body><p>hidden</p></ac:rich-text-body></ac:structured-macro>`,
			want: "**More**\n\nhidden\n"},
		{name: "expand default title", in: `<ac:structured-macro ac:name="expand"><ac:rich-text-body><p>hidden</p></ac:rich-text-body></ac:structured-macro>`,
			want: "**Details**\n\nhidden\n"},
		{name: "status lozenge", in: `<p>State: <ac:structured-macro ac:name="status"><ac:parameter ac:name="colour">Green</ac:parameter><ac:parameter ac:name="title">DONE</ac:parameter></ac:structured-macro> ok</p>`,
			want: "State: [DONE] ok\n"},
		{name: "status in table cell", in: `<table><tr><th>S</th></tr><tr><td><ac:structured-macro ac:name="status"><ac:parameter ac:name="title">WIP</ac:parameter></ac:structured-macro></td></tr></table>`,
			want: "| S |\n| --- |\n| [WIP] |\n"},
		{name: "file macros", in: `<p><ac:structured-macro ac:name="view-file"><ac:parameter ac:name="name"><ri:attachment ri:filename="a.docx" /></ac:parameter></ac:structured-macro></p><p><ac:structured-macro ac:name="viewpdf"><ac:parameter ac:name="name"><ri:attachment ri:filename="b.pdf" /></ac:parameter></ac:structured-macro></p><p><ac:structured-macro ac:name="multimedia"><ac:parameter ac:name="name"><ri:attachment ri:filename="c.mp4" /></ac:parameter></ac:structured-macro></p>`,
			want: "[file: a.docx]\n\n[file: b.pdf]\n\n[file: c.mp4]\n"},
		{name: "toc inline in paragraph", in: `<p><ac:structured-macro ac:name="toc" ac:schema-version="1" /></p>`,
			want: "[macro: toc]\n", unrend: []string{"toc"}},
		{name: "unknown macros block, sorted and deduplicated", in: `<ac:structured-macro ac:name="children" /><ac:structured-macro ac:name="toc" /><ac:structured-macro ac:name="children" />`,
			want: "[macro: children]\n\n[macro: toc]\n\n[macro: children]\n", unrend: []string{"children", "toc"}},
		{name: "unknown macro keeps body", in: `<ac:structured-macro ac:name="excerpt"><ac:rich-text-body><p>kept</p></ac:rich-text-body></ac:structured-macro>`,
			want: "[macro: excerpt]\n\nkept\n", unrend: []string{"excerpt"}},
		{name: "image attachment", in: `<p><ac:image ac:width="100"><ri:attachment ri:filename="pic.png" ri:version-at-save="1" /></ac:image></p>`,
			want: "![pic.png](pic.png)\n"},
		{name: "image url", in: `<p><ac:image><ri:url ri:value="https://e.com/p.png" /></ac:image></p>`, want: "![](https://e.com/p.png)\n"},
		{name: "page link no body", in: `<p><ac:link><ri:page ri:space-key="EX" ri:content-title="Some Page" /></ac:link></p>`,
			want: "[Some Page](page: EX:Some Page)\n"},
		{name: "page link with body and no space", in: `<p><ac:link><ri:page ri:content-title="Some Page" /><ac:link-body>see <strong>this</strong></ac:link-body></ac:link></p>`,
			want: "[see **this**](page: Some Page)\n"},
		{name: "attachment link", in: `<p><ac:link><ri:attachment ri:filename="f.zip" /></ac:link> <ac:link><ri:attachment ri:filename="g.zip" /><ac:plain-text-link-body><![CDATA[get g]]></ac:plain-text-link-body></ac:link></p>`,
			want: "[f.zip](attachment: f.zip) [get g](attachment: g.zip)\n"},
		{name: "user mention", in: `<p>cc <ac:link><ri:user ri:account-id="5b10ac8d82e05b22cc7d4ef5" /></ac:link></p>`,
			want: "cc @user:5b10ac8d82e05b22cc7d4ef5\n"},
		{name: "user mention by userkey", in: `<p><ac:link><ri:user ri:userkey="557058:00000000-0000-0000-0000-000000000001" /></ac:link> - thanks</p>`,
			want: "@user:557058:00000000-0000-0000-0000-000000000001 - thanks\n"},
		{name: "user mention prefers account id", in: `<p><ac:link><ri:user ri:account-id="A1" ri:userkey="K1" /></ac:link></p>`,
			want: "@user:A1\n"},
		{name: "emoticon", in: `<p><ac:emoticon ac:name="smile" ac:emoji-shortname=":slight_smile:" ac:emoji-fallback="x" /> <ac:emoticon ac:name="tick" /></p>`,
			want: ":smile: :tick:\n"},
		{name: "time", in: `<p>Due <time datetime="2026-12-24" /></p>`, want: "Due 2026-12-24\n"},
		{name: "layout flattened", in: `<ac:layout><ac:layout-section ac:type="two_equal" ac:local-id="a"><ac:layout-cell ac:local-id="b"><p>left</p></ac:layout-cell><ac:layout-cell><p>right</p></ac:layout-cell></ac:layout-section><ac:layout-section ac:type="single"><ac:layout-cell><h2>Bottom</h2></ac:layout-cell></ac:layout-section></ac:layout>`,
			want: "left\n\nright\n\n## Bottom\n"},
		{name: "transparent markers", in: `<p>a <ac:adf-mark key="x"><ac:adf-mark-body>b</ac:adf-mark-body></ac:adf-mark> <ac:inline-comment-marker ac:ref="r">c</ac:inline-comment-marker></p>`,
			want: "a b c\n"},
		{name: "attributes never leak", in: `<p local-id="l" style="x" data-foo="y" ac:local-id="z">t</p>`, want: "t\n"},
		{name: "unknown html element renders children", in: `<section><custom-el>in <foo>side</foo></custom-el></section><div>d</div>`, want: "in side\n\nd\n"},
		{name: "entities", in: `<p>&nbsp;a&nbsp;&nbsp;b &ldquo;q&rdquo; it&rsquo;s &quot;x&quot; &amp; &lt;t&gt;</p>`,
			want: "a b “q” it’s \"x\" & <t>\n"},
		{name: "nbsp-only paragraph dropped", in: `<p>&nbsp;</p><p>x</p>`, want: "x\n"},
		{name: "self-closing empty p", in: `<p local-id="abc" /><p>x</p><p local-id="def" />`, want: "x\n"},
		{name: "empty input", in: ``, want: ""},
		{name: "blank lines collapsed", in: `<p>a</p><p><br /></p><p><br /></p><p>b</p>`, want: "a\n\nb\n"},
		{name: "no trailing spaces", in: `<p>a <br /> b </p>`, want: "a\\\nb\n"},
		{name: "br at paragraph edges dropped", in: `<p><br />a<br /></p><p>b<br /><br />c</p>`, want: "a\n\nb\\\n\\\nc\n"},
		{name: "br in heading and link text", in: `<h2>a<br />b</h2><p><a href="https://e.com">x<br />y</a></p>`, want: "## a b\n\n[x y](https://e.com)\n"},
		{name: "br in list item", in: `<ul><li>a<br />b</li></ul>`, want: "- a\\\n  b\n"},
		{name: "ac namespace undeclared by input still resolves", in: `<p><ac:emoticon ac:name="wink"/></p>`, want: ":wink:\n"},
		{name: "escape: separator-like paragraphs", in: `<p>---</p><p>***</p><p> ___ </p><p>a<br />---</p>`, want: "\\---\n\n\\***\n\n\\___\n\na\\\n\\---\n"},
		{name: "escape: heading char", in: `<p># not a heading</p>`, want: "\\# not a heading\n"},
		{name: "escape: ordered-looking", in: `<p>1. not a list</p><p>2) nor this</p><p>3.14 is fine</p>`, want: "\\1. not a list\n\n\\2) nor this\n\n3.14 is fine\n"},
		{name: "escape: quote char", in: `<p>&gt; not a quote</p>`, want: "\\> not a quote\n"},
		{name: "escape: bullets and backslash", in: `<p>- a</p><p>+ b</p><p>* c</p><p>\d</p><p>mid - dash # hash</p>`, want: "\\- a\n\n\\+ b\n\n\\* c\n\n\\\\d\n\nmid - dash # hash\n"},
		{name: "escape: heading text", in: `<h2># x</h2>`, want: "## \\# x\n"},
		{name: "escape: list item and quote content", in: `<ul><li>- x</li></ul><blockquote><p>&gt; y</p></blockquote>`, want: "- \\- x\n\n> \\> y\n"},
		{name: "escape: table cell", in: `<table><tr><th>H</th></tr><tr><td>- not a list</td></tr></table>`, want: "| H |\n| --- |\n| \\- not a list |\n"},
		{name: "escape: not inside code", in: `<p><code>---</code></p><pre>---
# x</pre><ac:structured-macro ac:name="code"><ac:plain-text-body><![CDATA[---
> y]]></ac:plain-text-body></ac:structured-macro>`, want: "`---`\n\n```\n---\n# x\n```\n\n```\n---\n> y\n```\n"},
		{name: "unclosed tags best effort", in: `<p>hello <strong>wor`, want: "hello **wor**\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := StorageToMarkdown(c.in)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if got.Markdown != c.want {
				t.Errorf("markdown:\n got %q\nwant %q", got.Markdown, c.want)
			}
			if !eq(got.Unrendered, c.unrend) {
				t.Errorf("unrendered: got %v want %v", got.Unrendered, c.unrend)
			}
			if !eq(got.Notes, c.notes) {
				t.Errorf("notes: got %v want %v", got.Notes, c.notes)
			}
			checkShape(t, got.Markdown)
		})
	}
}

// checkShape asserts the output invariants: one final newline, no trailing
// spaces, no blank-line runs (outside fenced code), no leaked attributes.
func checkShape(t *testing.T, md string) {
	t.Helper()
	if md == "" {
		return
	}
	if !strings.HasSuffix(md, "\n") || strings.HasSuffix(md, "\n\n") {
		t.Errorf("must end with exactly one newline: %q", md[max(0, len(md)-10):])
	}
	open := 0
	prevBlank := false
	for _, l := range strings.Split(strings.TrimSuffix(md, "\n"), "\n") {
		if open > 0 {
			if n, rest := fenceLen(l); n >= open && rest == "" {
				open = 0
			}
			prevBlank = false
			continue
		}
		if n, _ := fenceLen(l); n > 0 {
			open = n
			continue
		}
		if l != strings.TrimRight(l, " \t") {
			t.Errorf("trailing space: %q", l)
		}
		if l == "" && prevBlank {
			t.Errorf("blank run")
		}
		prevBlank = l == ""
		for _, bad := range []string{"local-id", "macro-id", "schema-version", "data-"} {
			if strings.Contains(l, bad) {
				t.Errorf("attribute noise %q in %q", bad, l)
			}
		}
	}
}

func TestMultipleUnrenderedAndNotesTogether(t *testing.T) {
	got, err := StorageToMarkdown(`<p><ac:structured-macro ac:name="zeta" /><ac:structured-macro ac:name="alpha" /></p><table><tr><td colspan="2">a<table><tr><td>b</td></tr></table></td></tr></table>`)
	if err != nil {
		t.Fatal(err)
	}
	if !eq(got.Unrendered, []string{"alpha", "zeta"}) {
		t.Errorf("unrendered %v", got.Unrendered)
	}
	if !eq(got.Notes, []string{"nested table flattened", "table with merged cells simplified"}) {
		t.Errorf("notes %v", got.Notes)
	}
}

func TestRobustness(t *testing.T) {
	inputs := []string{
		``, `<`, `<<<<`, `</p>`, `</root>`, `</root><p>after</p>`, `<p>a</p></p><p>b</p>`,
		`<p>unterminated`, `<p att="unterminated`, `<ac:structured-macro ac:name="code"><ac:plain-text-body><![CDATA[never closed`,
		`<table><tr><td colspan="99999999999" rowspan="-4">x</td></tr></table>`,
		`<table><tr><td rowspan="9">x</td></tr><tr></tr></table>`,
		`<ul><li><ul><li><ol start="x"><li>`, `&unknown; &#xZZ; &`, "\x00\x01\x02 binary \xff\xfe",
		strings.Repeat("<b>", 5000), strings.Repeat("<div>", 5000) + "x",
		`<ac:link><ri:user /></ac:link><ac:image /><ac:task-list><ac:task /></ac:task-list>`,
		`<![CDATA[x]]>`, `<!-- c --><?pi x?><!DOCTYPE x>`, `<a href=unquoted>t</a>`,
	}
	for _, in := range inputs {
		name := in
		if len(name) > 20 {
			name = name[:20]
		}
		t.Run(name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("panic: %v", r)
				}
			}()
			res, err := StorageToMarkdown(in)
			if err == nil && res.Markdown != "" && !strings.HasSuffix(res.Markdown, "\n") {
				t.Errorf("bad ending: %q", res.Markdown)
			}
		})
	}
}

func TestGarbageIsErrorOrBestEffort(t *testing.T) {
	res, err := StorageToMarkdown("<<<<")
	if err == nil && res.Markdown != "" {
		t.Logf("best effort: %q", res.Markdown)
	}
	res, err = StorageToMarkdown(`<p>ok</p><p att="trunc`)
	if err != nil {
		t.Fatalf("truncated input should be best effort, got %v", err)
	}
	if !strings.HasPrefix(res.Markdown, "ok\n") {
		t.Errorf("got %q", res.Markdown)
	}
}

func fixtureBody(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "confluence", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Body struct {
			Storage struct {
				Value string `json:"value"`
			} `json:"storage"`
		} `json:"body"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v.Body.Storage.Value
}

func TestGoldens(t *testing.T) {
	for _, g := range []struct{ fixture, golden string }{
		{"page-storage-1", "page-storage-1"},
		{"page-storage-2", "page-storage-2"},
		{"page-storage-3", "page-storage-3"},
		{"page-live", "page-live"},
	} {
		t.Run(g.golden, func(t *testing.T) {
			res, err := StorageToMarkdown(fixtureBody(t, g.fixture))
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join("..", "..", "testdata", "convert", g.golden+".md")
			if *update {
				if err := os.WriteFile(path, []byte(res.Markdown), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v (run with -update)", err)
			}
			if string(want) != res.Markdown {
				t.Errorf("golden mismatch for %s (run with -update and review the diff)", g.golden)
			}
			checkShape(t, res.Markdown)
			checkGolden(t, res)
		})
	}
}

// checkGolden: macros covered by a rule never appear as placeholders, and
// every table row has the same column count.
func checkGolden(t *testing.T, res Result) {
	t.Helper()
	for _, m := range res.Unrendered {
		if hardMacros[m] || inlineMacros[m] {
			t.Errorf("covered macro %q reported unrendered", m)
		}
	}
	for _, l := range strings.Split(res.Markdown, "\n") {
		for m := range hardMacros {
			if strings.Contains(l, "[macro: "+m+"]") {
				t.Errorf("placeholder for covered macro: %q", l)
			}
		}
		for m := range inlineMacros {
			if strings.Contains(l, "[macro: "+m+"]") {
				t.Errorf("placeholder for covered macro: %q", l)
			}
		}
	}
	cols := -1
	for _, l := range strings.Split(res.Markdown, "\n") {
		if !strings.HasPrefix(l, "| ") && !strings.HasPrefix(l, "|") {
			cols = -1
			continue
		}
		n := strings.Count(strings.ReplaceAll(l, `\|`, ""), "|") - 1
		if cols == -1 {
			cols = n
		} else if n != cols {
			t.Errorf("table row has %d columns, want %d: %q", n, cols, l)
		}
	}
}
