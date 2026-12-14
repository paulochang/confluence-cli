package main

import (
	"strings"
	"testing"
)

const dryHint = "dry run: add --apply to write\n"

func TestLabelAddDryRunSendsNoWrite(t *testing.T) {
	// 100061 has example-label and second-label; the present one is skipped
	r := ctRunCLI(t, "label", "add", "100061", "new-a", "example-label", "new-b")
	if r.Code != 0 || r.Writes != 0 || r.Stdout != "would add labels new-a, new-b to page 100061 "+t31+"\n" ||
		r.Stderr != "note: already on the page, skipped: example-label\n"+dryHint {
		t.Fatalf("%+v", r)
	}
	if !hasReq("GET /wiki/api/v2/pages/100061") || !hasReq("GET /wiki/api/v2/pages/100061/labels?limit=250") {
		t.Errorf("requests: %s", lastReqs())
	}
	r = ctRunCLI(t, "label", "add", "100061", "new-a", "-n", "--json")
	want := `{"added":["new-a"],"dryRun":true,"id":"100061","title":"Example Page 31","type":"page","url":"` + movedURL31 + `"}` + "\n"
	if r.Code != 0 || r.Writes != 0 || r.Stdout != want {
		t.Errorf("%+v", r)
	}
}

const movedURL31 = "https://example.atlassian.net/wiki/spaces/EX/pages/100061/Example+Page+31"

func TestLabelAddApplySendsOneExactPost(t *testing.T) {
	r := ctRunCLI(t, "label", "add", "100061", "New-A", "example-label", "new-b", "NEW-a", "--apply")
	if r.Code != 0 || r.Writes != 1 || r.Stdout != "labeled page 100061 "+t31+": +new-a +new-b\n" ||
		r.Stderr != "note: already on the page, skipped: example-label\n" {
		t.Fatalf("%+v", r)
	}
	want := `POST /wiki/rest/api/content/100061/label [{"prefix":"global","name":"new-a"},{"prefix":"global","name":"new-b"}]`
	if b := lastBody(t); b != want {
		t.Errorf("body %q, want %q", b, want)
	}
	if !hasReq("POST /wiki/rest/api/content/100061/label") {
		t.Errorf("requests: %s", lastReqs())
	}
	r = ctRunCLI(t, "label", "add", "100061", "new-a", "--apply", "--json")
	if !strings.HasPrefix(r.Stdout, `{"added":["new-a"],"id":"100061"`) || strings.Contains(r.Stdout, "version") {
		t.Errorf("json: %q", r.Stdout)
	}
	// a non-ASCII name is kept
	r = ctRunCLI(t, "label", "add", "100033", "ÄÖ", "--apply")
	if r.Code != 0 || r.Stdout != "labeled live 100033 \"Example Page 21\": +äö\n" {
		t.Errorf("%+v", r)
	}
}

func TestLabelAddAlreadyPresentIsNothingToDo(t *testing.T) {
	for _, extra := range [][]string{nil, {"--apply"}} {
		r := ctRunCLI(t, append([]string{"label", "add", "100061", "Example-Label", "second-label", "second-label"}, extra...)...)
		want := "note: already on the page, skipped: example-label, second-label\nnothing to do: page 100061 already has label(s) example-label, second-label\n"
		if r.Code != 0 || r.Writes != 0 || r.Stdout != "" || r.Stderr != want {
			t.Errorf("%v: %+v", extra, r)
		}
	}
	r := ctRunCLI(t, "label", "add", "100061", "second-label", "--json")
	if r.Stdout != `{"id":"100061","nothingToDo":true,"reason":"page 100061 already has label(s) second-label"}`+"\n" {
		t.Errorf("json: %q", r.Stdout)
	}
	// a my: label of the same name does not count as present
	r = ctRunCLI(t, "label", "add", "100061", "mine-only", "--apply")
	if r.Code != 0 || r.Writes != 1 {
		t.Errorf("%+v", r)
	}
}

func TestLabelPresentIsCheckedAcrossPages(t *testing.T) {
	// page 100007 has 30 labels, more than one page of 25: lab30 is on page 2
	r := ctRunCLI(t, "label", "add", "100007", "lab30", "--apply")
	if r.Code != 0 || r.Writes != 0 || !strings.Contains(r.Stderr, "nothing to do: page 100007 already has label(s) lab30") {
		t.Errorf("%+v\n%s", r, lastReqs())
	}
	if !hasReq("GET /wiki/api/v2/pages/100007/labels?limit=250") {
		t.Errorf("requests: %s", lastReqs())
	}
}

