package client_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/paulochang/confluence-cli/internal/client"
)

// Envelope shape confirmed by the 2026-12-14 probe (see testdata/confluence/
// pages-list.json and docs/confluence-probe-2026-12-14.md): relative
// _links.next that keeps the original query and adds an opaque cursor, and
// string ids. The numbers of items per page and the cursor values in these
// fakes are made up; the real API's cursors are opaque base64.

// pagedFake serves total items {"id":"<n>"} from path. The page size is
// `limit` or def; the cursor is the next offset (as text). nextHost, when set,
// prefixes `next` (an absolute, possibly foreign URL).
func pagedFake(t *testing.T, total, def int, nextHost string) (*httptest.Server, *hostLog) {
	t.Helper()
	srv, log := fakeHost(t, func(r rec, w http.ResponseWriter) {
		q, _ := url.ParseQuery(r.Query)
		size := def
		if v := q.Get("limit"); v != "" {
			size, _ = strconv.Atoi(v)
		}
		off := 0
		if v := q.Get("cursor"); v != "" {
			off, _ = strconv.Atoi(v)
		}
		end := min(off+size, total)
		items := []map[string]string{}
		for i := off; i < end; i++ {
			items = append(items, map[string]string{"id": strconv.Itoa(i)})
		}
		env := map[string]any{"results": items, "_links": map[string]string{"base": "https://example.atlassian.net/wiki"}}
		if end < total {
			q.Set("cursor", strconv.Itoa(end))
			env["_links"] = map[string]string{"next": nextHost + r.Path + "?" + q.Encode(), "base": "https://example.atlassian.net/wiki"}
		}
		json.NewEncoder(w).Encode(env)
	})
	return srv, log
}

func queries(l *hostLog) []url.Values {
	var out []url.Values
	for _, r := range l.reqs {
		q, _ := url.ParseQuery(r.Query)
		out = append(out, q)
	}
	return out
}

func ids(p *client.Page) string {
	var s []string
	for _, r := range p.Results {
		var o struct{ ID string }
		json.Unmarshal(r, &o)
		s = append(s, o.ID)
	}
	if len(s) > 6 {
		s = append(s[:3], append([]string{"..."}, s[len(s)-2:]...)...)
	}
	return strings.Join(s, ",")
}

func TestListLimitSemantics(t *testing.T) {
	const def = 25
	for name, tc := range map[string]struct {
		total, limit int
		wantLimits   []string // the `limit` param of each request ("" = none)
		wantCount    int
		wantMore     bool
	}{
		"equal to page size: API default, no param": {60, 25, []string{""}, 25, true},
		"below page size":                      {60, 10, []string{"10"}, 10, true},
		"above page size, one request":         {60, 40, []string{"40"}, 40, true},
		"above, exact end":                     {40, 40, []string{"40"}, 40, false},
		"above 250 is split":                   {700, 300, []string{"250", "50"}, 300, true},
		"above total":                          {30, 100, []string{"100"}, 30, false},
		"zero: all, 250 per request":           {600, 0, []string{"250", "250", "250"}, 600, false},
		"zero: all, fits one request":          {60, 0, []string{"250"}, 60, false},
		"zero on empty":                        {0, 0, []string{"250"}, 0, false},
		"equal to page size, exactly one page": {25, 25, []string{""}, 25, false},
	} {
		t.Run(name, func(t *testing.T) {
			site, log := pagedFake(t, tc.total, def, "")
			p, err := newClient(t, site.URL).List("/wiki/api/v2/pages", url.Values{"space-id": {"7"}}, tc.limit, def)
			if err != nil {
				t.Fatal(err)
			}
			if len(p.Results) != tc.wantCount || p.More != tc.wantMore || p.Requests != len(tc.wantLimits) {
				t.Errorf("count %d more %v requests %d (%s)", len(p.Results), p.More, p.Requests, ids(p))
			}
			for i, q := range queries(log) {
				if i < len(tc.wantLimits) && q.Get("limit") != tc.wantLimits[i] {
					t.Errorf("request %d: limit %q, want %q", i, q.Get("limit"), tc.wantLimits[i])
				}
				if q.Get("space-id") != "7" {
					t.Errorf("request %d lost the original query: %v", i, q)
				}
				if (i == 0) != (q.Get("cursor") == "") {
					t.Errorf("request %d cursor %q", i, q.Get("cursor"))
				}
			}
		})
	}
}

