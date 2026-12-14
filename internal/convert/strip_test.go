package convert

import (
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var removedAttr = regexp.MustCompile(`(?i)^\s+(?:ac:local-id|local-id|ac:schema-version)\s*=\s*(?:"[^"]*"|'[^']*')`)

// onlyAttrsRemoved checks that got is s with whole id attributes (and the
// whitespace in front of each) deleted, and nothing else.
func onlyAttrsRemoved(t *testing.T, s, got string) {
	t.Helper()
	type pos struct{ i, j int }
	var alts []pos // other ways to read the same prefix: skip an attribute here
	i, j := 0, 0
	for {
		if i == len(s) && j == len(got) {
			return
		}
		if i < len(s) {
			if m := removedAttr.FindString(s[i:]); m != "" {
				alts = append(alts, pos{i + len(m), j})
			}
			if j < len(got) && s[i] == got[j] {
				i++
				j++
				continue
			}
		}
		if len(alts) == 0 {
			t.Fatalf("the output is not the input minus whole id attributes (stuck at input byte %d, output byte %d)", i, j)
		}
		p := alts[len(alts)-1]
		alts = alts[:len(alts)-1]
		i, j = p.i, p.j
	}
}

func sorted(a []string) []string {
	b := append([]string{}, a...)
	sort.Strings(b)
	return b
}

func checkStrip(t *testing.T, s string) {
	t.Helper()
	got := Strip(s)
	if !reflect.DeepEqual(sorted(KeptIDs(s)), sorted(KeptIDs(got))) {
		t.Errorf("KeptIDs changed:\n%q\n%q", KeptIDs(s), KeptIDs(got))
	}
	if Normalize(got) != Normalize(s) {
		t.Errorf("Normalize differs")
	}
	if Strip(got) != got {
		t.Errorf("Strip is not idempotent")
	}
	onlyAttrsRemoved(t, s, got)
}

func TestStripFixtures(t *testing.T) {
	for _, name := range []string{"page-storage-1", "page-storage-2", "page-storage-3", "page-live"} {
		s := fixtureBody(t, name)
		checkStrip(t, s)
		got := Strip(s)
		t.Logf("%s: raw %d bytes, stripped %d", name, len(s), len(got))
		if len(got) >= len(s) && strings.Contains(s, "local-id") {
			t.Errorf("%s: nothing stripped", name)
		}
	}
}

var stripCases = []string{
	`<p local-id="a" class="x">t</p>`,
	`<p title=' local-id="x"' local-id='y'>t</p>`,
	`<p title="ac:schema-version=&quot;1&quot;" local-id = "q" >t</p>`,
	`<p>a</p><ac:structured-macro ac:name="code"><ac:plain-text-body><![CDATA[<p local-id="x">]]></ac:plain-text-body></ac:structured-macro>`,
	`<!-- <p local-id="c"> --><p local-id="d">t</p><?pi local-id="e"?>`,
	`<ac:structured-macro ac:name="toc" ac:schema-version="1" ac:macro-id="m"/>`,
	`<ac:structured-macro ac:name="toc" ac:schema-version="2" ac:macro-id="m"/>`,
	`<ac:structured-macro ac:name="info" ac:schema-version='1' ac:local-id="l" ac:macro-id='z'><ac:rich-text-body><p local-id="p">x</p></ac:rich-text-body></ac:structured-macro>`,
	`<ac:layout><ac:layout-section ac:type="two_equal" ac:local-id="L1"><ac:layout-cell ac:local-id="C1"><table local-id="t"><tbody><tr ac:local-id="r"><td ac:local-id="d">b</td></tr></tbody></table></ac:layout-cell></ac:layout-section></ac:layout>`,
	`<td data-ac:local-id="z" ac:local-id="a">x</td>`,
	`<p>x <ac:inline-comment-marker ac:ref="r1">text</ac:inline-comment-marker> &nbsp; y</p>`,
	"<P LOCAL-ID=\"u\">Upper</P><BR/>",
	"<p>  lead\n  trail  </p>\n\n\n<p>b</p>",
	"text only",
	"",
}

func TestStripAdversarial(t *testing.T) {
	for _, s := range stripCases {
		checkStrip(t, s)
	}
}

func TestStripExactOutput(t *testing.T) {
	cases := []struct{ in, want string }{
		{`<p local-id="a" class="x">t</p>`, `<p class="x">t</p>`},
		{`<p title=' local-id="x"' local-id='y'>t</p>`, `<p title=' local-id="x"'>t</p>`},
		{`<td data-ac:local-id="z" ac:local-id="a">`, `<td data-ac:local-id="z">`},
		{`<ac:layout-cell ac:local-id="a"/>`, `<ac:layout-cell ac:local-id="a"/>`},
		{`<ac:structured-macro ac:name="toc" ac:schema-version="1" ac:macro-id="m"/>`, `<ac:structured-macro ac:name="toc" ac:macro-id="m"/>`},
		{`<ac:structured-macro ac:schema-version="2"/>`, `<ac:structured-macro ac:schema-version="2"/>`},
		{`<![CDATA[<p local-id="x">]]>`, `<![CDATA[<p local-id="x">]]>`},
		{`<p local-id="a">&amp;</p>`, `<p>&amp;</p>`},
	}
	for _, c := range cases {
		if got := Strip(c.in); got != c.want {
			t.Errorf("Strip(%s) = %s, want %s", c.in, got, c.want)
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
