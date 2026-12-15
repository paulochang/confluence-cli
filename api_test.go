package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// apiCall is one request the api fake saw.
type apiCall struct {
	Method, URI, Body, ContentType string
}

// apiRun runs the CLI against a fake that answers every authorised request
// with h and records it. Without h the answer is {"ok":true}.
func apiRun(t *testing.T, h http.HandlerFunc, args ...string) (ctResult, []apiCall) {
	t.Helper()
	var mu sync.Mutex
	var calls []apiCall
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls = append(calls, apiCall{r.Method, r.URL.RequestURI(), string(b), r.Header.Get("Content-Type")})
		mu.Unlock()
		if r.URL.Path == "/_edge/tenant_info" {
			w.WriteHeader(404)
			return
		}
		if !ctAuthOK(r) {
			w.WriteHeader(403)
			w.Write(ctFixture(t, "error-403-cannot-access.json"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if h == nil {
			w.Write([]byte(`{"ok":true}`))
			return
		}
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("CFL_CONFIG", filepath.Join(t.TempDir(), "none.json"))
	t.Setenv("CONFLUENCE_URL", srv.URL)
	t.Setenv("CONFLUENCE_EMAIL", "ann@example.com")
	t.Setenv("CONFLUENCE_TOKEN", ctGoodToken)
	var out, errb bytes.Buffer
	code := run(args, &out, &errb)
	mu.Lock()
	defer mu.Unlock()
	n := len(calls)
	writes := 0
	for _, c := range calls {
		if c.Method != "GET" {
			writes++
		}
	}
	return ctResult{Stdout: out.String(), Stderr: errb.String(), Code: code, Work: n, Writes: writes}, append([]apiCall(nil), calls...)
}

func serve(status int, body string, hdr ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		for i := 0; i+1 < len(hdr); i += 2 {
			w.Header().Set(hdr[i], hdr[i+1])
		}
		w.WriteHeader(status)
		w.Write([]byte(body))
	}
}

func TestAPIGetSendsOneGetWithExactPathAndQuery(t *testing.T) {
	r, calls := apiRun(t, serve(200, `{"results": [1, 2],  "x":null}`), "api", "get", "/wiki/api/v2/pages?limit=2&cursor=abc%3D&body-format=storage")
	if r.Code != 0 || len(calls) != 1 || calls[0].Method != "GET" || calls[0].Body != "" || calls[0].ContentType != "" {
		t.Fatalf("exit %d calls %+v stderr %q", r.Code, calls, r.Stderr)
	}
	if calls[0].URI != "/wiki/api/v2/pages?body-format=storage&cursor=abc%3D&limit=2" { // query re-encoded, keys sorted
		t.Errorf("request %s", calls[0].URI)
	}
	if r.Stdout != "{\"results\": [1, 2],  \"x\":null}\n" || r.Stderr != "" {
		t.Errorf("stdout %q stderr %q (the body is printed as received)", r.Stdout, r.Stderr)
	}
}

func TestAPIGetPathWithoutQueryAndEncodedSpace(t *testing.T) {
	_, calls := apiRun(t, nil, "api", "get", "/wiki/rest/api/content/search?cql=type=page AND title~%22a b%22")
	if len(calls) != 1 || calls[0].URI != "/wiki/rest/api/content/search?cql=type%3Dpage+AND+title~%22a+b%22" {
		t.Errorf("calls %+v", calls)
	}
}

func TestAPIGetMaxBytes(t *testing.T) {
	big := `{"a":"` + strings.Repeat("z", 3000) + `"}`
	multi := "{\n" + strings.Repeat("\"k\":1,\n", 100) + "\"z\":0}"
	huge := `{"a":"` + strings.Repeat("z", 70000) + `"}`
	for name, tc := range map[string]struct {
		body   string
		args   []string
		stdout string
		cutAt  int // 0: not cut
	}{
		"cut at a line boundary": {multi, []string{"--max-bytes", "25"}, "{\n\"k\":1,\n\"k\":1,\n\"k\":1,\n", 23},
		"cut inside one line":    {big, []string{"--max-bytes", "10"}, big[:10] + "\n", 10},
		"exactly the size":       {`{"a":1}`, []string{"--max-bytes", "7"}, "{\"a\":1}\n", 0},
		"zero is no limit":       {big, []string{"--max-bytes", "0"}, big + "\n", 0},
		"default is 65536":       {huge, nil, huge[:65536] + "\n", 65536},
	} {
		t.Run(name, func(t *testing.T) {
			r, calls := apiRun(t, serve(200, tc.body), append([]string{"api", "get", "/wiki/x"}, tc.args...)...)
			wantErr := ""
			if tc.cutAt > 0 {
				wantErr = "warning: body cut at " + itoa(tc.cutAt) + " bytes\nmore: --max-bytes 0\n"
			}
			if r.Code != 0 || len(calls) != 1 || r.Stdout != tc.stdout || r.Stderr != wantErr {
				t.Errorf("exit %d calls %d stdout len %d (want %d) stderr %q want %q", r.Code, len(calls), len(r.Stdout), len(tc.stdout), r.Stderr, wantErr)
			}
		})
	}
}

func TestAPIGetNegativeMaxBytesIsUsageError(t *testing.T) {
	r, _ := apiRun(t, nil, "api", "get", "/wiki/x", "--max-bytes", "-1")
	ctWantUsageError(t, r, "negative --max-bytes", nil)
}

// badPaths are refused as usage errors before any request.
var badAPIPaths = []string{
	"", "/", "/wiki", "wiki/api/v2/pages", "/rest/api/content", "/api/v2/pages",
	"https://evil.example/wiki/api/v2/pages", "http://x/wiki/x", "//evil.example/wiki/x", "mailto:x/wiki/",
	"https://" + "{SITE}" + "/wiki/api/v2/pages", // the configured host, still an absolute URL
	"/wiki/../admin", "/wiki/api/../x", "/wiki/api/v2/..", "/wiki/./x", "/wiki/api//x", "/wiki//x",
	"/wiki/%2e%2e/x", "/wiki/%2E%2e/x", "/wiki/%2E./x", "/wiki/.%2e/x", "/wiki/%2e/x", "/wiki/a/%2e%2E/b",
	"/wiki/a%2fb", "/wiki/a%2Fb", "/wiki/a%2f..%2fb", "/wiki/..%2fadmin", "/wiki/a%5cb", "/wiki/a%5Cb",
	"/wiki/%252e%252e/x", "/wiki/a%2f%2fb", "/wiki/..;/x", "/wiki/a/..;/b", "/wiki/a;x/b", "/wiki/a%3bb", "/wiki/..%3B/x",
	`/wiki/a\b`, "/wiki/a#frag", "/wiki/a?x=1#frag", "/wiki/a\nb", "/wiki/a\x00b", "/wiki/a%00b", "/wiki/a\tb", "/wiki/a?x=\x01",
	"/wiki/a b", "/wiki/a%zz", "/wiki/a?x=1;y=2", "/wiki/a?x=%zz",
}

func TestAPIBadPathIsUsageErrorWithZeroRequests(t *testing.T) {
	for _, p := range badAPIPaths {
		for _, args := range [][]string{
			{"api", "get", p},
			{"api", "post", p, "--body", "{}"},
			{"api", "put", p, "--body", "{}"},
			{"api", "delete", p},
			{"api", "post", p, "--dry-run"},
		} {
			args := args
			if strings.Contains(p, "{SITE}") {
				continue // the fake's address is only known inside apiRun
			}
			r, calls := apiRun(t, nil, args...)
			ctWantUsageError(t, r, "bad path", args)
			if len(calls) != 0 {
				t.Errorf("%v sent %d requests", args, len(calls))
			}
			if strings.Count(r.Stderr, "\n") != 1 {
				t.Errorf("%v: stderr %q is not one line", args, r.Stderr)
			}
		}
	}
}

func TestAPIForeignHostAbsoluteURLIsRefused(t *testing.T) {
	// the fake's own address, as an absolute URL
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the foreign host got %s", r.URL)
	}))
	defer foreign.Close()
	r, calls := apiRun(t, nil, "api", "get", foreign.URL+"/wiki/api/v2/pages")
	ctWantUsageError(t, r, "foreign host", nil)
	if len(calls) != 0 {
		t.Errorf("%d requests", len(calls))
	}
}

