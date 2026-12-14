package convert

import "testing"

var advCases = []string{
	"<p>```storage</p>",
	"<p>a</p><ac:structured-macro ac:name=\"code\"><ac:plain-text-body><![CDATA[```storage\n```\n<p>x</p>]]></ac:plain-text-body></ac:structured-macro>",
	"<ac:structured-macro ac:name=\"info\" ac:macro-id=\"M1\"><ac:rich-text-body><p>hi</p><ac:structured-macro ac:name=\"warning\" ac:macro-id=\"M2\"><ac:rich-text-body><p>in</p></ac:rich-text-body></ac:structured-macro></ac:rich-text-body></ac:structured-macro>",
	"<ac:layout><ac:layout-section ac:type=\"two_equal\" ac:local-id=\"L1\"><ac:layout-cell ac:local-id=\"C1\"><table><tbody><tr><th>a</th></tr><tr><td>b</td></tr></tbody></table></ac:layout-cell><ac:layout-cell><p>x</p></ac:layout-cell></ac:layout-section></ac:layout>",
	"<ac:layout></ac:layout>",
	"<ac:structured-macro ac:name=\"info\"><ac:rich-text-body></ac:rich-text-body></ac:structured-macro>",
	"<ac:structured-macro ac:name=\"info\"><ac:rich-text-body/></ac:structured-macro>",
	"<!-- c --><p>a</p><?pi x?><p>b</p>",
	"<p>a</p><!-- ```storage close -->",
	"<p>x <ac:inline-comment-marker ac:ref=\"r1\">text</ac:inline-comment-marker> y</p>",
	"<ac:task-list><ac:task><ac:task-id>5</ac:task-id><ac:task-status>incomplete</ac:task-status><ac:task-body>do</ac:task-body></ac:task></ac:task-list>",
	"<p ac:schema-version=\"2\">x</p>",
	"<ac:structured-macro ac:name=\"toc\" ac:schema-version=\"2\"/>",
	"<ac:structured-macro ac:name=\"toc\" ac:schema-version='1' ac:macro-id='z'/>",
	"<p local-id=\"a\">x</p><ul local-id=\"b\"><li local-id=\"c\">i</li></ul><ul><li>j</li></ul>",
	"<ul><li>a</li></ul><ol><li>b</li></ol><ul><li>c</li></ul>",
	"<p>a</p><x:y xmlns:x=\"u\">z</x:y>",
	"<P>Upper</P><BR/>",
	"<p>  lead\n  trail  </p>\n\n\n<p>b</p>",
	"text only",
	"<p>a</p>trailing",
	"<p>&nbsp;</p><p>&amp;lt; &#x60;&#x60;&#x60;</p>",
	"<p>` ``` ````</p><pre>```\ncode</pre>",
	"<ac:structured-macro ac:name=\"panel\"><ac:rich-text-body><p>a</p></ac:rich-text-body><ac:parameter ac:name=\"x\">y</ac:parameter></ac:structured-macro>",
	"<ac:structured-macro ac:name=\"panel\"><ac:parameter ac:name=\"title\">```storage close</ac:parameter><ac:rich-text-body><p>a</p></ac:rich-text-body></ac:structured-macro>",
	"<blockquote><p>q</p></blockquote><hr/><h1 local-id=\"q\">H</h1>",
	"<p>a</p><ac:structured-macro ac:name=\"info\"><ac:rich-text-body><p>a</p></ac:rich-text-body></ac:structured-macro><ac:structured-macro ac:name=\"info\"><ac:rich-text-body><p>b</p></ac:rich-text-body></ac:structured-macro>",
	"<p>1</p>\n<p>2</p>",
	"<p>a</p> <p>b</p>",
	"<p>a</p> text <p>b</p>",
	"<p>a</p><p> </p><p>b</p>",
	"<p>a</p><p/><p>b</p>",
}

// TestHybridAdversarial round-trips awkward storage: fences inside text and
// CDATA, nested macros, ids that must survive, odd whitespace.
func TestHybridAdversarial(t *testing.T) {
	for _, s := range advCases {
		roundTrip(t, s, s)
	}
}

func TestStripTagAttributeBoundaries(t *testing.T) {
	cases := []struct{ tag, name, want string }{
		{`<p local-id="a" class="x">`, "p", `<p class="x">`},
		{`<p title=' local-id="x"' local-id='y'>`, "p", `<p title=' local-id="x"'>`},
		{`<td data-ac:local-id="z" ac:local-id="a">`, "td", `<td data-ac:local-id="z">`},
		{`<ac:layout-cell ac:local-id="a">`, "ac:layout-cell", `<ac:layout-cell ac:local-id="a">`},
		{`<ac:structured-macro ac:name="toc" ac:schema-version="1" ac:macro-id="m"/>`, "ac:structured-macro", `<ac:structured-macro ac:name="toc" ac:macro-id="m"/>`},
		{`<ac:structured-macro ac:schema-version="2">`, "ac:structured-macro", `<ac:structured-macro ac:schema-version="2">`},
		{`<p title="ac:schema-version=&quot;1&quot;" local-id = "q" >`, "p", `<p title="ac:schema-version=&quot;1&quot;" >`},
	}
	for _, c := range cases {
		if got := stripTag(c.tag, c.name); got != c.want {
			t.Errorf("stripTag(%s) = %s, want %s", c.tag, got, c.want)
		}
	}
	got := KeptIDs(`<p title=' ac:macro-id="x"' local-id="a"><ac:structured-macro ac:macro-id="m" ac:schema-version="1" ac:local-id="l"/></p>`)
	if len(got) != 2 || got[0] != "ac:structured-macro ac:macro-id=m" || got[1] != "ac:structured-macro ac:local-id=l" {
		t.Errorf("KeptIDs = %q", got)
	}
}

func TestDroppedExact(t *testing.T) {
	code := `<ac:structured-macro ac:name="code"><ac:plain-text-body><![CDATA[x]]></ac:plain-text-body></ac:structured-macro>`
	toc := `<ac:structured-macro ac:name="toc" />`
	if got := Dropped(code+toc, ""); len(got) != 1 || got[0] != "toc" {
		t.Errorf("Dropped = %q", got)
	}
	if got := DroppedExact(code+toc, ""); len(got) != 2 || got[0] != "code" || got[1] != "toc" {
		t.Errorf("DroppedExact = %q", got)
	}
	if got := DroppedExact(code+toc, toc+code); len(got) != 0 {
		t.Errorf("DroppedExact kept = %q", got)
	}
	if got := DroppedExact(code+code, code); len(got) != 1 {
		t.Errorf("DroppedExact multiset = %q", got)
	}
}
