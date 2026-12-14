package convert

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestMarkdownToStorage(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"heading levels", "# A\n\n###### F\n", `<h1>A</h1><h6>F</h6>`},
		{"heading closing hashes", "## A ##\n", `<h2>A</h2>`},
		{"paragraphs", "a\n\nb\n", `<p>a</p><p>b</p>`},
		{"hard break two spaces", "a  \nb\n", `<p>a<br />b</p>`},
		{"hard break backslash", "a\\\nb\n", `<p>a<br />b</p>`},
		{"newline is a space", "a\nb\n  c\n", `<p>a b c</p>`},
		{"soft wrapped prose", "line one\nline two \nline three\n", `<p>line one line two line three</p>`},
		{"three spaces break", "a   \nb\n", `<p>a<br />b</p>`},
		{"double backslash is literal", "a\\\\\nb\n", `<p>a\ b</p>`},
		{"trailing backslash at end is literal", "a\\\n", `<p>a\</p>`},
		{"break inside emphasis", "**a  \nb**\n", `<p><strong>a<br />b</strong></p>`},
		{"marks", "**b** __b2__ *e* _e2_ `c` ~~s~~ ***x***\n",
			`<p><strong>b</strong> <strong>b2</strong> <em>e</em> <em>e2</em> <code>c</code> <s>s</s> <strong><em>x</em></strong></p>`},
		{"nested marks", "**a *b* c**\n", `<p><strong>a <em>b</em> c</strong></p>`},
		{"intraword underscore is literal", "snake_case_name\n", `<p>snake_case_name</p>`},
		{"lone star literal", "2 * 3 * 4\n", `<p>2 * 3 * 4</p>`},
		{"code span with backtick", "`` a`b ``\n", `<p><code>a` + "`" + `b</code></p>`},
		{"escaping", "a < b & c > d \"q\" 'r'\n", `<p>a &lt; b &amp; c &gt; d "q" 'r'</p>`},
		{"backslash escape", "\\*not em\\* \\# x\n", `<p>*not em* # x</p>`},
		{"code escaping", "`<a & b>`\n", `<p><code>&lt;a &amp; b&gt;</code></p>`},
		{"link", "[t *x*](https://e.com/a?b=1&c=2) [m](mailto:a@b.c) [h](HTTP://E.com)\n",
			`<p><a href="https://e.com/a?b=1&amp;c=2">t <em>x</em></a> <a href="mailto:a@b.c">m</a> <a href="HTTP://E.com">h</a></p>`},
		{"link with parens", "[t](https://e.com/a_(b))\n", `<p><a href="https://e.com/a_(b)">t</a></p>`},
		{"link attribute quote", "[t](https://e.com/\"x'y)\n", `<p><a href="https://e.com/&quot;x&#39;y">t</a></p>`},
		{"literal brackets", "see [macro: toc] and [x]\n", `<p>see [macro: toc] and [x]</p>`},
		{"image attachment", "![alt text](pic.png)\n", `<p><ac:image ac:alt="alt text"><ri:attachment ri:filename="pic.png" /></ac:image></p>`},
		{"image attachment with space", "![](my%20pic.png)\n", `<p><ac:image><ri:attachment ri:filename="my pic.png" /></ac:image></p>`},
		{"image url", "![logo](https://e.com/p.png)\n", `<p><ac:image ac:alt="logo"><ri:url ri:value="https://e.com/p.png" /></ac:image></p>`},
		{"bullets any marker", "- a\n* b\n+ c\n", `<ul><li>a</li><li>b</li><li>c</li></ul>`},
		{"ordered start", "3. a\n4) b\n", `<ol start="3"><li>a</li><li>b</li></ol>`},
		{"nested lists", "- a\n  1. x\n  2. y\n- b\n    - deep\n", `<ul><li>a<ol><li>x</li><li>y</li></ol></li><li>b<ul><li>deep</li></ul></li></ul>`},
		{"ordered nested under ordered", "1. a\n   - x\n2. b\n", `<ol><li>a<ul><li>x</li></ul></li><li>b</li></ol>`},
		{"loose list", "- a\n\n- b\n", `<ul><li>a</li><li>b</li></ul>`},
		{"item continuation", "- a\n  b\n", `<ul><li>a b</li></ul>`},
		{"item hard break", "- a\\\n  b\n", `<ul><li>a<br />b</li></ul>`},
		{"quote soft and hard", "> a\n> b  \n> c\n", `<blockquote><p>a b<br />c</p></blockquote>`},
		{"task list", "- [ ] one\n- [x] two **b**\n  - [ ] sub\n",
			`<ac:task-list><ac:task><ac:task-id>1</ac:task-id><ac:task-status>incomplete</ac:task-status><ac:task-body>one</ac:task-body></ac:task>` +
				`<ac:task><ac:task-id>2</ac:task-id><ac:task-status>complete</ac:task-status><ac:task-body>two <strong>b</strong></ac:task-body></ac:task>` +
				`<ac:task-list><ac:task><ac:task-id>3</ac:task-id><ac:task-status>incomplete</ac:task-status><ac:task-body>sub</ac:task-body></ac:task></ac:task-list></ac:task-list>`},
		{"code fence with language", "```go\nif a < b {\n}\n```\n",
			`<ac:structured-macro ac:name="code"><ac:parameter ac:name="language">go</ac:parameter><ac:plain-text-body><![CDATA[if a < b {` + "\n" + `}]]></ac:plain-text-body></ac:structured-macro>`},
		{"code fence plain", "```\nx\n```\n", `<ac:structured-macro ac:name="code"><ac:plain-text-body><![CDATA[x]]></ac:plain-text-body></ac:structured-macro>`},
		{"code fence ]]> split", "```\na ]]> b\n```\n",
			`<ac:structured-macro ac:name="code"><ac:plain-text-body><![CDATA[a ]]]]><![CDATA[> b]]></ac:plain-text-body></ac:structured-macro>`},
		{"long fence holds short fence", "````\n```\nx\n```\n````\n",
			"<ac:structured-macro ac:name=\"code\"><ac:plain-text-body><![CDATA[```\nx\n```]]></ac:plain-text-body></ac:structured-macro>"},
		{"empty fence", "```\n```\n", `<ac:structured-macro ac:name="code"><ac:plain-text-body><![CDATA[]]></ac:plain-text-body></ac:structured-macro>`},
		{"blockquote", "> q1\n>\n> q2\n", `<blockquote><p>q1</p><p>q2</p></blockquote>`},
		{"nested quote and list", "> a\n>\n> - x\n> > in\n", `<blockquote><p>a</p><ul><li>x</li></ul><blockquote><p>in</p></blockquote></blockquote>`},
		{"hr", "a\n\n---\n\n***\n\n___\n", `<p>a</p><hr /><hr /><hr />`},
		{"table", "| A | B |\n| :-- | --: |\n| 1 | x \\| y<br>z |\n| 2 |\n",
			`<table><tbody><tr><th><p>A</p></th><th><p>B</p></th></tr><tr><td><p>1</p></td><td><p>x | y<br />z</p></td></tr><tr><td><p>2</p></td><td><p /></td></tr></tbody></table>`},
		{"table without outer pipes", "A | B\n--- | ---\n1 | **2**\n", `<table><tbody><tr><th><p>A</p></th><th><p>B</p></th></tr><tr><td><p>1</p></td><td><p><strong>2</strong></p></td></tr></tbody></table>`},
		{"empty", "", ``},
		{"crlf and bom", "\xef\xbb\xbfa\r\n\r\nb\r\n", `<p>a</p><p>b</p>`},
		{"paragraph interrupted by heading and list", "a\n# h\nb\n- x\n", `<p>a</p><h1>h</h1><p>b</p><ul><li>x</li></ul>`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := MarkdownToStorage(c.in)
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Fatalf("got  %s\nwant %s", got, c.want)
			}
			if err := CheckStorage(got); err != nil {
				t.Fatalf("output not well-formed: %v", err)
			}
		})
	}
}