func TestListOverridesTheCallersLimitAndCursor(t *testing.T) {
	site, log := pagedFake(t, 60, 25, "")
	_, err := newClient(t, site.URL).List("/wiki/api/v2/pages", url.Values{"limit": {"99"}, "cursor": {"7"}}, 25, 25)
	if err != nil {
		t.Fatal(err)
	}
	if q := queries(log)[0]; q.Get("limit") != "" || q.Get("cursor") != "" {
		t.Errorf("query %v", q)
	}
}

func TestListTrimsAServerThatSendsTooMuch(t *testing.T) {
	// asks for 10, the server ignores `limit` and sends 25
	site, _ := fakeHost(t, func(r rec, w http.ResponseWriter) {
		var items []map[string]string
		for i := 0; i < 25; i++ {
			items = append(items, map[string]string{"id": strconv.Itoa(i)})
		}
		json.NewEncoder(w).Encode(map[string]any{"results": items})
	})
	p, err := newClient(t, site.URL).List("/wiki/api/v2/pages", nil, 10, 25)
	if err != nil || len(p.Results) != 10 || !p.More {
		t.Errorf("%v count %d more %v", err, len(p.Results), p != nil && p.More)
	}
}

func TestListRequestCap(t *testing.T) {
	// a server that always has a next page
	site, log := fakeHost(t, func(r rec, w http.ResponseWriter) {
		q, _ := url.ParseQuery(r.Query)
		n, _ := strconv.Atoi(q.Get("cursor"))
		fmt.Fprintf(w, `{"results":[{"id":"%d"}],"_links":{"next":"/wiki/api/v2/pages?cursor=%d"}}`, n, n+1)
	})
	p, err := newClient(t, site.URL).List("/wiki/api/v2/pages", nil, 0, 25)
	if err != nil {
		t.Fatal(err)
	}
	if log.n() != client.MaxRequests || client.MaxRequests != 200 || p.Requests != 200 || len(p.Results) != 200 || !p.More {
		t.Errorf("requests %d (%d) results %d more %v", log.n(), p.Requests, len(p.Results), p.More)
	}
	// exactly 200 pages with the last one final: not capped, no more
	site2, log2 := fakeHost(t, func(r rec, w http.ResponseWriter) {
		q, _ := url.ParseQuery(r.Query)
		n, _ := strconv.Atoi(q.Get("cursor"))
		if n < 199 {
			fmt.Fprintf(w, `{"results":[{"id":"%d"}],"_links":{"next":"/wiki/api/v2/pages?cursor=%d"}}`, n, n+1)
			return
		}
		fmt.Fprintf(w, `{"results":[{"id":"%d"}]}`, n)
	})
	p, err = newClient(t, site2.URL).List("/wiki/api/v2/pages", nil, 0, 25)
	if err != nil || log2.n() != 200 || p.More || len(p.Results) != 200 {
		t.Errorf("%v requests %d more %v", err, log2.n(), p != nil && p.More)
	}
}

