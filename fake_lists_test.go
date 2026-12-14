package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// Fake data for commit 4 (tree, comments, attachments, labels). REAL: the
// fixtures children-direct*, descendants, ancestors, comments-footer,
// comments-inline, users-bulk, attachments-list, labels-list. MADE UP, shaped
// after the v2 spec and marked as such where they appear:
//   - page 100031 and everything on it (a reply comment, inline comments with
//     resolutionStatus and properties, two labels, an author the server drops);
//   - the folder row under 100011;
//   - the ancestor titles and the GET /pages?id=... answer (spec only, never
//     probed: UNVERIFIED).
var ctSubPages = map[string]bool{
	"100001": true, "100003": true, "100005": true, "100007": true,
	"100009": true, "100011": true, "100031": true,
	"100061": true, "100065": true, "100004": true, // page move and delete
	"100033": true, // live doc (label tests)
}

const ctUnknownAuthor = "557058:00000000-0000-0000-0000-000000000002"

func ctResults(t *testing.T, fixture string) []json.RawMessage {
	t.Helper()
	var env struct {
		Results []json.RawMessage `json:"results"`
	}
	if err := json.Unmarshal(ctFixture(t, fixture), &env); err != nil {
		t.Fatal(err)
	}
	return env.Results
}

func ctRaw(s string) json.RawMessage { return json.RawMessage(s) }

// pageSub serves GET /pages/{id}/{sub} for the sub-resources of commit 4.
func (f *ctFake) pageSub(t *testing.T, w http.ResponseWriter, r *http.Request, id, sub string) {
	q := r.URL.Query()
	if !ctSubPages[id] {
		w.WriteHeader(404)
		w.Write(ctFixture(t, "error-404-v2.json"))
		return
	}
	var all []json.RawMessage
	size := 25
	switch sub {
	case "direct-children":
		switch id {
		case "100011":
			all = append(ctResults(t, "children-direct-next.json"),
				// MADE UP: a non-page child, shaped like the real rows
				ctRaw(`{"id":"100041","status":"current","title":"Example Folder","childPosition":5,"type":"folder"}`))
		case "100001":
			all = ctResults(t, "children-direct.json")
		case "100061": // synthetic (see the fixture): one child, so the "has children" case has data of its own
			all = ctResults(t, "synthetic-children-100061.json")
		}
	case "descendants":
		depth, err := strconv.Atoi(q.Get("depth"))
		if err != nil {
			t.Errorf("descendants without depth: %s", r.URL.RequestURI())
		}
		for _, raw := range ctResults(t, "descendants.json") {
			var d struct{ Depth int }
			json.Unmarshal(raw, &d)
			if id == "100001" && d.Depth <= depth {
				all = append(all, raw)
			}
		}
	case "ancestors":
		if id == "100003" {
			all = ctResults(t, "ancestors.json")
		}
		// synthetic, for the page move loop check: 100003 is above 100005 and above 100004
		if id == "100005" || id == "100004" {
			all = []json.RawMessage{ctRaw(`{"id":"100003","type":"page"}`)}
		}
		b, _ := json.Marshal(map[string]any{"results": append([]json.RawMessage{}, all...), "_links": map[string]string{}})
		w.Write(b)
		return
	case "footer-comments", "inline-comments":
		if q.Get("body-format") != "storage" {
			t.Errorf("comments without body-format=storage: %s", r.URL.RequestURI())
		}
		all = ctComments(t, id, sub)
	case "attachments":
		size = 50
		if id == "100005" {
			all = ctResults(t, "attachments-list.json")
			for _, row := range f.opts.attListExtra {
				all = append(all, ctRaw(row))
			}
		}
	case "labels":
		f.mu.Lock()
		names := f.labels[id]
		f.mu.Unlock()
		for i, n := range names { // MADE UP, after the v2 label schema (probe saw them in order of id)
			all = append(all, ctRaw(fmt.Sprintf(`{"id":"%d","name":%q,"prefix":"global"}`, 100051+i, n)))
		}
		if id == "100033" { // a personal label with the name of a global one: DELETE ?name= could hit either
			all = append(all, ctRaw(`{"id":"100097","name":"shared","prefix":"my"}`))
		}
		if id == "100061" { // a personal label next to the global ones: it must not count as present
			all = append(all, ctRaw(`{"id":"100098","name":"mine-only","prefix":"my"}`))
		}
	default:
		t.Errorf("unexpected page sub-resource %s", r.URL.RequestURI())
	}
	f.paged(w, r, "/wiki/api/v2/pages/"+id+"/"+sub, all, size)
}

