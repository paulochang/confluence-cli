package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ctGoldenFull is ctGolden with fake options.
func ctGoldenFull(t *testing.T, name string, opts ctOpts, args ...string) ctResult {
	t.Helper()
	r := ctRunFull(t, opts, ctGoodToken, args...)
	got := "$ " + ctCLIName + " " + strings.Join(args, " ") + "\n# exit " + itoa(r.Code) + "\n# stdout\n" + r.Stdout + "# stderr\n" + r.Stderr
	file := filepath.Join(ctRoot, ctGoldenDir, name+".txt")
	if *ctUpdateGolden {
		if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return r
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("%s: no golden file (run: go test -run Golden -update-golden): %v", name, err)
	}
	if got != string(want) {
		t.Errorf("%s: output changed (an interface change: update the skill and the changelog, then -update-golden)\n--- want\n%s--- got\n%s", name, want, got)
	}
	return r
}

func TestListCommandGoldens(t *testing.T) {
	// page children
	ctGolden(t, "page_children_json", "page", "children", "100011", "--json")
	ctGolden(t, "page_children_more", "page", "children", "100011", "--limit", "1")
	ctGolden(t, "page_children_depth2", "page", "children", "100001", "--depth", "2")
	ctGolden(t, "page_children_depth2_json", "page", "children", "100001", "--depth", "2", "--json")
	ctGolden(t, "page_children_empty", "page", "children", "100005")
	ctGolden(t, "page_children_empty_json", "page", "children", "100005", "--json")
	// page ancestors
	ctGolden(t, "page_ancestors_json", "page", "ancestors", "100003", "--json")
	ctGolden(t, "page_ancestors_empty", "page", "ancestors", "100011")
	ctGoldenFull(t, "page_ancestors_titles_fail", ctOpts{titlesFail: true}, "page", "ancestors", "100003")
	ctGoldenFull(t, "page_ancestors_titles_fail_json", ctOpts{titlesFail: true}, "page", "ancestors", "100003", "--json")
	// comment list
	ctGolden(t, "comment_list_json", "comment", "list", "100031", "--json")
	ctGolden(t, "comment_list_inline", "comment", "list", "100031", "--inline")
	ctGolden(t, "comment_list_inline_json", "comment", "list", "100031", "--inline", "--json")
	ctGolden(t, "comment_list_more", "comment", "list", "100031", "--limit", "1")
	ctGolden(t, "comment_list_real", "comment", "list", "100003")
	ctGolden(t, "comment_list_empty", "comment", "list", "100003", "--inline")
	ctGolden(t, "comment_list_empty_json", "comment", "list", "100003", "--inline", "--json")
	ctGoldenFull(t, "comment_list_users_fail", ctOpts{usersBulkFails: true}, "comment", "list", "100031")
	// attachment list
	ctGolden(t, "attachment_list_json", "attachment", "list", "100005", "--json")
	ctGolden(t, "attachment_list_more", "attachment", "list", "100005", "--limit", "1")
	ctGolden(t, "attachment_list_empty", "attachment", "list", "100003")
	ctGolden(t, "attachment_list_empty_json", "attachment", "list", "100003", "--json")
	// label list
	ctGolden(t, "label_list_json", "label", "list", "100031", "--json")
	ctGolden(t, "label_list_more", "label", "list", "100031", "--limit", "1")
	ctGolden(t, "label_list_empty", "label", "list", "100003")
	ctGolden(t, "label_list_empty_json", "label", "list", "100003", "--json")
}

func reqs() string { return strings.Join(ctLastRequests, "|") }

func TestChildrenPicksTheEndpointByDepth(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"100001"}, "GET /wiki/api/v2/pages/100001/direct-children"},
		{[]string{"100001", "--depth", "1"}, "GET /wiki/api/v2/pages/100001/direct-children"},
		{[]string{"100001", "--depth", "2"}, "GET /wiki/api/v2/pages/100001/descendants?depth=2"},
		{[]string{"100001", "--depth", "10", "--limit", "5"}, "GET /wiki/api/v2/pages/100001/descendants?depth=10&limit=5"},
		{[]string{"100001", "--limit", "0"}, "GET /wiki/api/v2/pages/100001/direct-children?limit=250"},
	} {
		r := ctRunCLI(t, append([]string{"page", "children"}, c.args...)...)
		if r.Code != 0 || reqs() != c.want || r.Writes != 0 {
			t.Errorf("%v: exit %d, requests %q, want %q", c.args, r.Code, reqs(), c.want)
		}
	}
}