func TestMarkdownRefusals(t *testing.T) {
	cases := []struct {
		name, in string
		line     int
		frag     string
	}{
		{"raw html block", "ok\n\n<div>x</div>\n", 3, "raw HTML"},
		{"raw html inline", "a\nb <b>x</b>\n", 2, "raw HTML"},
		{"html comment", "<!-- c -->\n", 1, "raw HTML"},
		{"autolink", "see <https://e.com>\n", 1, "raw HTML"},
		{"br outside table", "a<br>b\n", 1, "raw HTML"},
		{"setext equals", "Title\n=====\n", 2, "setext"},
		{"setext dashes", "x\n\nTitle\n---\n", 4, "setext"},
		{"indented code", "a\n\n    code\n", 3, "indented code"},
		{"tilde fence", "~~~\nx\n~~~\n", 1, "~~~"},
		{"unclosed fence", "a\n\n```go\nx\n", 3, "unclosed"},
		{"fence info words", "```go title=x\n```\n", 1, "single language"},
		{"footnote ref", "a [^1]\n", 1, "footnotes"},
		{"footnote def", "a\n\n[^1]: note\n", 3, "footnotes"},
		{"ref link", "x\ny [t][ref]\n", 2, "reference-style links"},
		{"ref def", "[ref]: https://e.com\n", 1, "reference-style"},
		{"javascript link", "a\n\n[x](javascript:alert(1))\n", 3, `scheme "javascript"`},
		{"data link", "[x](data:text/html,hi)\n", 1, `scheme "data"`},
		{"relative link", "[x](/wiki/a)\n", 1, "absolute"},
		{"page link", "[x](page: Title)\n", 1, `scheme "page"`},
		{"link title", "[x](https://e.com \"t\")\n", 1, "titles"},
		{"empty link dest", "[x]()\n", 1, "empty link"},
		{"image path", "![a](../x.png)\n", 1, "attachment file name"},
		{"image bad scheme", "![a](ftp://h/x.png)\n", 1, "scheme"},
		{"list item with code", "- a\n  ```\n  x\n  ```\n", 2, "only a paragraph"},
		{"list item two paragraphs", "- a\n\n  b\n", 3, "only a paragraph"},
		{"lazy continuation", "- a\nb\n", 2, "unindented"},
		{"mixed task list", "- [ ] a\n- b\n", 1, "mixes"},
		{"task item with bullet child", "- [ ] a\n  - b\n", 2, "only a paragraph"},
		{"table too many cells", "| A |\n| - |\n| 1 | 2 |\n", 3, "more cells"},
		{"control char", "a\n\x01\n", 2, "not allowed in XML"},
		{"html in table cell", "| A |\n| - |\n| <b>x</b> |\n", 3, "raw HTML"},
		{"html in heading", "# a\n## <i>x</i>\n", 2, "raw HTML"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := MarkdownToStorage(c.in)
			var me *MarkdownError
			if !errors.As(err, &me) {
				t.Fatalf("want *MarkdownError, got %v", err)
			}
			if me.Line != c.line || !strings.Contains(me.Msg, c.frag) {
				t.Fatalf("got line %d %q, want line %d containing %q", me.Line, me.Msg, c.line, c.frag)
			}
			if !strings.HasPrefix(err.Error(), "line ") || !strings.HasSuffix(err.Error(), "; use --format storage") {
				t.Fatalf("bad error text %q", err.Error())
			}
		})
	}
	_, err := MarkdownToStorage("a\n\n<div>\n")
	if err.Error() != "line 3: raw HTML is not supported; use --format storage" {
		t.Fatalf("got %q", err)
	}
}