func TestAPIGoodPathsAreAccepted(t *testing.T) {
	for _, p := range []string{"/wiki/api/v2/pages/123", "/wiki/", "/wiki/rest/api/content/123/child/attachment", "/wiki/api/v2/pages?limit=1", "/wiki/a%20b/c+d", "/wiki/x?a=%2e%2e&b=%2F"} {
		r, calls := apiRun(t, nil, "api", "get", p)
		if r.Code != 0 || len(calls) != 1 {
			t.Errorf("%q: exit %d calls %d stderr %q", p, r.Code, len(calls), r.Stderr)
		}
	}
}

func TestAPIWriteDryRunSendsNothing(t *testing.T) {
	for _, tc := range []struct {
		args []string
		out  string
	}{
		{[]string{"api", "post", "/wiki/api/v2/pages?b=2&a=1", "--body", ` { "title" : "<T>" } `, "--dry-run"},
			"would POST /wiki/api/v2/pages?a=1&b=2 (15 bytes)\n{\"title\":\"<T>\"}\n"},
		{[]string{"api", "put", "/wiki/api/v2/pages/1", "--dry-run", "--body", "[1,2]"}, "would PUT /wiki/api/v2/pages/1 (5 bytes)\n[1,2]\n"},
		{[]string{"api", "delete", "/wiki/api/v2/pages/1", "--dry-run"}, "would DELETE /wiki/api/v2/pages/1\n"},
		{[]string{"api", "post", "/wiki/x", "--dry-run", "--json", "--body", `{"a": 1}`}, `{"dryRun":true,"method":"POST","path":"/wiki/x","body":{"a":1}}` + "\n"},
		{[]string{"api", "delete", "/wiki/x?y=1", "--dry-run", "--json"}, `{"dryRun":true,"method":"DELETE","path":"/wiki/x?y=1"}` + "\n"},
	} {
		r, calls := apiRun(t, nil, tc.args...)
		if r.Code != 0 || r.Work != 0 || len(calls) != 0 || r.Stdout != tc.out || r.Stderr != "dry run: drop --dry-run to send\n" {
			t.Errorf("%v: exit %d work %d stdout %q stderr %q", tc.args, r.Code, r.Work, r.Stdout, r.Stderr)
		}
	}
}