func TestChildrenFillsDepthAndParentForDirectChildren(t *testing.T) {
	r := ctRunCLI(t, "page", "children", "100011", "--json")
	var recs []map[string]any
	if err := json.Unmarshal([]byte(r.Stdout), &recs); err != nil || len(recs) != 3 {
		t.Fatalf("%q: %v", r.Stdout, err)
	}
	for _, rec := range recs {
		if rec["depth"] != float64(1) || rec["parentId"] != "100011" {
			t.Errorf("direct child without depth 1 / parent 100011: %v", rec)
		}
	}
	if recs[2]["type"] != "folder" || recs[2]["position"] != float64(5) {
		t.Errorf("the made-up folder row: %v", recs[2])
	}
	// descendants keep the server's own depth and parent
	r = ctRunCLI(t, "page", "children", "100001", "--depth", "2")
	if !strings.Contains(r.Stdout, "100016\tpage\tExample Page 11\t2\t100003\n") {
		t.Errorf("depth 2 row: %q", r.Stdout)
	}
}

func TestAncestorsTitleLookupIsOneRequest(t *testing.T) {
	r := ctRunCLI(t, "page", "ancestors", "100003")
	want := "GET /wiki/api/v2/pages/100003/ancestors|GET /wiki/api/v2/pages?id=100011%2C100017%2C100001&limit=3"
	if r.Code != 0 || reqs() != want {
		t.Errorf("exit %d, requests %q", r.Code, reqs())
	}
	// the fake answers in reverse order: titles must follow the ids
	wantOut := "id\ttype\ttitle\n100011\tpage\tExample Home\n100017\tpage\tExample Section\n100001\tpage\tExample Tree Page\n"
	if r.Stdout != wantOut {
		t.Errorf("stdout %q", r.Stdout)
	}
	// a root page has no ancestors: no title request at all
	r = ctRunCLI(t, "page", "ancestors", "100011")
	if reqs() != "GET /wiki/api/v2/pages/100011/ancestors" || r.Stderr != "no results\n" || r.Stdout != "" {
		t.Errorf("empty chain: requests %q, stderr %q", reqs(), r.Stderr)
	}
}

// The GET /pages?id=... title lookup comes from the v2 spec and was NOT
// verified by the probe (UNVERIFIED). Whatever it really does, a failure must
// not lose the chain.
func TestAncestorsTitleLookupFailureKeepsIdAndType(t *testing.T) {
	r := ctRunFull(t, ctOpts{titlesFail: true}, ctGoodToken, "page", "ancestors", "100003")
	if r.Code != 0 || r.Stdout != "id\ttype\ttitle\n100011\tpage\t\n100017\tpage\t\n100001\tpage\t\n" {
		t.Errorf("exit %d, stdout %q", r.Code, r.Stdout)
	}
	if n := strings.Count(r.Stderr, "\n"); n != 1 || !strings.HasPrefix(r.Stderr, "warning: ancestor titles not available (") {
		t.Errorf("want exactly one warning line, got %q", r.Stderr)
	}
}

func TestCommentAuthorsAreOneDeduplicatedUsersBulk(t *testing.T) {
	r := ctRunCLI(t, "comment", "list", "100031")
	want := "GET /wiki/api/v2/pages/100031/footer-comments?body-format=storage|POST /wiki/api/v2/users-bulk"
	if r.Code != 0 || reqs() != want {
		t.Fatalf("exit %d, requests %q", r.Code, reqs())
	}
	wantBody := `POST /wiki/api/v2/users-bulk {"accountIds":["557058:00000000-0000-0000-0000-000000000001","` + ctUnknownAuthor + `"]}`
	if len(ctLastBodies) != 1 || ctLastBodies[0] != wantBody {
		t.Errorf("bodies %q, want [%s]", ctLastBodies, wantBody)
	}
	if r.Writes != 0 {
		t.Errorf("users-bulk counted as %d writes", r.Writes)
	}
	// the known author gets a name, the id the server dropped stays an id
	if !strings.Contains(r.Stdout, "100018\tExample User 1\t2019-03-21\t\t@user:") ||
		!strings.Contains(r.Stdout, "100032\t"+ctUnknownAuthor+"\t2026-12-01\t100018\t") ||
		!strings.Contains(r.Stdout, "100033\tExample User 1\t") {
		t.Errorf("stdout %q", r.Stdout)
	}
	if r.Stderr != "" {
		t.Errorf("a dropped id is silent, got stderr %q", r.Stderr)
	}
}

