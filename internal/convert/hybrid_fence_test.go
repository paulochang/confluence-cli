package convert

import (
	"strings"
	"testing"
)

// fenceDoc is a realistic page: a layout, a macro with a rich body, a
// paragraph with an inline comment marker, a code macro and plain markdown,
// so that islands and open/close fragments are all followed by more content.
const fenceDoc = `<h1>Title</h1>` +
	`<ac:layout><ac:layout-section ac:type="two_equal" ac:local-id="s1">` +
	`<ac:layout-cell ac:local-id="c1"><p>left</p><ac:structured-macro ac:name="info" ac:macro-id="m1"><ac:parameter ac:name="title">T</ac:parameter><ac:rich-text-body><p>in the box</p></ac:rich-text-body></ac:structured-macro></ac:layout-cell>` +
	`<ac:layout-cell ac:local-id="c2"><p>right</p></ac:layout-cell></ac:layout-section></ac:layout>` +
	`<p>See <ac:inline-comment-marker ac:ref="r1">marked</ac:inline-comment-marker> text.</p>` +
	`<p>plain paragraph</p>` +
	`<ac:structured-macro ac:name="toc" ac:macro-id="m2" />` +
	`<p>after</p>` +
	`<ac:structured-macro ac:name="code"><ac:plain-text-body><![CDATA[a ]]]]><![CDATA[> b ` + "```" + `]]></ac:plain-text-body></ac:structured-macro>` +
	`<p>last</p>`

// TestHybridDeletedFenceLine deletes each fence line in turn. The result must
// be an error with a line number or storage equal to the original; it must
// never be a silently merged page.
func TestHybridDeletedFenceLine(t *testing.T) {
	for _, src := range []string{fenceDoc, fixtureBody(t, "page-storage-3"), fixtureBody(t, "page-storage-2")} {
		h := ToHybrid(src)
		lines := strings.Split(h, "\n")
		fences := 0
		for i, l := range lines {
			if k, _, ok := fenceOpen(l); !ok || k < 3 {
				continue
			}
			fences++
			edited := strings.Join(append(append([]string{}, lines[:i]...), lines[i+1:]...), "\n")
			back, err := FromHybrid(edited)
			if err != nil {
				var me *MarkdownError
				var se *StorageError
				if !asMarkdownErr(err, &me) && !asStorageErr(err, &se) {
					t.Errorf("deleting line %d (%q): error %v is not line-numbered", i+1, l, err)
				}
				continue
			}
			if !Equal(back, src) {
				t.Errorf("deleting line %d (%q) silently changed the page:\n%s\n---\n%s", i+1, l, edited, back)
			}
		}
		if fences == 0 {
			t.Errorf("no fence lines in hybrid:\n%s", h)
		}
	}
}

func asMarkdownErr(err error, t **MarkdownError) bool {
	e, ok := err.(*MarkdownError)
	if ok {
		*t = e
	}
	return ok && e.Line > 0
}

func asStorageErr(err error, t **StorageError) bool {
	e, ok := err.(*StorageError)
	if ok {
		*t = e
	}
	return ok
}

func TestHybridFenceInsideIslandRefused(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"missing closer before paragraph",
			"```storage\n<ac:structured-macro ac:name=\"toc\" />\n\nA paragraph.\n\n```storage\n<hr />\n```\n",
			"line 6: fence line inside a storage island"},
		{"missing closer before bare fence code",
			"```storage\n<hr />\n\ntext\n\n```js\nx\n```\n",
			"line 6: fence line inside a storage island"},
		{"text outside tags in fragment",
			"```storage open\n<ac:layout>\n```\n\n```storage close\n</ac:layout>\nstray text\n```\n",
			"line 7: text outside tags"},
		{"fence line inside code block",
			"```js\nx\n\n```storage\n<hr />\n```\n",
			"line 4: fence line inside a code block"},
	}
	for _, c := range cases {
		_, err := FromHybrid(c.in)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
		}
	}
	// a longer fence may hold shorter fence-looking text in CDATA
	ok := "````storage\n<ac:structured-macro ac:name=\"code\"><ac:plain-text-body><![CDATA[\n```storage\n```\n]]></ac:plain-text-body></ac:structured-macro>\n````\n"
	if _, err := FromHybrid(ok); err != nil {
		t.Errorf("CDATA with fences: %v", err)
	}
}