func TestAPIWriteSendsExactlyOneWithTheExactBody(t *testing.T) {
	for _, method := range []string{"POST", "PUT", "DELETE"} {
		r, calls := apiRun(t, serve(200, `{"id":"9"}`), "api", strings.ToLower(method), "/wiki/api/v2/pages/9", "--body", `{ "title": "a <b> & c", "n": 1.50 }`)
		if r.Code != 0 || len(calls) != 1 || calls[0].Method != method || calls[0].URI != "/wiki/api/v2/pages/9" ||
			calls[0].Body != `{"title":"a <b> & c","n":1.50}` || calls[0].ContentType != "application/json" {
			t.Errorf("%s: exit %d calls %+v stderr %q", method, r.Code, calls, r.Stderr)
		}
		if r.Stdout != "{\"id\":\"9\"}\n" || r.Stderr != "" || r.Writes != 1 {
			t.Errorf("%s: stdout %q stderr %q writes %d", method, r.Stdout, r.Stderr, r.Writes)
		}
	}
}

func TestAPIDeleteWithoutBodySendsNone(t *testing.T) {
	r, calls := apiRun(t, serve(204, ""), "api", "delete", "/wiki/api/v2/pages/9")
	if r.Code != 0 || len(calls) != 1 || calls[0].Body != "" || calls[0].ContentType != "" {
		t.Fatalf("exit %d calls %+v", r.Code, calls)
	}
	if r.Stdout != `{"method":"DELETE","path":"/wiki/api/v2/pages/9","ok":true}`+"\n" {
		t.Errorf("stdout %q", r.Stdout)
	}
}

