package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/paulochang/confluence-cli/internal/apispec"
)

// offlineRun runs the CLI with no configuration at all and a server that
// fails the test on any request.
func offlineRun(t *testing.T, args ...string) ctResult {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("CFL_CONFIG", t.TempDir()+"/none.json")
	for _, k := range []string{"CONFLUENCE_URL", "CONFLUENCE_EMAIL", "CONFLUENCE_TOKEN"} {
		t.Setenv(k, "")
	}
	var out, errb bytes.Buffer
	code := run(args, &out, &errb)
	return ctResult{Stdout: out.String(), Stderr: errb.String(), Code: code}
}

func TestAPISearch(t *testing.T) {
	r := offlineRun(t, "api", "search", "footer", "COMMENTS", "--method", "get")
	if r.Code != 0 || r.Stderr != "" || !strings.Contains(r.Stdout, "GET\t/wiki/api/v2/pages/{id}/footer-comments\t") || strings.Contains(r.Stdout, "POST") {
		t.Fatalf("%+v", r)
	}
	for _, l := range strings.Split(strings.TrimSpace(r.Stdout), "\n") {
		if len(strings.Split(l, "\t")) != 3 {
			t.Errorf("line %q is not method, path, summary", l)
		}
	}
}

func TestAPISearchLimit(t *testing.T) {
	rows := func(r ctResult) int { return len(strings.Split(strings.TrimSpace(r.Stdout), "\n")) }
	r := offlineRun(t, "api", "search", "page")
	if r.Code != 0 || rows(r) != 20 || r.Stderr != "more: --limit 0\n" {
		t.Errorf("default: exit %d rows %d stderr %q", r.Code, rows(r), r.Stderr)
	}
	r = offlineRun(t, "api", "search", "page", "--limit", "3")
	if rows(r) != 3 || r.Stderr != "more: --limit 0\n" {
		t.Errorf("--limit 3: rows %d stderr %q", rows(r), r.Stderr)
	}
	r = offlineRun(t, "api", "search", "page", "--limit", "0")
	if rows(r) <= 20 || r.Stderr != "" {
		t.Errorf("--limit 0: rows %d stderr %q", rows(r), r.Stderr)
	}
}

func TestAPISearchNoMatchAndUsage(t *testing.T) {
	r := offlineRun(t, "api", "search", "zzzznothing", "page")
	if r.Code != 1 || r.Stdout != "" || r.Stderr != "error: no endpoint matches; try fewer or other words\n" {
		t.Errorf("%+v", r)
	}
	for _, args := range [][]string{{"api", "search"}, {"api", "search", "page", "--limit", "-1"}} {
		ctWantUsageError(t, offlineRun(t, args...), "usage", args)
	}
}

func TestAPISearchRankingDeprecatedLast(t *testing.T) {
	ix, err := apispec.Load()
	if err != nil {
		t.Fatal(err)
	}
	seen := false
	for _, o := range ix.Search([]string{"page"}, "") {
		if o.Deprecated {
			seen = true
		} else if seen {
			t.Fatalf("%s %s follows a deprecated operation", o.Method, o.Path)
		}
	}
}

func TestAPISearchJSON(t *testing.T) {
	r := offlineRun(t, "api", "search", "attachments", "--method", "POST", "--json")
	var rows []map[string]any
	if err := json.Unmarshal([]byte(r.Stdout), &rows); err != nil || len(rows) == 0 || r.Code != 0 {
		t.Fatalf("%v: %+v", err, r)
	}
	for _, k := range []string{"method", "path", "summary"} {
		if rows[0][k] == nil {
			t.Errorf("row lacks %s: %v", k, rows[0])
		}
	}
}