func TestListFollowsOnlyTheCursorOfNext(t *testing.T) {
	foreign, foreignLog := fakeHost(t, func(r rec, w http.ResponseWriter) { io.WriteString(w, `{"results":[{"id":"evil"}]}`) })
	for name, next := range map[string]string{
		"absolute foreign":       foreign.URL + "/wiki/api/v2/pages?cursor=c2",
		"scheme-relative":        "//" + strings.TrimPrefix(foreign.URL, "http://") + "/wiki/api/v2/pages?cursor=c2",
		"foreign with userinfo":  "http://u:p@" + strings.TrimPrefix(foreign.URL, "http://") + "/wiki/api/v2/pages?cursor=c2",
		"other path, same site":  "/wiki/api/v2/admin?cursor=c2&extra=1",
		"other path with dotdot": "/wiki/api/v2/../../rest/api/user?cursor=c2",
		"relative as in probe":   "/wiki/api/v2/pages?space-id=7&limit=2&cursor=c2",
	} {
		t.Run(name, func(t *testing.T) {
			n := 0
			site, siteLog := fakeHost(t, func(r rec, w http.ResponseWriter) {
				n++
				if n == 1 {
					fmt.Fprintf(w, `{"results":[{"id":"1"}],"_links":{"next":%q}}`, next)
					return
				}
				io.WriteString(w, `{"results":[{"id":"2"}]}`)
			})
			p, err := newClient(t, site.URL).List("/wiki/api/v2/pages", url.Values{"space-id": {"7"}}, 0, 25)
			if err != nil || len(p.Results) != 2 {
				t.Fatalf("%v %v", p, err)
			}
			if foreignLog.n() != 0 {
				t.Fatalf("foreign host got %v", foreignLog.paths())
			}
			second := siteLog.reqs[1]
			q, _ := url.ParseQuery(second.Query)
			if second.Path != "/wiki/api/v2/pages" || q.Get("cursor") != "c2" || q.Get("space-id") != "7" || q.Get("extra") != "" {
				t.Errorf("second request %s ?%s", second.Path, second.Query)
			}
		})
	}
}

func TestListRejectsBadNext(t *testing.T) {
	for name, tc := range map[string]struct{ body, want string }{
		"no cursor":    {`{"results":[],"_links":{"next":"/wiki/api/v2/pages?start=25"}}`, "without a cursor"},
		"loop":         {`{"results":[{"id":"1"}],"_links":{"next":"/wiki/api/v2/pages?cursor=same"}}`, "paging loop"},
		"no results":   {`{"_links":{}}`, "no results array"},
		"not an array": {`{"results":{"a":1}}`, "not JSON"},
	} {
		t.Run(name, func(t *testing.T) {
			site, _ := fakeHost(t, func(r rec, w http.ResponseWriter) { io.WriteString(w, tc.body) })
			_, err := newClient(t, site.URL).List("/wiki/api/v2/pages", nil, 0, 25)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v", err)
			}
		})
	}
	if _, err := (&client.Client{}).List("/wiki/api/v2/pages", nil, -1, 25); err == nil {
		t.Error("negative limit accepted")
	}
}

func TestListErrorStopsPaging(t *testing.T) {
	n := 0
	site, log := fakeHost(t, func(r rec, w http.ResponseWriter) {
		n++
		if n == 1 {
			io.WriteString(w, `{"results":[{"id":"1"}],"_links":{"next":"/wiki/api/v2/pages?cursor=c2"}}`)
			return
		}
		w.WriteHeader(404)
		io.WriteString(w, fixture(t, "error-404-v2.json"))
	})
	if _, err := newClient(t, site.URL).List("/wiki/api/v2/pages", nil, 0, 25); err == nil || !strings.Contains(err.Error(), "HTTP 404") || log.n() != 2 {
		t.Errorf("err %v requests %d", err, log.n())
	}
}