func TestAPIBodySources(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "b.json")
	os.WriteFile(file, []byte("{\n \"from\": \"file\"\n}\n"), 0o644)
	r, calls := apiRun(t, nil, "api", "post", "/wiki/x", "--body", "@"+file)
	if r.Code != 0 || len(calls) != 1 || calls[0].Body != `{"from":"file"}` {
		t.Errorf("file: exit %d calls %+v stderr %q", r.Code, calls, r.Stderr)
	}
	// stdin
	in, err := os.CreateTemp(dir, "stdin")
	if err != nil {
		t.Fatal(err)
	}
	in.WriteString(`{"from":"stdin"}`)
	in.Seek(0, 0)
	old := os.Stdin
	os.Stdin = in
	defer func() { os.Stdin = old }()
	r, calls = apiRun(t, nil, "api", "put", "/wiki/x", "--body", "-")
	if r.Code != 0 || len(calls) != 1 || calls[0].Body != `{"from":"stdin"}` {
		t.Errorf("stdin: exit %d calls %+v stderr %q", r.Code, calls, r.Stderr)
	}
}

func TestAPIBadBodyIsUsageErrorWithZeroRequests(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.json")
	os.WriteFile(bad, []byte(`{"a":`), 0o644)
	huge := filepath.Join(dir, "huge.json")
	os.WriteFile(huge, []byte(`"`+strings.Repeat("a", maxAPIBody)+`"`), 0o644)
	for _, body := range []string{"{", "not json", "", `{"a":1} {"b":2}`, "{'a':1}", "@" + bad, "@" + filepath.Join(dir, "missing.json"), "@" + huge, "@" + dir} {
		for _, extra := range [][]string{nil, {"--dry-run"}} {
			args := append([]string{"api", "post", "/wiki/x", "--body", body}, extra...)
			r, calls := apiRun(t, nil, args...)
			ctWantUsageError(t, r, "bad body", args[:5])
			if len(calls) != 0 {
				t.Errorf("body %.20q sent %d requests", body, len(calls))
			}
		}
	}
}

func TestAPIErrorPaths(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"404", 404, `{"errors":[{"status":404,"code":"NOT_FOUND","title":"Not Found","detail":null}]}`, "error: confluence: HTTP 404: not found or not visible to this account\n"},
		{"403", 403, `{"statusCode":403,"message":"Request rejected because caller cannot access Confluence"}`, "error: confluence: HTTP 403: login refused: the email or API token is wrong, or the account or token has no Confluence access (the site answers both the same way) (token from CONFLUENCE_TOKEN (no keychain login))\n"},
		{"400 v1 java class", 400, `{"statusCode":400,"message":"com.atlassian.confluence.api.service.exceptions.BadRequestException: Bad cql"}`, "error: confluence: HTTP 400: Bad cql\n"},
		{"500", 500, `{"message":"boom"}`, "error: confluence: HTTP 500: boom\n"},
		{"500 html", 502, `<html><head><title>Bad Gateway</title></head></html>`, "error: confluence: HTTP 502: Bad Gateway\n"},
	} {
		for _, args := range [][]string{{"api", "get", "/wiki/x"}, {"api", "post", "/wiki/x", "--body", "{}"}} {
			r, calls := apiRun(t, serve(tc.status, tc.body), args...)
			if r.Code != 1 || r.Stdout != "" || r.Stderr != tc.want || len(calls) < 1 {
				t.Errorf("%s %v: exit %d stdout %q stderr %q", tc.name, args, r.Code, r.Stdout, r.Stderr)
			}
		}
	}
}