func ctComments(t *testing.T, id, sub string) []json.RawMessage {
	switch {
	case id == "100003" && sub == "footer-comments":
		return ctResults(t, "comments-footer.json")
	case id == "100003":
		return ctResults(t, "comments-inline.json")
	case id != "100031":
		return nil
	case sub == "footer-comments":
		real := ctResults(t, "comments-footer.json")
		return append(real,
			// MADE UP: a reply (parentCommentId, not seen live) by an author users-bulk drops, two paragraphs
			ctRaw(`{"id":"100032","status":"current","title":"Re: Example Page 1","pageId":"100031","parentCommentId":"100018","version":{"number":1,"message":"","minorEdit":false,"authorId":"`+ctUnknownAuthor+`","createdAt":"2026-12-01T09:30:00.000Z","contributorIds":[]},"resolutionStatus":"open","body":{"storage":{"representation":"storage","value":"<p>Agreed.</p><p>Second paragraph with a \\ backslash.</p>"}},"_links":{"webui":"/spaces/EX/pages/100031/Example?focusedCommentId=100032"}}`),
			// MADE UP: a second comment by the first author (the lookup must send each author once)
			ctRaw(`{"id":"100033","status":"current","title":"Re: Example Page 1","pageId":"100031","version":{"number":1,"message":"","minorEdit":false,"authorId":"557058:00000000-0000-0000-0000-000000000001","createdAt":"2026-12-02T10:00:00.000Z","contributorIds":[]},"resolutionStatus":"open","body":{"storage":{"representation":"storage","value":"<p>Tab\there</p>"}},"_links":{"webui":"/spaces/EX/pages/100031/Example?focusedCommentId=100033"}}`))
	default: // inline-comments of 100031
		// MADE UP, after the v2 spec: resolutionStatus and properties were never seen live
		return []json.RawMessage{
			ctRaw(`{"id":"100034","status":"current","title":"Re: Example Page 1","pageId":"100031","version":{"number":1,"message":"","minorEdit":false,"authorId":"557058:00000000-0000-0000-0000-000000000001","createdAt":"2026-12-03T11:00:00.000Z","contributorIds":[]},"resolutionStatus":"resolved","properties":{"inline-marker-ref":"00000000-0000-4000-8000-0000000000aa","inline-original-selection":"selected text"},"body":{"storage":{"representation":"storage","value":"<p>Fix this.</p>"}},"_links":{"webui":"/spaces/EX/pages/100031/Example?focusedInlineCommentId=100034"}}`),
			ctRaw(`{"id":"100035","status":"current","title":"Re: Example Page 1","pageId":"100031","version":{"number":1,"message":"","minorEdit":false,"authorId":"` + ctUnknownAuthor + `","createdAt":"2026-12-04T12:00:00.000Z","contributorIds":[]},"resolutionStatus":"open","properties":{"inline-marker-ref":"00000000-0000-4000-8000-0000000000bb","inline-original-selection":"other text"},"body":{"storage":{"representation":"storage","value":"<p>Still open.</p>"}},"_links":{"webui":"/spaces/EX/pages/100031/Example?focusedInlineCommentId=100035"}}`),
		}
	}
}

// paged serves a slice of all as a v2 list: limit (default size) and an
// opaque cursor "o<offset>", with _links.next when more is left.
func (f *ctFake) paged(w http.ResponseWriter, r *http.Request, path string, all []json.RawMessage, size int) {
	q := r.URL.Query()
	limit := size
	if v := q.Get("limit"); v != "" {
		limit, _ = strconv.Atoi(v)
	}
	off := 0
	if c := q.Get("cursor"); c != "" {
		off, _ = strconv.Atoi(strings.TrimPrefix(c, "o"))
	}
	end := min(off+limit, len(all))
	links := map[string]string{"base": "https://example.atlassian.net/wiki"}
	if end < len(all) {
		links["next"] = fmt.Sprintf("%s?limit=%d&cursor=o%d", path, limit, end)
	}
	page := append([]json.RawMessage{}, all[min(off, len(all)):end]...)
	b, _ := json.Marshal(map[string]any{"results": page, "_links": links})
	w.Write(b)
}