func TestCommentListWithoutAnyAuthorAsksNoOne(t *testing.T) {
	ctRunCLI(t, "comment", "list", "100003", "--inline")
	if reqs() != "GET /wiki/api/v2/pages/100003/inline-comments?body-format=storage" {
		t.Errorf("requests %q", reqs())
	}
}

func TestCommentUsersBulkFailureFallsBackWithOneWarning(t *testing.T) {
	r := ctRunFull(t, ctOpts{usersBulkFails: true}, ctGoodToken, "comment", "list", "100031")
	if r.Code != 0 || strings.Count(r.Stderr, "warning:") != 1 || strings.Count(r.Stderr, "\n") != 1 {
		t.Errorf("exit %d, stderr %q", r.Code, r.Stderr)
	}
	if strings.Contains(r.Stdout, "Example User") || !strings.Contains(r.Stdout, "100018\t557058:00000000-0000-0000-0000-000000000001\t") {
		t.Errorf("stdout %q", r.Stdout)
	}
	if got := strings.Count(strings.Join(ctLastRequests, "|"), "users-bulk"); got != 1 {
		t.Errorf("%d users-bulk requests, want 1 (no retry)", got)
	}
}

func TestCommentBodyIsOneLineEscapedOnce(t *testing.T) {
	r := ctRunCLI(t, "comment", "list", "100031")
	// two paragraphs: markdown has a blank line between them, so \n\n in the table, never \\n
	if !strings.Contains(r.Stdout, `Agreed.\n\nSecond paragraph with a \\ backslash.`) {
		t.Errorf("stdout %q", r.Stdout)
	}
	if strings.Contains(r.Stdout, `\\n`) {
		t.Errorf("newline escaped twice: %q", r.Stdout)
	}
	if got := strings.Count(r.Stdout, "\n"); got != 4 { // header and three records
		t.Errorf("%d lines, want 4: %q", got, r.Stdout)
	}
	// --json keeps real newlines and the markdown as is
	r = ctRunCLI(t, "comment", "list", "100031", "--json")
	var recs []struct {
		ID, Body, ParentID string
		Author, AuthorID   string
		Resolved           *bool
	}
	if err := json.Unmarshal([]byte(r.Stdout), &recs); err != nil {
		t.Fatal(err)
	}
	if recs[1].Body != "Agreed.\n\nSecond paragraph with a \\ backslash." || recs[1].ParentID != "100018" || recs[1].Resolved != nil {
		t.Errorf("reply record %+v", recs[1])
	}
}

func TestCommentInlineEndpointAndResolved(t *testing.T) {
	r := ctRunCLI(t, "comment", "list", "100031", "--inline")
	if !strings.HasPrefix(reqs(), "GET /wiki/api/v2/pages/100031/inline-comments?body-format=storage|POST") {
		t.Errorf("requests %q", reqs())
	}
	if !strings.HasPrefix(r.Stdout, "id\tauthor\tcreated\tresolved\tbody\n") ||
		!strings.Contains(r.Stdout, "100034\tExample User 1\t2026-12-03\ttrue\tFix this.\n") ||
		!strings.Contains(r.Stdout, "\tfalse\tStill open.\n") {
		t.Errorf("stdout %q", r.Stdout)
	}
}

func TestListCommandsAcceptEveryPageForm(t *testing.T) {
	// the exact requests of each command for page 100003 (ancestors add the
	// title lookup, comment list the users-bulk read)
	cmds := map[string]string{
		"page children":   "GET /wiki/api/v2/pages/100003/direct-children",
		"page ancestors":  "GET /wiki/api/v2/pages/100003/ancestors|GET /wiki/api/v2/pages?id=100011%2C100017%2C100001&limit=3",
		"comment list":    "GET /wiki/api/v2/pages/100003/footer-comments?body-format=storage|POST /wiki/api/v2/users-bulk",
		"attachment list": "GET /wiki/api/v2/pages/100003/attachments",
		"label list":      "GET /wiki/api/v2/pages/100003/labels",
	}
	lookup := "GET /wiki/api/v2/spaces?keys=EX|GET /wiki/api/v2/pages?space-id=100002&status=current&title=Example+Page+1|"
	for cmd, want := range cmds {
		for _, form := range []struct{ arg, prefix string }{
			{"100003", ""},
			{"{SITE}/wiki/spaces/EX/pages/100003/Example+Page+1", ""},
			{"{SITE}/wiki/pages/viewpage.action?pageId=100003", ""},
			{"EX:Example Page 1", lookup},
			{"{SITE}/wiki/display/EX/Example+Page+1", lookup},
		} {
			r := ctRunCLI(t, append(strings.Fields(cmd), form.arg)...)
			if r.Code != 0 || reqs() != form.prefix+want || r.Writes != 0 {
				t.Errorf("%s %s: exit %d, stderr %q, requests %q, want %q", cmd, form.arg, r.Code, r.Stderr, reqs(), form.prefix+want)
			}
		}
	}
}