func TestLabelRemoveSendsOneDeletePerPresentLabel(t *testing.T) {
	r := ctRunCLI(t, "label", "remove", "100061", "Example-Label", "nope", "second-label", "--apply")
	if r.Code != 0 || r.Writes != 2 || r.Stdout != "unlabeled page 100061 "+t31+": -example-label -second-label\n" ||
		r.Stderr != "note: not on the page, skipped: nope\n" {
		t.Fatalf("%+v", r)
	}
	for _, q := range []string{"DELETE /wiki/rest/api/content/100061/label?name=example-label", "DELETE /wiki/rest/api/content/100061/label?name=second-label"} {
		if !hasReq(q) {
			t.Errorf("missing %s in\n%s", q, lastReqs())
		}
	}
	if len(ctLastBodies) != 0 {
		t.Errorf("a delete sends no body: %v", ctLastBodies)
	}
}

func TestLabelRemovePercentEncodesTheName(t *testing.T) {
	// page 100005 starts with the label ä (ctSeedLabels)
	r := ctRunCLI(t, "label", "remove", "100005", "ä", "--apply")
	if r.Code != 0 || r.Writes != 1 || !hasReq("DELETE /wiki/rest/api/content/100005/label?name=%C3%A4") {
		t.Errorf("%+v\n%s", r, lastReqs())
	}
}

func TestLabelRemoveDryRunAndNothingToDo(t *testing.T) {
	r := ctRunCLI(t, "label", "remove", "100061", "example-label", "gone")
	if r.Code != 0 || r.Writes != 0 || r.Stdout != "would remove labels example-label from page 100061 "+t31+"\n" ||
		r.Stderr != "note: not on the page, skipped: gone\n"+dryHint {
		t.Fatalf("%+v", r)
	}
	for _, extra := range [][]string{nil, {"--apply"}} {
		r = ctRunCLI(t, append([]string{"label", "remove", "100061", "gone", "mine-only"}, extra...)...)
		want := "note: not on the page, skipped: gone, mine-only\nnothing to do: page 100061 has no label(s) gone, mine-only\n"
		if r.Code != 0 || r.Writes != 0 || r.Stdout != "" || r.Stderr != want {
			t.Errorf("%v: %+v", extra, r)
		}
	}
	r = ctRunCLI(t, "label", "remove", "100061", "gone", "--json")
	if r.Stdout != `{"id":"100061","nothingToDo":true,"reason":"page 100061 has no label(s) gone"}`+"\n" {
		t.Errorf("json: %q", r.Stdout)
	}
}

func TestLabelRemoveOneFailureGoesOn(t *testing.T) {
	r := ctRunFull(t, ctOpts{labelDeleteFails: "example-label"}, ctGoodToken, "label", "remove", "100061", "example-label", "second-label", "--apply")
	if r.Code != 1 || r.Writes != 2 || r.Stdout != "unlabeled page 100061 "+t31+": -second-label\n" ||
		!strings.HasPrefix(r.Stderr, "error: ") {
		t.Fatalf("%+v", r)
	}
	if !strings.Contains(r.Stderr, "boom") && !strings.Contains(r.Stderr, "500") {
		t.Errorf("stderr: %q", r.Stderr)
	}
	r = ctRunFull(t, ctOpts{labelDeleteFails: "example-label"}, ctGoodToken, "label", "remove", "100061", "example-label", "second-label", "--apply", "--json")
	if r.Code != 1 || !strings.Contains(r.Stdout, `"failed":["example-label"]`) || !strings.Contains(r.Stdout, `"removed":["second-label"]`) {
		t.Errorf("json: %+v", r)
	}
}

func TestLabelUsageErrorsSendNothing(t *testing.T) {
	for _, args := range [][]string{
		{"100061", ""},
		{"100061", "two words"},
		{"100061", "a:b"},
		{"100061", "my:x"},
		{"100061", "ok", "a.b"},
		{"100061", "ok", "a&b"},
		{"100061", "tab\there"},
		{"100061", "new-a", "-n", "--apply"},
		{"https://other.example.com/wiki/spaces/EX/pages/100061", "new-a"},
		{"Bare Title", "new-a"},
	} {
		for _, cmd := range []string{"add", "remove"} {
			r := ctRunCLI(t, append([]string{"label", cmd}, args...)...)
			if r.Code != 2 || r.Work != 0 || r.Stdout != "" || !strings.HasPrefix(r.Stderr, "error: ") || !strings.Contains(r.Stderr, "cfl label "+cmd+" -h") {
				t.Errorf("%s %q: %+v", cmd, args, r)
			}
		}
	}
	// the message names the bad label
	r := ctRunCLI(t, "label", "add", "100061", "fine", "Two Words")
	if !strings.Contains(r.Stderr, `invalid label "Two Words"`) || !strings.Contains(r.Stderr, "space") {
		t.Errorf("%q", r.Stderr)
	}
	r = ctRunCLI(t, "label", "add", "100061", "my:x")
	if !strings.Contains(r.Stderr, `invalid label "my:x"`) || !strings.Contains(r.Stderr, "prefixed") {
		t.Errorf("%q", r.Stderr)
	}
}