func TestAPIDescribe(t *testing.T) {
	r := offlineRun(t, "api", "describe", "get", "/wiki/api/v2/pages/123/footer-comments")
	if r.Code != 0 || r.Stderr != "" {
		t.Fatalf("%+v", r)
	}
	for _, want := range []string{
		"GET /wiki/api/v2/pages/{id}/footer-comments\n",
		"spec: v2 ", "(downloaded 20",
		"wrapped by: cfl comment list",
		"parameters (in, name, required, type):\n",
		"path\tid\tyes\t",
	} {
		if !strings.Contains(r.Stdout, want) {
			t.Errorf("missing %q in:\n%s", want, r.Stdout)
		}
	}
	r2 := offlineRun(t, "api", "describe", "GET", "/wiki/api/v2/pages/{id}/footer-comments")
	if r2.Stdout != r.Stdout {
		t.Errorf("template differs:\n%s", r2.Stdout)
	}
	r = offlineRun(t, "api", "describe", "POST", "/wiki/api/v2/pages")
	if strings.Contains(r.Stdout, "wrapped by") {
		t.Errorf("%s", r.Stdout)
	}
	r = offlineRun(t, "api", "describe", "GET", "/wiki/rest/api/search")
	if !strings.Contains(r.Stdout, "spec: v1 ") || !strings.Contains(r.Stdout, "wrapped by: cfl page find") {
		t.Errorf("%s", r.Stdout)
	}
}

func TestAPIDescribeErrors(t *testing.T) {
	r := offlineRun(t, "api", "describe", "GET", "/wiki/api/v2/nothing/here")
	if r.Code != 1 || r.Stderr != "error: no endpoint GET /wiki/api/v2/nothing/here in the index (find it with cfl api search)\n" {
		t.Errorf("unknown path: %+v", r)
	}
	r = offlineRun(t, "api", "describe", "DELETE", "/wiki/api/v2/spaces")
	if r.Code != 1 || !strings.Contains(r.Stderr, "has no DELETE operation, only ") {
		t.Errorf("wrong method: %+v", r)
	}
	for _, args := range [][]string{{"api", "describe"}, {"api", "describe", "GET"}, {"api", "describe", "GET", "https://x.test/wiki/api/v2/spaces"}, {"api", "describe", "GET", "/rest/api/2/x"}, {"api", "describe", "GET", "/wiki/../x"}} {
		ctWantUsageError(t, offlineRun(t, args...), "usage", args)
	}
}

func TestAPIDescribeJSON(t *testing.T) {
	r := offlineRun(t, "api", "describe", "GET", "/wiki/api/v2/spaces", "--json")
	var m map[string]any
	if err := json.Unmarshal([]byte(r.Stdout), &m); err != nil {
		t.Fatal(err)
	}
	if m["wrappedBy"] != "space list" || m["spec"].(map[string]any)["name"] != "v2" {
		t.Errorf("%v", m)
	}
}

// TestWrappersTable: every key is in the index (as a template) and every
// value is a real leaf.
func TestWrappersTable(t *testing.T) {
	ix, err := apispec.Load()
	if err != nil {
		t.Fatal(err)
	}
	for k, cmd := range wrappers {
		method, path, _ := strings.Cut(k, " ")
		op, _ := ix.Lookup(method, path)
		if op == nil || op.Path != path || op.Method != method {
			t.Errorf("%s: not a template in the index", k)
		}
		if _, ok := leaves[cmd]; !ok {
			t.Errorf("%s: %q is not a command", k, cmd)
		}
	}
}

// The api get query is parsed and re-encoded: repeated keys keep their order
// and a cursor with + / = keeps its meaning.
func TestAPIGetQueryKeepsValues(t *testing.T) {
	_, calls := apiRun(t, nil, "api", "get", "/wiki/rest/api/search?cql=a&cursor=a%2Bb%2Fc%3D%3D&id=3&id=1&id=2&sp=x+y")
	if len(calls) != 1 {
		t.Fatal(calls)
	}
	q := strings.SplitN(calls[0].URI, "?", 2)[1]
	if q != "cql=a&cursor=a%2Bb%2Fc%3D%3D&id=3&id=1&id=2&sp=x+y" {
		t.Errorf("query %q", q)
	}
	_, calls = apiRun(t, nil, "api", "get", "/wiki/x?cursor=Y3Vyc29yLTE=&b=%2F")
	u, _ := http.NewRequest("GET", "http://h"+calls[0].URI, nil)
	if got := u.URL.Query().Get("cursor"); got != "Y3Vyc29yLTE=" || u.URL.Query().Get("b") != "/" {
		t.Errorf("decoded cursor %q in %s", got, calls[0].URI)
	}
}