// Canonical markdown must survive markdown -> storage -> markdown unchanged.
func TestMarkdownRoundTrip(t *testing.T) {
	cases := []string{
		"# One\n\n## Two\n\n###### Six\n",
		"a\n\nb\n",
		"line one\\\nline two\\\nline three\n",
		"a\\\n\\\nb\n",
		"**b** *e* `c` ~~s~~ ***x***\n",
		"**a *b* c**\n",
		"[text](https://e.com/x?a=1&b=2) and [m](mailto:a@b.c)\n",
		"\\# not a heading\n",
		"- a\n- b\n  - c\n    - d\n- e\n",
		"1. a\n   - x\n   - y\n2. b\n3. c\n",
		"3. a\n4. b\n",
		"- one\\\n  two\n- three\n",
		"> a\\\n> b\n",
		"**a\\\nb**\n",
		"- [ ] todo\n- [x] done **b**\n",
		"> q1\n>\n> q2\n",
		"> a\n>\n> - x\n>\n> > in\n",
		"before\n\n***\n\nafter\n",
		"```go\nfunc f() { return a < b }\n```\n",
		"```\nplain\n\n  indented\n```\n",
		"```\na ]]> b\n```\n",
		"````\n```\nnested\n```\n````\n",
		"| A | B |\n| --- | --- |\n| 1 | 2 |\n| x \\| y | z<br>w |\n",
		"![pic.png](pic.png)\n",
		"![a nice picture](pic.png)\n",
		"![](https://e.com/p.png)\n",
		"![logo](https://e.com/p.png)\n",
		"para with ![i](a.png) inline and [![x](a.png)](https://e.com)\n",
		"a < b & c > d\n",
		"# H\n\ntext\n\n- l\n\n```\nc\n```\n\n| A |\n| --- |\n| 1 |\n\n***\n",
	}
	for _, md := range cases {
		st, err := MarkdownToStorage(md)
		if err != nil {
			t.Fatalf("%q: %v", md, err)
		}
		res, err := StorageToMarkdown(st)
		if err != nil {
			t.Fatalf("%q: %v", md, err)
		}
		if res.Markdown != md {
			t.Errorf("round trip changed\nmd:      %q\nstorage: %s\nback:    %q", md, st, res.Markdown)
		}
		// and it is idempotent
		st2, _ := MarkdownToStorage(res.Markdown)
		if st2 != st {
			t.Errorf("storage not stable for %q", md)
		}
	}
}