// usersBulk serves POST /users-bulk: the real result for the account the
// fixture knows, nothing for any other id (the server drops unknown ids).
func (f *ctFake) usersBulk(t *testing.T, w http.ResponseWriter, r *http.Request, body []byte) {
	if r.Header.Get("Content-Type") != "application/json" {
		t.Errorf("users-bulk Content-Type %q", r.Header.Get("Content-Type"))
	}
	if f.opts.usersBulkFails {
		w.WriteHeader(500)
		w.Write([]byte(`{"message":"boom"}`))
		return
	}
	var in struct {
		AccountIDs []string `json:"accountIds"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		t.Errorf("users-bulk body %q: %v", body, err)
	}
	want := map[string]bool{}
	for _, id := range in.AccountIDs {
		want[id] = true
	}
	var kept []json.RawMessage
	for _, raw := range ctResults(t, "users-bulk.json") {
		var u struct{ AccountID string }
		json.Unmarshal(raw, &u)
		if want[u.AccountID] {
			kept = append(kept, raw)
		}
	}
	b, _ := json.Marshal(map[string]any{"results": append([]json.RawMessage{}, kept...), "_links": map[string]string{}})
	w.Write(b)
}

// pagesByID serves GET /pages?id=a,b,c&limit=n for the ancestor titles. This
// request comes from the v2 spec and was NOT verified by the probe (UNVERIFIED);
// the titles are made up. The answer is in reverse order on purpose: the
// command must match titles by id, not by position.
func (f *ctFake) pagesByID(t *testing.T, w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if f.opts.titlesFail {
		w.WriteHeader(500)
		w.Write([]byte(`{"message":"boom"}`))
		return
	}
	titles := map[string]string{"100011": "Example Home", "100017": "Example Section", "100001": "Example Tree Page"}
	ids := strings.Split(q.Get("id"), ",")
	if q.Get("limit") != strconv.Itoa(len(ids)) {
		t.Errorf("title lookup limit=%q for %d ids", q.Get("limit"), len(ids))
	}
	var res []map[string]string
	for i := len(ids) - 1; i >= 0; i-- {
		if title, ok := titles[ids[i]]; ok {
			res = append(res, map[string]string{"id": ids[i], "title": title, "status": "current"})
		}
	}
	b, _ := json.Marshal(map[string]any{"results": res, "_links": map[string]string{}})
	w.Write(b)
}

// createComment serves POST /wiki/api/v2/footer-comments: the real 201, or under
// opts.commentErr one of the real refusals.
func (f *ctFake) createComment(t *testing.T, w http.ResponseWriter, body []byte) {
	refusals := map[string]struct {
		status  int
		fixture string
	}{
		"trashed":   {404, "comment-create-trashed-404.json"},
		"missing":   {404, "comment-create-missing-404.json"},
		"malformed": {400, "comment-create-malformed-400.json"},
		"empty":     {400, "comment-create-empty-400.json"},
	}
	if e, ok := refusals[f.opts.commentErr]; ok {
		w.WriteHeader(e.status)
		w.Write(ctFixture(t, e.fixture))
		return
	}
	// the answer names the page it was asked for: pageId and the webui path of the
	// fixture (page 100070) are rewritten to the requested pageId
	var in struct {
		PageID string `json:"pageId"`
	}
	if err := json.Unmarshal(body, &in); err != nil || in.PageID == "" {
		t.Errorf("footer-comments POST body %q: %v", body, err)
	}
	w.WriteHeader(201)
	w.Write(bytes.ReplaceAll(ctFixture(t, "comment-create.json"), []byte("100070"), []byte(in.PageID)))
}

// labelWrite serves POST (body: [{"prefix","name"}]) and DELETE ?name= on
// /wiki/rest/api/content/{id}/label with the real answers, keeping the labels of
// each page so a later GET shows them.
func (f *ctFake) labelWrite(t *testing.T, w http.ResponseWriter, r *http.Request, body []byte) {
	id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/wiki/rest/api/content/"), "/label")
	refusals := map[string]struct {
		status  int
		fixture string
	}{
		"colon":   {400, "label-add-colon-400.json"},
		"empty":   {400, "label-add-empty-400.json"},
		"trashed": {404, "label-add-trashed-404.json"},
	}
	if r.Method == "POST" {
		if e, ok := refusals[f.opts.labelErr]; ok {
			w.WriteHeader(e.status)
			w.Write(ctFixture(t, e.fixture))
			return
		}
		var in []struct{ Prefix, Name string }
		if err := json.Unmarshal(body, &in); err != nil {
			t.Errorf("label POST body %q: %v", body, err)
		}
		f.mu.Lock()
		for _, l := range in {
			if l.Prefix != "global" {
				t.Errorf("label prefix %q, want global", l.Prefix)
			}
			if !ctHasString(f.labels[id], l.Name) {
				f.labels[id] = append(f.labels[id], l.Name)
			}
		}
		names := f.labels[id]
		f.mu.Unlock()
		var res []map[string]string
		for i, n := range names {
			res = append(res, map[string]string{"prefix": "global", "name": n, "id": fmt.Sprint(100051 + i), "label": n})
		}
		b, _ := json.Marshal(map[string]any{"results": res, "start": 0, "limit": 200, "size": len(res)})
		w.Write(b)
		return
	}
	name := r.URL.Query().Get("name")
	if name != "" && name == f.opts.labelDeleteFails {
		w.WriteHeader(500)
		w.Write([]byte(`{"message":"boom"}`))
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.opts.labelRace {
		w.WriteHeader(404)
		w.Write(ctFixture(t, "label-remove-absent-404.json"))
		return
	}
	for i, n := range f.labels[id] {
		if n == name {
			f.labels[id] = append(append([]string{}, f.labels[id][:i]...), f.labels[id][i+1:]...)
			w.WriteHeader(204)
			return
		}
	}
	w.WriteHeader(404)
	w.Write(ctFixture(t, "label-remove-absent-404.json"))
}

func ctHasString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
