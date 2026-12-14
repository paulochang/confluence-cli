package main

import (
	"strings"
	"testing"
)

func TestPageDeleteDryRunSendsNoWrite(t *testing.T) {
	r := ctRunCLI(t, "page", "delete", "100065")
	if r.Code != 0 || r.Writes != 0 || r.Stdout != "would trash page 100065 "+t35+"\n" || r.Stderr != "dry run: add --apply to write\n" {
		t.Fatalf("%+v", r)
	}
	// children are not trashed: they move up
	r = ctRunCLI(t, "page", "delete", "100061", "-n")
	if r.Code != 0 || r.Writes != 0 || r.Stdout != "would trash page 100061 \"Example Page 31\" (has children; they move up to 100060)\n" || !hasReq("GET /wiki/api/v2/pages/100061/direct-children?limit=1") {
		t.Errorf("%+v\n%s", r, lastReqs())
	}
	r = ctRunCLI(t, "page", "delete", "100065", "--json")
	want := `{"dryRun":true,"id":"100065","title":"Example Page 35","type":"page","url":"` + movedURL + `","version":1}` + "\n"
	if r.Stdout != want {
		t.Errorf("json: %q", r.Stdout)
	}
	r = ctRunCLI(t, "page", "delete", "100061", "--json")
	if !strings.Contains(r.Stdout, `"hasChildren":true`) {
		t.Errorf("json: %q", r.Stdout)
	}
}

func TestPageDeleteApplyTrashesWithoutPurge(t *testing.T) {
	r := ctRunCLI(t, "page", "delete", "100065", "--apply")
	if r.Code != 0 || r.Writes != 1 || r.Stdout != "trashed page 100065 "+t35+"\n" || r.Stderr != "" {
		t.Fatalf("%+v", r)
	}
	if !hasReq("DELETE /wiki/api/v2/pages/100065") {
		t.Errorf("requests: %s", lastReqs())
	}
	for _, q := range ctLastRequests {
		if strings.Contains(strings.ToLower(q), "purge") || (strings.HasPrefix(q, "DELETE") && strings.Contains(q, "?")) {
			t.Errorf("a delete must not carry a query: %s", q)
		}
	}
	r = ctRunCLI(t, "page", "delete", "100033", "--apply") // a live doc
	if r.Code != 0 || r.Writes != 1 || !strings.HasPrefix(r.Stdout, "trashed live 100033 ") {
		t.Errorf("%+v", r)
	}
	r = ctRunCLI(t, "page", "delete", "100065", "--apply", "--json")
	if r.Stdout != `{"id":"100065","title":"Example Page 35","type":"page","url":"`+movedURL+`","version":1}`+"\n" {
		t.Errorf("json: %q", r.Stdout)
	}
}

func TestPageDeleteOfATrashedPageIsNothingToDo(t *testing.T) {
	for _, extra := range [][]string{nil, {"--apply"}} {
		r := ctRunCLI(t, append([]string{"page", "delete", "100032"}, extra...)...)
		if r.Code != 0 || r.Writes != 0 || r.Stdout != "" || r.Stderr != "nothing to do: page 100032 is already in the trash\n" {
			t.Errorf("%v: %+v", extra, r)
		}
	}
	r := ctRunCLI(t, "page", "delete", "100032", "--json")
	if r.Stdout != `{"id":"100032","nothingToDo":true,"reason":"page 100032 is already in the trash"}`+"\n" {
		t.Errorf("json: %q", r.Stdout)
	}
}

func TestPageDeleteRaceIsNothingToDo(t *testing.T) {
	r := ctRunFull(t, ctOpts{deleteRace: true}, ctGoodToken, "page", "delete", "100065", "--apply")
	if r.Code != 0 || r.Writes != 1 || r.Stdout != "" || r.Stderr != "nothing to do: page 100065 is already in the trash\n" {
		t.Errorf("%+v", r)
	}
}

func TestPageDeleteRefusesWhatIsNotCurrent(t *testing.T) {
	r := ctRunFull(t, ctOpts{pageStatus: "archived"}, ctGoodToken, "page", "delete", "100003", "--apply")
	if r.Code != 1 || r.Writes != 0 || r.Stderr != "error: page 100003 is archived; only current pages can be trashed\n" {
		t.Errorf("%+v", r)
	}
}

func TestPageDeleteUsageErrorsSendNothing(t *testing.T) {
	for _, args := range [][]string{
		{"EX:Example Page 1"},
		{"Bare Title"},
		{"100065", "EX:Example Page 1"},
		{"https://other.example.com/wiki/spaces/EX/pages/100065"},
		{"{SITE}/wiki/display/EX/Example+Page+1"},
		{"100065", "-n", "--apply"},
	} {
		r := ctRunCLI(t, append([]string{"page", "delete"}, args...)...)
		if r.Code != 2 || r.Work != 0 || r.Stdout != "" || !strings.Contains(r.Stderr, "cfl page delete -h") {
			t.Errorf("%v: %+v", args, r)
		}
	}
	if r := ctRunCLI(t, "page", "delete"); r.Code != 2 || r.Work != 0 {
		t.Errorf("no PAGE: %+v", r)
	}
}

func TestPageDeleteBatchGoesOnAfterAFailure(t *testing.T) {
	r := ctRunCLI(t, "page", "delete", "100065", "100099", "{SITE}/wiki/spaces/EX/pages/100061/x", "--apply")
	want := "trashed page 100065 " + t35 + "\ntrashed page 100061 \"Example Page 31\"\n"
	if r.Code != 1 || r.Writes != 2 || r.Stdout != want || r.Stderr != "error: page 100099 not found or not visible to this account\n" {
		t.Errorf("%+v", r)
	}
	r = ctRunCLI(t, "page", "delete", "100065", "100099")
	if r.Code != 1 || r.Writes != 0 || r.Stdout != "would trash page 100065 "+t35+"\n" || !strings.HasSuffix(r.Stderr, "dry run: add --apply to write\n") {
		t.Errorf("dry: %+v", r)
	}
	r = ctRunCLI(t, "page", "delete", "100065", "100061", "--apply", "--json")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, `[{"id":"100065"`) || !strings.HasSuffix(r.Stdout, "}]\n") || strings.Count(r.Stdout, "\n") != 1 {
		t.Errorf("json: %+v", r)
	}
	// the same page twice is trashed once, and one page prints one object
	r = ctRunCLI(t, "page", "delete", "100065", "100065", "--apply", "--json")
	if r.Writes != 1 || !strings.HasPrefix(r.Stdout, `{"id":"100065"`) {
		t.Errorf("%+v", r)
	}
}
