package main

import (
	"os"
	"strings"
	"testing"
)

// the fake answers for the page asked for: the URL carries its id and the comment id
const commentURL = "https://example.atlassian.net/wiki/spaces/EX/pages/100061/Example+Page+40?focusedCommentId=100073"

const t31 = `"Example Page 31"`

func TestCommentAddDryRunSendsNoWrite(t *testing.T) {
	r := ctRunCLI(t, "comment", "add", "100061", "--body", "A **bold** remark")
	want := "would add comment (37 bytes storage) to page 100061 " + t31 + "\n"
	if r.Code != 0 || r.Writes != 0 || r.Stdout != want || r.Stderr != "dry run: add --apply to write\n" {
		t.Fatalf("%+v", r)
	}
	r = ctRunCLI(t, "comment", "add", "100061", "--body", "x", "-n", "--json")
	if r.Code != 0 || r.Writes != 0 || r.Stdout != `{"bytes":8,"dryRun":true,"id":"100061","title":"Example Page 31","type":"page"}`+"\n" {
		t.Errorf("%+v", r)
	}
}

func TestCommentAddApplySendsOneExactPost(t *testing.T) {
	r := ctRunCLI(t, "comment", "add", "100061", "--body", "A **bold** a & b", "--apply")
	if r.Code != 0 || r.Writes != 1 || r.Stdout != "added comment 100073 to page 100061 "+t31+" "+commentURL+"\n" || r.Stderr != "" {
		t.Fatalf("%+v", r)
	}
	if !hasReq("POST /wiki/api/v2/footer-comments") {
		t.Errorf("requests: %s", lastReqs())
	}
	want := `POST /wiki/api/v2/footer-comments {"pageId":"100061","body":{"representation":"storage","value":"<p>A <strong>bold</strong> a &amp; b</p>"}}`
	if b := lastBody(t); b != want {
		t.Errorf("body %q, want %q", b, want)
	}
	r = ctRunCLI(t, "comment", "add", "100061", "--body", "x", "--apply", "--json")
	if r.Stdout != `{"bytes":8,"commentId":"100073","id":"100061","title":"Example Page 31","type":"page","url":"`+commentURL+`"}`+"\n" {
		t.Errorf("json: %q", r.Stdout)
	}
	// a live doc needs no special handling
	r = ctRunCLI(t, "comment", "add", "100033", "--body", "x", "--apply")
	if r.Code != 0 || r.Writes != 1 || !strings.HasPrefix(r.Stdout, "added comment 100073 to live 100033 ") {
		t.Errorf("%+v", r)
	}
}

func TestCommentAddFormats(t *testing.T) {
	r := ctRunCLI(t, "comment", "add", "100061", "--body", "<p>raw <b>x</b></p>", "--format", "raw", "--apply")
	if r.Code != 0 || !strings.HasSuffix(lastBody(t), `"value":"<p>raw <b>x</b></p>"}}`) {
		t.Errorf("%+v\n%s", r, lastBody(t))
	}
	// from a file and from stdin
	f := t.TempDir() + "/c.md"
	os.WriteFile(f, []byte("from a file\n"), 0o600)
	r = ctRunCLI(t, "comment", "add", "100061", "--file", f, "--apply")
	if r.Code != 0 || !strings.HasSuffix(lastBody(t), `"value":"<p>from a file</p>"}}`) {
		t.Errorf("%+v\n%s", r, lastBody(t))
	}
	in, err := os.CreateTemp(t.TempDir(), "stdin")
	if err != nil {
		t.Fatal(err)
	}
	in.WriteString("stdin text\n")
	in.Seek(0, 0)
	old := os.Stdin
	os.Stdin = in
	defer func() { os.Stdin = old }()
	r = ctRunCLI(t, "comment", "add", "100061", "--file", "-", "--apply")
	if r.Code != 0 || !strings.HasSuffix(lastBody(t), `"value":"<p>stdin text</p>"}}`) {
		t.Errorf("%+v\n%s", r, lastBody(t))
	}
}

func TestCommentAddUsageErrorsSendNothing(t *testing.T) {
	for _, args := range [][]string{
		{"100061"}, // neither --body nor --file
		{"100061", "--body", "a", "--file", "testdata/page-body.md"},
		{"100061", "--body", ""},
		{"100061", "--body", "  \n\t "},
		{"100061", "--body", "<p>x</p>"},                       // markdown does not take raw HTML
		{"100061", "--body", "<p>unclosed", "--format", "raw"}, // malformed storage
		{"100061", "--body", "plain text", "--format", "raw"},
		{"100061", "--body", "x", "--format", "storage"},
		{"100061", "--file", "testdata/no-such-file.md"},
		{"100061", "--body", "x", "-n", "--apply"},
		{"https://other.example.com/wiki/spaces/EX/pages/100061", "--body", "x"},
		{"Bare Title", "--body", "x"},
	} {
		r := ctRunCLI(t, append([]string{"comment", "add"}, args...)...)
		if r.Code != 2 || r.Work != 0 || r.Stdout != "" || !strings.HasPrefix(r.Stderr, "error: ") || !strings.Contains(r.Stderr, "cfl comment add -h") {
			t.Errorf("%v: %+v", args, r)
		}
	}
}

func TestCommentAddRefusalsSendNoWrite(t *testing.T) {
	for _, c := range []struct{ id, want string }{
		{"100032", "error: page 100032 is in the trash: nothing was added\n"},
		{"100099", "error: page 100099 not found or not visible to this account\n"},
	} {
		for _, extra := range [][]string{nil, {"--apply"}} {
			r := ctRunCLI(t, append([]string{"comment", "add", c.id, "--body", "x"}, extra...)...)
			if r.Code != 1 || r.Writes != 0 || r.Stdout != "" || r.Stderr != c.want {
				t.Errorf("%s %v: %+v", c.id, extra, r)
			}
		}
	}
	r := ctRunFull(t, ctOpts{pageStatus: "archived"}, ctGoodToken, "comment", "add", "100003", "--body", "x", "--apply")
	if r.Code != 1 || r.Writes != 0 || r.Stderr != "error: page 100003 is archived; only current pages can be changed: nothing was added\n" {
		t.Errorf("%+v", r)
	}
}

func TestCommentAddServerErrorsAreOneLine(t *testing.T) {
	for _, c := range []struct{ commentErr, want string }{
		{"trashed", "error: comment refused: page 100061 does not exist or is in the trash\n"},
		{"missing", "error: comment refused: page 100061 does not exist or is in the trash\n"},
		{"malformed", "error: comment refused: Error parsing xhtml: Unexpected close tag </xml>; expected </p>. at [row,col {unknown-source}]: [1,376]\n"},
		{"empty", "error: comment refused: Could not create content with type comment\n"},
	} {
		r := ctRunFull(t, ctOpts{commentErr: c.commentErr}, ctGoodToken, "comment", "add", "100061", "--body", "x", "--apply")
		if r.Code != 1 || r.Writes != 1 || r.Stdout != "" || r.Stderr != c.want {
			t.Errorf("%s: %+v", c.commentErr, r)
		}
	}
}