// The recorded real responses (sanitised) decode and page as the fake does.
func TestListWithProbeFixtures(t *testing.T) {
	for _, name := range []string{"pages-list.json", "spaces-list.json"} {
		t.Run(name, func(t *testing.T) {
			first := fixture(t, name)
			n := 0
			site, log := fakeHost(t, func(r rec, w http.ResponseWriter) {
				n++
				if n == 1 {
					io.WriteString(w, first)
					return
				}
				io.WriteString(w, `{"results":[{"id":"last"}],"_links":{"base":"https://example.atlassian.net/wiki"}}`)
			})
			path := "/wiki/api/v2/" + strings.TrimSuffix(name, "-list.json") + "s"
			path = strings.Replace(path, "pagess", "pages", 1)
			p, err := newClient(t, site.URL).List(path, nil, 0, 25)
			if err != nil || len(p.Results) != 3 || p.More {
				t.Fatalf("%v %v", p, err)
			}
			var first0 struct {
				ID      string `json:"id"`
				SpaceID string `json:"spaceId"`
			}
			json.Unmarshal(p.Results[0], &first0) // ids are strings
			if first0.ID == "" {
				t.Errorf("id not a string: %s", p.Results[0])
			}
			q, _ := url.ParseQuery(log.reqs[1].Query)
			if q.Get("cursor") != "Y3Vyc29yLTE=" || q.Get("limit") != "250" {
				t.Errorf("second query %v", q)
			}
		})
	}
}

func TestPageURL(t *testing.T) {
	// webui is relative to <site>/wiki, not to the site root (probe 2026-12-14)
	for _, tc := range [][3]string{
		{"https://x.atlassian.net", "/spaces/KEY/pages/1/Title+Slug", "https://x.atlassian.net/wiki/spaces/KEY/pages/1/Title+Slug"},
		{"https://x.atlassian.net/", "/spaces/KEY", "https://x.atlassian.net/wiki/spaces/KEY"},
		{"https://x.atlassian.net", "", ""},
	} {
		if got := client.PageURL(tc[0], tc[1]); got != tc[2] {
			t.Errorf("PageURL(%q, %q) = %q", tc[0], tc[1], got)
		}
	}
}

// v1 search (probe 2026-12-14): next is /rest/api/search?next=true&cursor=...
// with NO /wiki prefix, and the sanitised fixture also shows cql and start in
// it. Only the cursor is used; the request stays on our path, with our query.
func TestListFollowsAV1SearchNextOnOurOwnPath(t *testing.T) {
	site, log := fakeHost(t, func(r rec, w http.ResponseWriter) {
		q, _ := url.ParseQuery(r.Query)
		if q.Get("cursor") == "" {
			io.WriteString(w, `{"results":[{"id":"1"},{"id":"2"}],"totalSize":3,"_links":{"next":"/rest/api/search?next=true&cursor=C1&limit=2&start=2&cql=type%3Dother","base":"https://elsewhere.example/wiki"}}`)
			return
		}
		io.WriteString(w, `{"results":[{"id":"3"}],"totalSize":3,"_links":{}}`)
	})
	p, err := newClient(t, site.URL).List("/wiki/rest/api/search", url.Values{"cql": {"type = page"}}, 0, 25)
	if err != nil {
		t.Fatal(err)
	}
	if ids(p) != "1,2,3" || p.More {
		t.Errorf("ids %s more %v", ids(p), p.More)
	}
	qs := queries(log)
	for i, q := range qs {
		if q.Get("cql") != "type = page" || q.Get("start") != "" || q.Get("next") != "" {
			t.Errorf("request %d query %v: not our own cql / carries next-link params", i, q)
		}
	}
	if got := strings.Join(log.paths(), ","); got != "GET /wiki/rest/api/search,GET /wiki/rest/api/search" || qs[1].Get("cursor") != "C1" {
		t.Errorf("paths %s cursor %q", got, qs[1].Get("cursor"))
	}
}

func TestListReportsTheServersTotal(t *testing.T) {
	site, _ := fakeHost(t, func(r rec, w http.ResponseWriter) {
		io.WriteString(w, `{"results":[{"id":"1"},{"id":"2"}],"totalSize":7072,"_links":{"next":"/rest/api/search?cursor=C1"}}`)
	})
	p, err := newClient(t, site.URL).List("/wiki/rest/api/search", nil, 2, 25)
	if err != nil || p.Total != 7072 || !p.More {
		t.Errorf("%v total %d more %v", err, p.Total, p.More)
	}
}