// Non-canonical input normalises to the canonical form.
func TestMarkdownCanonicalisation(t *testing.T) {
	cases := []struct{ in, want string }{
		{"a  \nb\n", "a\\\nb\n"},
		{"a\\\nb\n", "a\\\nb\n"},
		{"a\nb\n", "a b\n"},
		{"soft\nwrapped\nprose  \nhard\n", "soft wrapped prose\\\nhard\n"},
		{"- a\n  b\n", "- a b\n"},
		{"__b__ _e_\n", "**b** *e*\n"},
		{"* a\n+ b\n", "- a\n- b\n"},
		{"1. a\n1. b\n", "1. a\n2. b\n"},
		{"---\n", "***\n"},
		{"___\n", "***\n"},
		{"| A | B |\n| :-: | --: |\n| 1 | 2 |\n", "| A | B |\n| --- | --- |\n| 1 | 2 |\n"},
		{"![](pic.png)\n", "![pic.png](pic.png)\n"},
		{"## A ##\n", "## A\n"},
		{"- a\n\n- b\n", "- a\n- b\n"},
		{"```go\nx\n```\n\n\n\ny\n", "```go\nx\n```\n\ny\n"},
	}
	for _, c := range cases {
		st, err := MarkdownToStorage(c.in)
		if err != nil {
			t.Fatalf("%q: %v", c.in, err)
		}
		res, _ := StorageToMarkdown(st)
		if res.Markdown != c.want {
			t.Errorf("%q: got %q want %q", c.in, res.Markdown, c.want)
		}
	}
}

