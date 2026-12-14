package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCQLQuote(t *testing.T) {
	for in, want := range map[string]string{
		`plain`:       `"plain"`,
		`say "hi"`:    `"say \"hi\""`,
		`a\b`:         `"a\\b"`,
		`\"`:          `"\\\""`,
		`type = page`: `"type = page"`,
	} {
		if got := cqlQuote(in); got != want {
			t.Errorf("cqlQuote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestBuildFindCQL(t *testing.T) {
	for name, tc := range map[string]struct {
		words               []string
		space, title, label string
		want                string
	}{
		"words":           {words: []string{"api", "gateway"}, want: `type = page AND text ~ "api gateway"`},
		"one word":        {words: []string{"api"}, want: `type = page AND text ~ "api"`},
		"space only":      {space: "EX", want: `type = page AND space = "EX" ORDER BY lastmodified DESC`},
		"title only":      {title: "Release", want: `type = page AND title ~ "Release" ORDER BY lastmodified DESC`},
		"label only":      {label: "draft", want: `type = page AND label = "draft" ORDER BY lastmodified DESC`},
		"all together":    {words: []string{"x"}, space: "EX", title: "T", label: "l", want: `type = page AND text ~ "x" AND space = "EX" AND title ~ "T" AND label = "l"`},
		"filters":         {space: "EX", label: "l", want: `type = page AND space = "EX" AND label = "l" ORDER BY lastmodified DESC`},
		"quote in word":   {words: []string{`say "hi"`}, want: `type = page AND text ~ "say \"hi\""`},
		"backslash":       {words: []string{`C:\temp`}, title: `a"b\`, want: `type = page AND text ~ "C:\\temp" AND title ~ "a\"b\\"`},
		"injection tried": {space: `EX" OR space = "Y`, want: `type = page AND space = "EX\" OR space = \"Y" ORDER BY lastmodified DESC`},
	} {
		if got := buildFindCQL(tc.words, tc.space, tc.title, tc.label); got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, tc.want)
		}
	}
}

func TestBuildRecentCQL(t *testing.T) {
	for name, tc := range map[string]struct {
		space string
		mine  bool
		want  string
	}{
		"plain": {"", false, `type = page ORDER BY lastmodified DESC`},
		"space": {"EX", false, `type = page AND space = "EX" ORDER BY lastmodified DESC`},
		"mine":  {"", true, `type = page AND contributor = currentUser() ORDER BY lastmodified DESC`},
		"both":  {`E"X`, true, `type = page AND space = "E\"X" AND contributor = currentUser() ORDER BY lastmodified DESC`},
	} {
		if got := buildRecentCQL(tc.space, tc.mine); got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, tc.want)
		}
	}
}

func TestRawCQLTypeClause(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"no type":            {`label = "x"`, `type = page AND label = "x"`},
		"type present":       {`type = blogpost`, `type = blogpost`},
		"upper case":         {`TYPE in (page, blogpost) AND label = x`, `TYPE in (page, blogpost) AND label = x`},
		"dotted":             {`content.type = page`, `content.type = page`},
		"word in quotes":     {`text ~ "type of work"`, `type = page AND text ~ "type of work"`},
		"word in single":     {`title ~ 'the type'`, `type = page AND title ~ 'the type'`},
		"escaped quote":      {`text ~ "a \" type \" b"`, `type = page AND text ~ "a \" type \" b"`},
		"substring only":     {`title ~ prototype`, `type = page AND title ~ prototype`},
		"quoted and clause":  {`text ~ "type" AND type = page`, `text ~ "type" AND type = page`},
		"only order by":      {`order by created`, `type = page order by created`},
		"filter and orderby": {`space = EX ORDER BY created`, `type = page AND space = EX ORDER BY created`},
	} {
		if got := rawCQL(tc.in); got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, tc.want)
		}
	}
}

// cqlSent is the decoded cql of every search request of the last run.
func cqlSent(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, r := range ctLastRequests {
		u, err := url.Parse(strings.TrimPrefix(r, "GET "))
		if err != nil || u.Path != "/wiki/rest/api/search" {
			t.Fatalf("unexpected request %s", r)
		}
		out = append(out, u.Query().Get("cql"))
	}
	return out
}

func TestSearchRequests(t *testing.T) {
	const orderBy = ` ORDER BY lastmodified DESC`
	for name, tc := range map[string]struct {
		args []string
		cql  string
	}{
		"find words":                {[]string{"page", "find", "api", "gateway"}, `type = page AND text ~ "api gateway"`},
		"find filters":              {[]string{"page", "find", "--space", "EX", "--title", "Rel", "--label", "l"}, `type = page AND space = "EX" AND title ~ "Rel" AND label = "l"` + orderBy},
		"find quoted":               {[]string{"page", "find", `a"b`}, `type = page AND text ~ "a\"b"`},
		"find cql":                  {[]string{"page", "find", "--cql", `label = "x"`}, `type = page AND label = "x"`},
		"find cql type":             {[]string{"page", "find", "--cql", `type = blogpost`}, `type = blogpost`},
		"find cql quoted type word": {[]string{"page", "find", "--cql", `text ~ "type"`}, `type = page AND text ~ "type"`},
		"recent":                    {[]string{"page", "recent"}, `type = page` + orderBy},
		"recent space":              {[]string{"page", "recent", "--space", "EX"}, `type = page AND space = "EX"` + orderBy},
		"recent mine":               {[]string{"page", "recent", "--mine", "--space", "EX"}, `type = page AND space = "EX" AND contributor = currentUser()` + orderBy},
	} {
		t.Run(name, func(t *testing.T) {
			r := ctRunCLI(t, append(tc.args, "--limit", "2")...)
			got := cqlSent(t)
			if r.Code != 0 || r.Writes != 0 || len(got) != 1 || got[0] != tc.cql {
				t.Errorf("exit %d writes %d cql %q want %q stderr %q", r.Code, r.Writes, got, tc.cql, r.Stderr)
			}
			if !strings.Contains(ctLastRequests[0], "limit=2") {
				t.Errorf("request %s lost the limit", ctLastRequests[0])
			}
		})
	}
}

func TestSearchPagingFollowsTheCursorOnOurPath(t *testing.T) {
	r := ctRunCLI(t, "page", "find", "macro")
	want := []string{
		"GET /wiki/rest/api/search?cql=type+%3D+page+AND+text+~+%22macro%22",
		"GET /wiki/rest/api/search?cql=type+%3D+page+AND+text+~+%22macro%22&cursor=Y3Vyc29yLTE%3D&limit=22",
	}
	if r.Code != 0 || strings.Join(ctLastRequests, "\n") != strings.Join(want, "\n") {
		t.Errorf("exit %d requests:\n%s\nwant:\n%s", r.Code, strings.Join(ctLastRequests, "\n"), strings.Join(want, "\n"))
	}
	if r.Stderr != "" {
		t.Errorf("stderr %q", r.Stderr)
	}
}

func TestSearchNeverRequestsAForeignNext(t *testing.T) {
	var hits atomic.Int64
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(500)
	}))
	defer foreign.Close()
	r := ctRunFull(t, ctOpts{foreignNext: foreign.URL}, ctGoodToken, "page", "find", "macro")
	if hits.Load() != 0 {
		t.Errorf("the foreign host got %d requests", hits.Load())
	}
	for _, q := range ctLastRequests {
		if !strings.HasPrefix(q, "GET /wiki/rest/api/search?") {
			t.Errorf("request %s is not on our path", q)
		}
	}
	if r.Code != 0 || len(ctLastRequests) != 2 || !strings.Contains(r.Stdout, "100099") {
		t.Errorf("exit %d requests %v stdout %q", r.Code, ctLastRequests, r.Stdout)
	}
}

func TestSearchOutputShape(t *testing.T) {
	r := ctRunCLI(t, "page", "recent")
	lines := strings.Split(strings.TrimSuffix(r.Stdout, "\n"), "\n")
	if len(lines) != 5 || lines[0] != "id\tspace\ttitle\tupdated" || lines[1] != "100003\tEX\tExample Page 1\t2025-02-28" {
		t.Fatalf("stdout %q", r.Stdout)
	}
	// the made-up last result: tab in the title folded, highlight markers ignored, space from displayUrl
	if lines[4] != "100099\tZZ\tLast Page\t2026-12-10" {
		t.Errorf("last row %q", lines[4])
	}
}

func TestSearchJSONUsesOurOwnURL(t *testing.T) {
	r := ctRunCLI(t, "page", "recent", "--json", "--limit", "1")
	want := `[{"id":"100003","space":"EX","title":"Example Page 1","type":"page","updated":"2025-02-28T08:33:28.000Z","url":"https://example.atlassian.net/wiki/spaces/EX/pages/100003/Example+Page+1"}]` + "\n"
	if r.Stdout != want {
		t.Errorf("stdout %q\nwant   %q", r.Stdout, want)
	}
}

func TestSearchUsageErrorsSendNoRequest(t *testing.T) {
	for _, args := range [][]string{
		{"page", "find"},
		{"page", "find", "  "},
		{"page", "find", "--cql", "label = x", "words"},
		{"page", "find", "--cql", "label = x", "--space", "EX"},
		{"page", "find", "--cql", "label = x", "--title", "T"},
		{"page", "find", "--cql", "label = x", "--label", "l"},
		{"page", "find", "x", "--limit", "-1"},
		{"page", "recent", "extra"},
		{"page", "recent", "--limit", "-1"},
		{"page", "recent", "--limit", "abc"},
	} {
		ctWantUsageError(t, ctRunCLI(t, args...), "bad input", args)
	}
}

func TestSearchMoreStatusNamesTheTotal(t *testing.T) {
	r := ctRunCLI(t, "page", "find", "macro", "--limit", "2")
	if r.Stderr != "more: 7072 total; --limit 0\n" {
		t.Errorf("stderr %q", r.Stderr)
	}
}

func TestSearchGoldens(t *testing.T) {
	ctGolden(t, "page_find_json", "page", "find", "macro", "--json")
	ctGolden(t, "page_find_empty", "page", "find", "--space", "NOPE")
	ctGolden(t, "page_find_empty_json", "page", "find", "--space", "NOPE", "--json")
	ctGolden(t, "page_find_more", "page", "find", "macro", "--limit", "2")
	ctGolden(t, "page_find_more_json", "page", "find", "macro", "--limit", "2", "--json")
	ctGolden(t, "page_recent_json", "page", "recent", "--json")
	ctGolden(t, "page_recent_empty", "page", "recent", "--space", "NOPE")
	ctGolden(t, "page_recent_empty_json", "page", "recent", "--space", "NOPE", "--json")
	ctGolden(t, "page_recent_more", "page", "recent", "--limit", "1")
	ctGolden(t, "page_recent_more_json", "page", "recent", "--limit", "1", "--json")
	ctGolden(t, "page_recent_mine", "page", "recent", "--mine", "--limit", "3")
}

// The real v1 next (search-mine.json) has no /wiki prefix and carries next=true,
// start and cql; the request we send for page 2 has exactly cql, limit, cursor.
func TestRecentMineFollowsTheRealNext(t *testing.T) {
	r := ctRunCLI(t, "page", "recent", "--mine", "--limit", "3")
	if r.Code != 0 || len(ctLastRequests) != 2 {
		t.Fatalf("exit %d requests %v stderr %q", r.Code, ctLastRequests, r.Stderr)
	}
	u, err := url.Parse(strings.TrimPrefix(ctLastRequests[1], "GET "))
	if err != nil || u.Path != "/wiki/rest/api/search" {
		t.Fatalf("second request %s", ctLastRequests[1])
	}
	q := u.Query()
	if len(q) != 3 || q.Get("cql") != buildRecentCQL("", true) || q.Get("limit") != "1" || q.Get("cursor") != "Y3Vyc29yLTI=" {
		t.Errorf("second request query %v", q)
	}
	for _, k := range []string{"start", "next", "prev"} {
		if q.Has(k) {
			t.Errorf("second request carries %s", k)
		}
	}
	want := "id\tspace\ttitle\tupdated\n100012\tEX\tExample Page 5\t2026-12-14\n100013\tEX\tExample Page 6\t2026-12-14\n100014\tEX\tExample Page 7\t2026-12-13\n"
	if r.Stdout != want || r.Stderr != "more: 354 total; --limit 0\n" {
		t.Errorf("stdout %q stderr %q", r.Stdout, r.Stderr)
	}
}

func TestSearchMalformedCQLIsOneCleanLine(t *testing.T) {
	r := ctRunCLI(t, "page", "find", "--cql", "type = page AND (")
	want := "error: confluence: HTTP 400: Missing closing parenthesis near field (()\n"
	if r.Code != 1 || r.Stdout != "" || r.Stderr != want || r.Work != 1 {
		t.Errorf("exit %d work %d stdout %q stderr %q\nwant %q", r.Code, r.Work, r.Stdout, r.Stderr, want)
	}
}
