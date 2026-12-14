package main

import (
	"strings"
	"testing"
)

const (
	movedURL = "https://example.atlassian.net/wiki/spaces/EX/pages/100065/Example+Page+35"
	t35      = `"Example Page 35"`
)

func TestPageMoveDryRunSendsNoWrite(t *testing.T) {
	r := ctRunCLI(t, "page", "move", "100065", "--after", "100061")
	if r.Code != 0 || r.Writes != 0 || r.Stdout != "would move page 100065 "+t35+" after 100061 (under 100060)\n" || r.Stderr != "dry run: add --apply to write\n" {
		t.Fatalf("%+v", r)
	}
	r = ctRunCLI(t, "page", "move", "100065", "--before", "100061", "-n")
	if r.Code != 0 || r.Writes != 0 || !strings.HasPrefix(r.Stdout, "would move page 100065 "+t35+" before 100061") {
		t.Errorf("%+v", r)
	}
	r = ctRunCLI(t, "page", "move", "100061", "--parent", "100030", "--json")
	want := `{"dryRun":true,"id":"100061","parentId":"100030","placement":"under","target":"100030","title":"Example Page 31","type":"page","version":1}` + "\n"
	if r.Code != 0 || r.Writes != 0 || r.Stdout != want {
		t.Errorf("%+v", r)
	}
}

func TestPageMoveApplySendsOneExactWrite(t *testing.T) {
	for _, c := range []struct{ flag, verb, line string }{
		{"--after", "after", "moved page 100065 " + t35 + " after 100061 (under 100060) " + movedURL + "\n"},
		{"--before", "before", "moved page 100065 " + t35 + " before 100061 (under 100060) " + movedURL + "\n"},
	} {
		r := ctRunCLI(t, "page", "move", "100065", c.flag, "100061", "--apply")
		if r.Code != 0 || r.Writes != 1 || r.Stdout != c.line || r.Stderr != "" {
			t.Fatalf("%+v", r)
		}
		if !hasReq("PUT /wiki/rest/api/content/100065/move/" + c.verb + "/100061") {
			t.Errorf("requests: %s", lastReqs())
		}
		if len(ctLastBodies) != 0 {
			t.Errorf("a move sends no body, got %v", ctLastBodies)
		}
	}
	r := ctRunCLI(t, "page", "move", "100065", "--after", "100061", "--apply", "--json")
	want := `{"id":"100065","parentId":"100060","placement":"after","target":"100061","title":"Example Page 35","type":"page","url":"` + movedURL + `","version":1}` + "\n"
	if r.Stdout != want {
		t.Errorf("json: %q", r.Stdout)
	}
}

func TestPageMoveUnderAFolderOrAPage(t *testing.T) {
	r := ctRunCLI(t, "page", "move", "100061", "--parent", "{SITE}/wiki/spaces/EX/folder/100030", "--apply")
	if r.Code != 0 || r.Writes != 1 || !hasReq("PUT /wiki/rest/api/content/100061/move/append/100030") || hasReq("GET /wiki/api/v2/pages/100030") || !hasReq("GET /wiki/api/v2/folders/100030") {
		t.Fatalf("%+v\n%s", r, lastReqs())
	}
	if !strings.HasPrefix(r.Stdout, `moved page 100061 "Example Page 31" under 100030 `) {
		t.Errorf("%q", r.Stdout)
	}
	// an id is tried as a page first, then as a folder
	r = ctRunCLI(t, "page", "move", "100061", "--parent", "100030", "--apply")
	if r.Code != 0 || r.Writes != 1 || !hasReq("GET /wiki/api/v2/pages/100030") || !hasReq("GET /wiki/api/v2/folders/100030") {
		t.Errorf("%+v\n%s", r, lastReqs())
	}
	// a live doc moves like a page
	r = ctRunCLI(t, "page", "move", "100033", "--parent", "100061", "--apply")
	if r.Code != 0 || r.Writes != 1 || !strings.HasPrefix(r.Stdout, "moved live 100033 ") || !hasReq("PUT /wiki/rest/api/content/100033/move/append/100061") {
		t.Errorf("%+v\n%s", r, lastReqs())
	}
}

func TestPageMoveToTheCurrentParentIsNothingToDo(t *testing.T) {
	for _, extra := range [][]string{nil, {"--apply"}} {
		r := ctRunCLI(t, append([]string{"page", "move", "100065", "--parent", "100030"}, extra...)...)
		if r.Code != 0 || r.Writes != 0 || r.Stdout != "" || r.Stderr != "nothing to do: page 100065 is already under 100030\n" {
			t.Errorf("%v: %+v", extra, r)
		}
	}
	r := ctRunCLI(t, "page", "move", "100065", "--parent", "100030", "--json")
	if r.Stdout != `{"id":"100065","nothingToDo":true,"reason":"page 100065 is already under 100030"}`+"\n" {
		t.Errorf("json: %q", r.Stdout)
	}
	// before and after are never nothing to do
	r = ctRunCLI(t, "page", "move", "100061", "--after", "100065", "--apply")
	if r.Code != 0 || r.Writes != 1 {
		t.Errorf("%+v", r)
	}
}