func TestCheckStorage(t *testing.T) {
	good := []string{
		``, `plain text`, `<p>a&nbsp;b &amp; c &copy;</p>`, `<p>a<br />b</p>`,
		`<ac:structured-macro ac:name="code"><ac:plain-text-body><![CDATA[a < b ]]]]><![CDATA[> c]]></ac:plain-text-body></ac:structured-macro>`,
		`<ac:image><ri:url ri:value="https://e.com/x" /></ac:image>`, "<p>a</p>\n<p>b</p>",
		`<p xmlns:ac="urn:x">a</p>`, `<p local-id="1" />`,
	}
	for _, s := range good {
		if err := CheckStorage(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	bad := []struct {
		in        string
		line, col int
		frag      string
	}{
		{"<p>a</p>\n<p>b", 2, 0, "closed by"},
		{"<p>a<br>b</p>", 1, 0, "closed by"},
		{"<p>a</b></p>", 1, 0, "element"},
		{"<p>\n\n<a href=x>t</a></p>", 3, 0, "unquoted"},
		{"<p>&bogus;</p>", 1, 0, "entity"},
		{"a</root><root>b", 1, 0, "stray"},
		{"<p>a & b</p>", 1, 0, "entity"},
		{"<p>a</p>\n<ac:link><ri:page></ac:link>", 2, 0, "closed by"},
	}
	for _, c := range bad {
		err := CheckStorage(c.in)
		var se *StorageError
		if !errors.As(err, &se) {
			t.Errorf("%q: want *StorageError, got %v", c.in, err)
			continue
		}
		if se.Line != c.line || se.Column < 1 || !strings.Contains(se.Msg, c.frag) {
			t.Errorf("%q: got line %d col %d %q, want line %d containing %q", c.in, se.Line, se.Column, se.Msg, c.line, c.frag)
		}
		if !strings.Contains(err.Error(), "line ") || !strings.Contains(err.Error(), "column ") {
			t.Errorf("error text %q", err)
		}
	}
}

func TestNormalize(t *testing.T) {
	same := []struct{ name, a, b string }{
		{"local-id", `<p local-id="abc">x</p>`, `<p>x</p>`},
		{"empty page local-id", `<p local-id="u-1" />`, `<p />`},
		{"ac local-id and macro-id", `<ac:task-list ac:local-id="1"><ac:task ac:local-id="2"><ac:task-id>1</ac:task-id></ac:task></ac:task-list>`,
			`<ac:task-list><ac:task><ac:task-id>1</ac:task-id></ac:task></ac:task-list>`},
		{"attribute order", `<a href="x" title="t">l</a>`, `<a title="t" href="x">l</a>`},
		{"whitespace between blocks", "<ul>\n  <li>a</li>\n  <li>b</li>\n</ul>\n<p>c</p>\n", `<ul><li>a</li><li>b</li></ul><p>c</p>`},
		{"entities and cdata", `<p>a&nbsp;b &amp; &lt;</p>`, "<p>a b &amp; &lt;</p>"},
		{"empty element forms", `<p><br /></p>`, `<p><br></br></p>`},
		{"probe: code macro as sent vs stored",
			`<ac:structured-macro ac:name="code"><ac:parameter ac:name="language">go</ac:parameter><ac:plain-text-body><![CDATA[if a < b {` + "\n  x()\n" + `}]]></ac:plain-text-body></ac:structured-macro><p>after</p>`,
			`<ac:structured-macro ac:name="code" ac:schema-version="1" ac:macro-id="3f1c2d4e-0000-4000-8000-123456789abc"><ac:parameter ac:name="language">go</ac:parameter><ac:plain-text-body><![CDATA[if a < b {` + "\n  x()\n" + `}]]></ac:plain-text-body></ac:structured-macro><p>after</p>`},
	}
	for _, c := range same {
		if !Equal(c.a, c.b) {
			t.Errorf("%s: not equal\n%s\n%s", c.name, Normalize(c.a), Normalize(c.b))
		}
	}
	differ := []struct{ name, a, b string }{
		{"text", `<p>a</p>`, `<p>b</p>`},
		{"inline code spaces", `<p><code>a  b</code></p>`, `<p><code>a b</code></p>`},
		{"text runs", "<p>a   b\n c</p>", `<p>a b c</p>`},
		{"cell whitespace", `<td>a  b</td>`, `<td>a b</td>`},
		{"lone space", `<p> </p>`, `<p></p>`},
		{"inline space is content", `<p><b>a</b> <i>b</i></p>`, `<p><b>a</b><i>b</i></p>`},
		{"code whitespace kept", `<ac:plain-text-body><![CDATA[a  b]]></ac:plain-text-body>`, `<ac:plain-text-body><![CDATA[a b]]></ac:plain-text-body>`},
		{"pre whitespace kept", "<pre>a\n\nb</pre>", "<pre>a\nb</pre>"},
		{"other attribute", `<a href="x">l</a>`, `<a href="y">l</a>`},
		{"macro name", `<ac:structured-macro ac:name="a" />`, `<ac:structured-macro ac:name="b" />`},
	}
	for _, c := range differ {
		if Equal(c.a, c.b) {
			t.Errorf("%s: equal but should differ", c.name)
		}
	}
	if got := Normalize(`<p b="1" a="2">x`); got == "" {
		t.Error("unparseable input must come back unchanged")
	}
	if got := Normalize(`<p local-id="a" b="2" a="1">x&amp;y</p>`); got != `<p a="1" b="2">x&amp;y</p>` {
		t.Errorf("got %s", got)
	}
}

func TestMacros(t *testing.T) {
	old := `<p>x</p><ac:structured-macro ac:name="toc" ac:macro-id="1" /><ac:structured-macro ac:name="info"><ac:rich-text-body><p>n <ac:structured-macro ac:name="status"><ac:parameter ac:name="title">ok</ac:parameter></ac:structured-macro></p></ac:rich-text-body></ac:structured-macro>` +
		`<ac:structured-macro ac:name="toc" /><ac:structured-macro ac:name="code"><ac:plain-text-body><![CDATA[x]]></ac:plain-text-body></ac:structured-macro>` +
		`<p><ac:link><ri:page ri:content-title="T" /></ac:link> <ac:link><ri:user ri:account-id="1" /></ac:link> <ac:link><ri:url ri:value="https://e.com" /></ac:link> <ac:emoticon ac:name="smile" /> <time datetime="2026-01-01" /> <ac:inline-comment-marker ac:ref="r">t</ac:inline-comment-marker></p>` +
		`<ac:image><ri:attachment ri:filename="a.png" /></ac:image>`
	want := []string{"toc", "info", "status", "toc", "code", "link:page", "link:user", "emoticon", "time", "inline-comment-marker"}
	if got := Macros(old); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v", got)
	}
	// markdown update of that page: only a code macro and a paragraph remain
	nw, _ := MarkdownToStorage("x\n\n```\nx\n```\n")
	d := Dropped(old, nw)
	if strings.Join(d, ",") != "toc,info,status,toc,link:page,link:user,emoticon,time,inline-comment-marker" {
		t.Fatalf("dropped %v", d)
	}
	// multiset: one of two toc kept
	if d := Dropped(`<ac:structured-macro ac:name="toc" /><ac:structured-macro ac:name="toc" />`, `<ac:structured-macro ac:name="toc" />`); len(d) != 1 || d[0] != "toc" {
		t.Fatalf("dropped %v", d)
	}
	if len(Macros("")) != 0 || len(Dropped(`<p>a</p>`, ``)) != 0 {
		t.Fatal("no macros expected")
	}
}

func TestMarkdownMoreRefusals(t *testing.T) {
	cases := []struct {
		name, in string
		line     int
		frag     string
	}{
		{"image title", "a\n![a](f.png \"t\")\n", 2, "image titles"},
		{"image space", "![a](my file.png)\n", 1, "image titles"},
		{"image url title", "![a](https://e.com/x.png \"t\")\n", 1, "image titles"},
		{"nested link", "a\n\n[[a](http://x)](http://y)\n", 3, "inside link text"},
		{"nested link via emphasis", "[*[a](http://x)*](http://y)\n", 1, "inside link text"},
		{"U+FFFE", "a\nb\ufffe\n", 2, "U+FFFE"},
		{"U+FFFF", "\uffff\n", 1, "U+FFFF"},
		{"invalid utf8", "ok\n\xff\n", 2, "invalid UTF-8"},
		{"surrogate", "x\n\xed\xa0\x80\n", 2, "invalid UTF-8"},
		{"nul", "\x00\n", 1, "U+0000"},
		{"quote depth", strings.Repeat("> ", 25) + "x\n", 1, "too deeply"},
		{"list depth", strings.Repeat("  ", 0) + strings.Repeat("- a\n", 1) + nestedList(25), 0, "too deeply"},
	}
	for _, c := range cases {
		_, err := MarkdownToStorage(c.in)
		var me *MarkdownError
		if !errors.As(err, &me) || !strings.Contains(me.Msg, c.frag) || (c.line > 0 && me.Line != c.line) {
			t.Errorf("%s: got %v, want line %d containing %q", c.name, err, c.line, c.frag)
		}
	}
	if _, err := MarkdownToStorage("[a ![i](p.png)](https://e.com)\n" + strings.Repeat("> ", 15) + "x\n"); err != nil {
		t.Fatal(err)
	}
	for _, in := range []string{"\ufffd \u0085 \U0001F600\n"} {
		if _, err := MarkdownToStorage(in); err != nil {
			t.Fatal(err)
		}
	}
}

func nestedList(depth int) string {
	var sb strings.Builder
	for i := 0; i < depth; i++ {
		sb.WriteString(strings.Repeat("    ", i) + "- a\n")
	}
	return sb.String()
}

func TestCheckStorageInvalidChars(t *testing.T) {
	for _, in := range []string{"<p>a\ufffeb</p>", "<p>\uffff</p>", "<p>a\x01</p>", "<p>\xff</p>", "<p>\xed\xa0\x80</p>", "<p>&#xFFFE;</p>", "<p>&#1;</p>"} {
		var se *StorageError
		if err := CheckStorage(in); !errors.As(err, &se) {
			t.Errorf("%q: want StorageError, got %v", in, err)
		}
	}
	if err := CheckStorage("<p>\ufffd\t\n\U0001F600</p>"); err != nil {
		t.Error(err)
	}
}

func TestDroppedFormatting(t *testing.T) {
	cases := []struct{ name, old, want string }{
		{"underline sub sup", `<p><u>a</u> x<sub>1</sub> x<sup>2</sup></p>`, "underline,subscript,superscript"},
		{"colour", `<p><span style="color: rgb(255,0,0);">r</span> <span style="background-color: #fff">b</span> <span style="font-size: 20px">s</span> <span>plain</span></p>`, "colour,colour,span style"},
		{"alignment", `<p style="text-align: center;">c</p><h2 style="text-align: right;">r</h2><p style="margin-left: 30px;">m</p>`, "alignment,alignment"},
		{"image", `<ac:image ac:width="300" ac:height="100" ac:align="center" ac:alt="a"><ri:attachment ri:filename="a.png" /></ac:image><ac:image ac:alt="a"><ri:attachment ri:filename="b.png" /></ac:image>`, "image size,image attributes"},
		{"merged cells", `<table><tr><th colspan="2">h</th></tr><tr><td rowspan="2">a</td><td colspan="1" data-highlight-colour="red">b</td></tr></table>`, "merged cells,merged cells,cell attributes"},
		{"plain table cells and local-id", `<table data-layout="default" ac:local-id="x"><tr><th ac:local-id="1">h</th></tr><tr><td colspan="1">a</td></tr></table>`, ""},
		{"code params", `<ac:structured-macro ac:name="code"><ac:parameter ac:name="language">go</ac:parameter><ac:parameter ac:name="title">T</ac:parameter><ac:parameter ac:name="collapse">true</ac:parameter><ac:parameter ac:name="linenumbers">true</ac:parameter><ac:plain-text-body><![CDATA[x]]></ac:plain-text-body></ac:structured-macro>`, "code title,code collapse,code linenumbers"},
		{"code with language only", `<ac:structured-macro ac:name="code"><ac:parameter ac:name="language">go</ac:parameter><ac:plain-text-body><![CDATA[x]]></ac:plain-text-body></ac:structured-macro>`, ""},
	}
	for _, c := range cases {
		if got := strings.Join(Dropped(c.old, ""), ","); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
	// the new body keeping a feature accounts for it
	if d := Dropped(`<p><u>a</u></p>`, `<p><u>b</u></p>`); len(d) != 0 {
		t.Errorf("got %v", d)
	}
}

// Pathological inputs must finish quickly (linear-ish), never hang.
func TestMarkdownPathologicalInputs(t *testing.T) {
	size := 10 << 20
	if testing.Short() {
		size = 1 << 20
	}
	rep := func(unit string) string { return strings.Repeat(unit, size/len(unit)) }
	var runs strings.Builder
	for n := 1; runs.Len() < size; n++ {
		runs.WriteString(strings.Repeat("`", n) + "a ")
	}
	patterns := map[string]string{
		"star-a":         rep("*a "),
		"double-star":    rep("**a "),
		"underscore":     rep("_a "),
		"tilde":          rep("~~a "),
		"open-bracket":   rep("["),
		"bracket-paren":  rep("[a]("),
		"image-bracket":  rep("![a]("),
		"open-paren":     rep("("),
		"backtick":       rep("`"),
		"backtick-pairs": rep("`a"),
		"backtick-runs":  runs.String(),
		"quote":          rep(">"),
		"quote-space":    rep("> "),
		"dash-list":      rep("- "),
		"dash-a":         rep("- a "),
		"ordered":        rep("1. "),
		"quote-list":     rep("> - "),
		"backslash":      rep("\\"),
		"lt":             rep("<"),
		"pipes":          "| a |\n| - |\n" + rep("| *a | [x]( "),
		"many-lines":     rep("*a\n"),
		"nested-indent":  rep("- a\n  "),
	}
	for name, in := range patterns {
		start := time.Now()
		_, _ = MarkdownToStorage(in)
		if d := time.Since(start); d > 20*time.Second {
			t.Errorf("%s: took %v", name, d)
		} else {
			t.Logf("%s: %v", name, d)
		}
	}
}