func TestAPINonJSONSuccessIsAnError(t *testing.T) {
	r, _ := apiRun(t, serve(200, "<html><title>Log in</title></html>", "Content-Type", "text/html"), "api", "get", "/wiki/x")
	if r.Code != 1 || r.Stdout != "" || !strings.Contains(r.Stderr, "response is not JSON (text/html): Log in") || strings.Count(r.Stderr, "\n") != 1 {
		t.Errorf("exit %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	r, _ = apiRun(t, serve(200, "\x89PNG", "Content-Type", "image/png"), "api", "get", "/wiki/rest/api/content/1/child/attachment/2/download")
	if r.Code != 1 || !strings.Contains(r.Stderr, "(use cfl attachment download)") {
		t.Errorf("download path: exit %d stderr %q", r.Code, r.Stderr)
	}
}

func TestAPIRedirectIsNotFollowed(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the redirect target got %s", r.URL)
	}))
	defer target.Close()
	for _, args := range [][]string{{"api", "get", "/wiki/x"}, {"api", "post", "/wiki/x", "--body", "{}"}} {
		r, calls := apiRun(t, serve(302, "", "Location", target.URL+"/elsewhere?secret=1"), args...)
		if r.Code != 1 || len(calls) != 1 || strings.Contains(r.Stderr, "secret") || !strings.Contains(r.Stderr, "not followed") {
			t.Errorf("%v: exit %d calls %d stderr %q", args, r.Code, len(calls), r.Stderr)
		}
	}
}

func TestAPIReadsAreRetriedOnceWritesNever(t *testing.T) {
	var n int
	var mu sync.Mutex
	flaky := func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		n++
		k := n
		mu.Unlock()
		if k == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(503)
			w.Write([]byte(`{"message":"busy"}`))
			return
		}
		w.Write([]byte(`{"retried":true}`))
	}
	r, calls := apiRun(t, flaky, "api", "get", "/wiki/x")
	if r.Code != 0 || len(calls) != 2 || r.Stdout != "{\"retried\":true}\n" {
		t.Errorf("read: exit %d calls %d stdout %q stderr %q", r.Code, len(calls), r.Stdout, r.Stderr)
	}
	for _, method := range []string{"post", "put", "delete"} {
		n = 0
		r, calls = apiRun(t, flaky, "api", method, "/wiki/x", "--body", "{}")
		if r.Code != 1 || len(calls) != 1 || r.Writes != 1 || !strings.Contains(r.Stderr, "HTTP 503") {
			t.Errorf("%s: exit %d calls %d stderr %q", method, r.Code, len(calls), r.Stderr)
		}
	}
	// a read that keeps failing is tried twice, no more
	n = -100
	r, calls = apiRun(t, serve(429, `{"message":"slow"}`, "Retry-After", "0"), "api", "get", "/wiki/x")
	if r.Code != 1 || len(calls) != 2 {
		t.Errorf("429: exit %d calls %d", r.Code, len(calls))
	}
}

func TestAPIUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"api"}, {"api", "nope"}, {"api", "get"}, {"api", "get", "/wiki/x", "/wiki/y"}, {"api", "post"},
		{"api", "get", "/wiki/x", "--body", "{}"}, {"api", "get", "/wiki/x", "--dry-run"},
	} {
		r, _ := apiRun(t, nil, args...)
		if r.Code != 2 || r.Work != 0 || r.Stdout != "" {
			t.Errorf("%v: exit %d work %d stdout %q", args, r.Code, r.Work, r.Stdout)
		}
	}
}

func TestAPIHelp(t *testing.T) {
	for _, leaf := range []string{"get", "post", "put", "delete"} {
		r, calls := apiRun(t, nil, "api", leaf, "-h")
		if r.Code != 0 || len(calls) != 0 || !strings.HasPrefix(r.Stdout, "usage: cfl api "+leaf+" PATH") || r.Stderr != "" {
			t.Errorf("api %s -h: exit %d stdout %q stderr %q", leaf, r.Code, r.Stdout, r.Stderr)
		}
	}
	r, _ := apiRun(t, nil, "api", "-h")
	for _, leaf := range []string{"get", "post", "put", "delete"} {
		if r.Code != 0 || !strings.Contains(r.Stdout, "\n  "+leaf+" ") {
			t.Errorf("api -h lacks %s: %q", leaf, r.Stdout)
		}
	}
}