func TestLabelWriteRefusalsSendNoWrite(t *testing.T) {
	for _, cmd := range []string{"add", "remove"} {
		for _, extra := range [][]string{nil, {"--apply"}} {
			r := ctRunCLI(t, append([]string{"label", cmd, "100032", "x"}, extra...)...)
			if r.Code != 1 || r.Writes != 0 || r.Stderr != "error: page 100032 is in the trash: no label was changed\n" {
				t.Errorf("%s %v: %+v", cmd, extra, r)
			}
		}
		r := ctRunCLI(t, "label", cmd, "100099", "x", "--apply")
		if r.Code != 1 || r.Writes != 0 || r.Stderr != "error: page 100099 not found or not visible to this account\n" {
			t.Errorf("%s: %+v", cmd, r)
		}
	}
}

func TestLabelAddServerErrorsAreOneLine(t *testing.T) {
	for _, c := range []struct{ labelErr, want string }{
		{"colon", "error: label add refused: the server rejects the name (invalid characters)\n"},
		{"empty", "error: label add refused: Invalid label ''\n"},
		{"trashed", "error: label add refused: page 100061 does not exist or is in the trash\n"},
	} {
		r := ctRunFull(t, ctOpts{labelErr: c.labelErr}, ctGoodToken, "label", "add", "100061", "new-a", "--apply")
		if r.Code != 1 || r.Writes != 1 || r.Stdout != "" || r.Stderr != c.want {
			t.Errorf("%s: %+v", c.labelErr, r)
		}
	}
}

func TestLabelRemoveRaceAllAbsentIsNothingToDo(t *testing.T) {
	// the read shows both labels, every DELETE answers 404 "No label found"
	o := ctOpts{labelRace: true}
	r := ctRunFull(t, o, ctGoodToken, "label", "remove", "100061", "example-label", "second-label", "--apply")
	want := "note: not on the page, skipped: example-label\nnote: not on the page, skipped: second-label\nnothing to do: page 100061 has no label(s) example-label, second-label\n"
	if r.Code != 0 || r.Writes != 2 || r.Stdout != "" || r.Stderr != want {
		t.Fatalf("%+v", r)
	}
	r = ctRunFull(t, o, ctGoodToken, "label", "remove", "100061", "example-label", "--apply", "--json")
	if r.Code != 0 || r.Stdout != `{"id":"100061","nothingToDo":true,"reason":"page 100061 has no label(s) example-label"}`+"\n" {
		t.Errorf("json: %+v", r)
	}
}

func TestLabelRemoveRefusesANameSharedWithANonGlobalLabel(t *testing.T) {
	// page 100033 has the global label shared and a my: label shared (the fake), and plain
	refused := "error: label remove refused: shared: the page also has the label my:shared; use cfl api delete for exact control\n"
	for _, extra := range [][]string{nil, {"--apply"}} {
		r := ctRunCLI(t, append([]string{"label", "remove", "100033", "shared", "plain"}, extra...)...)
		if r.Code != 1 || !strings.HasPrefix(r.Stderr, refused) || hasReq("DELETE /wiki/rest/api/content/100033/label?name=shared") {
			t.Errorf("%v: %+v\n%s", extra, r, lastReqs())
		}
		if len(extra) > 0 && (r.Writes != 1 || r.Stdout != "unlabeled live 100033 \"Example Page 21\": -plain\n" || !hasReq("DELETE /wiki/rest/api/content/100033/label?name=plain")) {
			t.Errorf("apply: %+v\n%s", r, lastReqs())
		}
		if len(extra) == 0 && (r.Writes != 0 || !strings.HasPrefix(r.Stdout, "would remove labels plain from live 100033")) {
			t.Errorf("dry: %+v", r)
		}
	}
	// only the refused label: 0 writes, exit 1, and with --json the failed list
	r := ctRunCLI(t, "label", "remove", "100033", "shared", "--apply", "--json")
	if r.Code != 1 || r.Writes != 0 || r.Stderr != refused || !strings.Contains(r.Stdout, `"failed":["shared"]`) {
		t.Errorf("%+v", r)
	}
	r = ctRunCLI(t, "label", "remove", "100033", "shared", "--apply")
	if r.Code != 1 || r.Writes != 0 || r.Stdout != "" || r.Stderr != refused {
		t.Errorf("%+v", r)
	}
}