func TestPageMoveUsageErrorsSendNothing(t *testing.T) {
	for _, args := range [][]string{
		{"100065"},
		{"100065", "--parent", "100030", "--after", "100061"},
		{"100065", "--before", "100061", "--after", "100061"},
		{"100065", "--parent", "100061", "-n", "--apply"},
		{"100065", "--parent", "100065"},
		{"100065", "--after", "100065"},
		{"100065", "--parent", "https://other.example.com/wiki/spaces/EX/pages/100061"},
		{"https://other.example.com/wiki/spaces/EX/pages/100065", "--parent", "100061"},
		{"100065", "--after", "{SITE}/wiki/spaces/EX/folder/100030"},
		{"Bare Title", "--parent", "100061"},
	} {
		r := ctRunCLI(t, append([]string{"page", "move"}, args...)...)
		if r.Code != 2 || r.Work != 0 || r.Stdout != "" || !strings.HasPrefix(r.Stderr, "error: ") || !strings.Contains(r.Stderr, "cfl page move -h") {
			t.Errorf("%v: %+v", args, r)
		}
	}
}

func TestPageMoveRefusalsSendNoWrite(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"100032", "--parent", "100030"}, "error: page 100032 is in the trash: nothing was moved\n"},
		{[]string{"100065", "--after", "100032"}, "error: target 100032 is in the trash; only a current page can be a target\n"},
		{[]string{"100065", "--parent", "100032"}, "error: parent 100032 is in the trash\n"},
		{[]string{"100065", "--before", "100030"}, "error: target 100030 is a folder: --before and --after take a page\n"},
		{[]string{"100065", "--after", "100099"}, "error: page 100099 not found or not visible to this account\n"},
		{[]string{"100099", "--parent", "100061"}, "error: page 100099 not found or not visible to this account\n"},
		{[]string{"EX:Example Page 1", "--after", "100003"}, "error: page 100003 cannot be moved relative to itself\n"},
		{[]string{"100003", "--parent", "100030"}, "error: page 100003 is in another space than the target 100030: cfl moves pages within one space only\n"},
	} {
		for _, extra := range [][]string{nil, {"--apply"}} {
			r := ctRunCLI(t, append(append([]string{"page", "move"}, c.args...), extra...)...)
			if r.Code != 1 || r.Writes != 0 || r.Stdout != "" || r.Stderr != c.want {
				t.Errorf("%v %v: %+v", c.args, extra, r)
			}
		}
	}
	r := ctRunFull(t, ctOpts{pageStatus: "archived"}, ctGoodToken, "page", "move", "100003", "--parent", "100061", "--apply")
	if r.Code != 1 || r.Writes != 0 || r.Stderr != "error: page 100003 is archived; only current pages can be moved\n" {
		t.Errorf("%+v", r)
	}
}

func TestPageMoveV1ErrorsAreOneLine(t *testing.T) {
	for _, c := range []struct{ moveErr, want string }{
		{"loop", "error: move refused: creates a parent-child loop (the target's parent is the page or below it)\n"},
		{"self", "error: move refused: the page and the target are the same page\n"},
		{"source", "error: move refused: page 100065 does not exist or is in the trash\n"},
		{"target", "error: move refused: target 100061 does not exist or is in the trash\n"},
		{"targettrashed", "error: move refused: target 100061 does not exist or is in the trash\n"},
	} {
		r := ctRunFull(t, ctOpts{moveErr: c.moveErr}, ctGoodToken, "page", "move", "100065", "--after", "100061", "--apply")
		if r.Code != 1 || r.Writes != 1 || r.Stdout != "" || r.Stderr != c.want {
			t.Errorf("%s: %+v", c.moveErr, r)
		}
	}
}

func TestPageMoveLoopIsRefusedBeforeAnyWrite(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		// 100003 is an ancestor of 100005 (synthetic chain in the fake)
		{[]string{"100003", "--parent", "100005"}, "error: move refused: creates a parent-child loop (the target is the page or below it)\n"},
		// 100005 and 100004 hang below 100003, so the new parent 100004 is below it too
		{[]string{"100003", "--after", "100005"}, "error: move refused: creates a parent-child loop (the target's parent is the page or below it)\n"},
		{[]string{"100003", "--before", "100005"}, "error: move refused: creates a parent-child loop (the target's parent is the page or below it)\n"},
	} {
		for _, extra := range [][]string{nil, {"--apply"}} {
			r := ctRunCLI(t, append(append([]string{"page", "move"}, c.args...), extra...)...)
			if r.Code != 1 || r.Writes != 0 || r.Stdout != "" || r.Stderr != c.want {
				t.Errorf("%v %v: %+v", c.args, extra, r)
			}
		}
	}
	// a folder parent whose ancestors do not hold the page is fine
	if r := ctRunCLI(t, "page", "move", "100061", "--parent", "100030", "--apply"); r.Code != 0 || r.Writes != 1 || !hasReq("GET /wiki/api/v2/folders/100030/ancestors?limit=250") {
		t.Errorf("%+v\n%s", r, lastReqs())
	}
}