func TestListCommandsUsageErrorsSendNothing(t *testing.T) {
	for _, args := range [][]string{
		{"page", "children", "100003", "--depth", "0"},
		{"page", "children", "100003", "--depth", "11"},
		{"page", "children", "100003", "--depth", "-1"},
		{"page", "children", "100003", "--limit", "-1"},
		{"page", "children", "100003", "100005"},
		{"page", "children", "Example Page 1"},
		{"page", "ancestors", "100003", "100005"},
		{"page", "ancestors", "100003", "--limit", "5"},
		{"page", "ancestors", "https://other.example.net/wiki/spaces/EX/pages/100003"},
		{"comment", "list", "100003", "--limit", "-1"},
		{"comment", "list", "100003", "100005"},
		{"attachment", "list", "100003", "--limit", "-1"},
		{"attachment", "list", "{SITE}/wiki/x/AbCd"},
		{"label", "list", "100003", "--limit", "-1"},
		{"label", "list"},
	} {
		r := ctRunCLI(t, args...)
		if r.Code != 2 || r.Work != 0 || r.Stdout != "" || !strings.HasPrefix(r.Stderr, "error: ") {
			t.Errorf("%v: exit %d, %d requests, stdout %q, stderr %q", args, r.Code, r.Work, r.Stdout, r.Stderr)
		}
	}
}

func TestListCommandsNotFound(t *testing.T) {
	for _, cmd := range []string{"page children", "page ancestors", "comment list", "attachment list", "label list"} {
		r := ctRunCLI(t, append(strings.Fields(cmd), "100999")...)
		if r.Code != 1 || r.Stdout != "" || r.Stderr != "error: page 100999 not found or not visible to this account\n" {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", cmd, r.Code, r.Stdout, r.Stderr)
		}
	}
	r := ctRunCLI(t, "label", "list", "EX:No Such Page")
	if r.Code != 1 || !strings.HasPrefix(r.Stderr, "error: EX:No Such Page: no page titled") {
		t.Errorf("unknown title: exit %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestAttachmentColumnsAndJSON(t *testing.T) {
	r := ctRunCLI(t, "attachment", "list", "100005")
	want := "id\ttitle\tsize\tmediaType\tupdated\natt100019\texample-1.png\t57487\timage/png\t2018-07-12\natt100020\texample-2.png\t164064\timage/png\t2018-07-12\n"
	if r.Stdout != want || r.Stderr != "" {
		t.Errorf("stdout %q stderr %q", r.Stdout, r.Stderr)
	}
	// the fixture has a next link: the default limit is the API's page size (50), so no limit is sent and the cursor is followed
	if got := reqs(); !strings.HasPrefix(got, "GET /wiki/api/v2/pages/100005/attachments|GET /wiki/api/v2/pages/100005/attachments?cursor=") && got != "GET /wiki/api/v2/pages/100005/attachments" {
		t.Errorf("requests %q", got)
	}
	r = ctRunCLI(t, "attachment", "list", "100005", "--json")
	var recs []map[string]any
	json.Unmarshal([]byte(r.Stdout), &recs)
	if recs[0]["size"] != float64(57487) || recs[0]["version"] != float64(1) || recs[0]["created"] != "2018-07-12T07:47:37Z" || recs[0]["pageId"] != "100005" {
		t.Errorf("record %v", recs[0])
	}
}

func TestCommentHardBreakReadsAsASpace(t *testing.T) {
	got := tsvField(hardBreaksToSpaces("one\\\ntwo\n\nthree"))
	if got != "one two\\n\\nthree" {
		t.Errorf("got %q", got)
	}
}
