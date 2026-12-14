package main

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Fake data for attachment upload. REAL: the answers (attachment-upload*.json,
// the 404 and 415 bodies) and page 100005's list (attachments-list.json). MADE
// UP: the a.txt row on page 100005 (aRow), every local file, and the media host.

const aRow = `{"id":"att100110","title":"a.txt","fileSize":10,"pageId":"100005","mediaType":"text/plain","version":{"number":1}}`

const t31q = `"Example Page 31"`

// ctTmp writes a file in a fresh directory and returns its path.
func ctTmp(t *testing.T, name string, content []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, content, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func ctUp(t *testing.T, opts ctOpts, args ...string) ctResult {
	t.Helper()
	return ctRunFull(t, opts, ctGoodToken, append([]string{"attachment", "upload"}, args...)...)
}

func TestUploadNewNameDryRunSendsNoWrite(t *testing.T) {
	f := ctTmp(t, "a.txt", []byte("hello one\n"))
	r := ctUp(t, ctOpts{}, "100061", f)
	want := `would upload a.txt (10 bytes, text/plain) as a new attachment to page 100061 ` + t31q + "\n"
	if r.Code != 0 || r.Writes != 0 || r.Stdout != want || r.Stderr != dryHint || len(ctLastUploads) != 0 {
		t.Fatalf("%+v", r)
	}
	if !hasReq("GET /wiki/api/v2/pages/100061") || !hasReq("GET /wiki/api/v2/pages/100061/attachments?limit=250") {
		t.Errorf("requests: %s", lastReqs())
	}
	r = ctUp(t, ctOpts{}, "100061", f, "-n", "--json")
	j := `{"dryRun":true,"id":"100061","mediaType":"text/plain","name":"a.txt","replace":false,"size":10,"title":"Example Page 31","type":"page","url":"` + movedURL31 + `"}` + "\n"
	if r.Code != 0 || r.Writes != 0 || r.Stdout != j {
		t.Errorf("%+v", r)
	}
}

func TestUploadApplySendsOneExactPut(t *testing.T) {
	content := []byte("hello one\n")
	f := ctTmp(t, "a.txt", content)
	r := ctUp(t, ctOpts{}, "100061", f, "--apply")
	if r.Code != 0 || r.Writes != 1 || r.Stderr != "" ||
		r.Stdout != `uploaded a.txt v1 (att100110, 10 bytes, text/plain) to page 100061 `+t31q+"\n" {
		t.Fatalf("%+v", r)
	}
	if len(ctLastUploads) != 1 {
		t.Fatalf("uploads: %d", len(ctLastUploads))
	}
	u := ctLastUploads[0]
	if u.Method != "PUT" || u.Path != "/wiki/rest/api/content/100061/child/attachment" {
		t.Errorf("%s %s", u.Method, u.Path)
	}
	if got := u.Header.Get("X-Atlassian-Token"); got != "no-check" {
		t.Errorf("X-Atlassian-Token %q", got)
	}
	if u.Header.Get("Authorization") == "" || u.ContentLen != int64(u.BodyLen) || u.ContentLen == 0 {
		t.Errorf("auth %q, Content-Length %d, body %d: want a known length equal to the body", u.Header.Get("Authorization"), u.ContentLen, u.BodyLen)
	}
	if strings.Join(u.Parts, ",") != "file" || u.FileName != "a.txt" || u.FileType != "text/plain" || !bytes.Equal(u.FileBytes, content) {
		t.Errorf("parts %v, filename %q, type %q, bytes %q", u.Parts, u.FileName, u.FileType, u.FileBytes)
	}
	if len(u.Fields) != 0 {
		t.Errorf("comment and minorEdit must be absent without their flags: %v", u.Fields)
	}
	// the flags add the fields
	r = ctUp(t, ctOpts{}, "100061", f, "--apply", "--message", "probe note", "--minor")
	u = ctLastUploads[0]
	if r.Code != 0 || u.Fields["comment"] != "probe note" || u.Fields["minorEdit"] != "true" || strings.Join(u.Parts, ",") != "comment,minorEdit,file" {
		t.Errorf("%+v fields %v parts %v", r, u.Fields, u.Parts)
	}
	r = ctUp(t, ctOpts{}, "100061", f, "--apply", "--minor")
	if u = ctLastUploads[0]; len(u.Fields) != 1 || u.Fields["minorEdit"] != "true" {
		t.Errorf("--minor alone: %v", u.Fields)
	}
	// --json
	r = ctUp(t, ctOpts{}, "100061", f, "--apply", "--json")
	j := `{"attachmentId":"att100110","id":"100061","mediaType":"text/plain","name":"a.txt","replace":false,"size":10,"title":"Example Page 31","type":"page","url":"` + movedURL31 + `","version":1}` + "\n"
	if r.Code != 0 || r.Stdout != j {
		t.Errorf("json: %q", r.Stdout)
	}
}

func TestUploadBinaryEmptyAndSubdirectory(t *testing.T) {
	all := make([]byte, 256)
	for i := range all {
		all[i] = byte(i)
	}
	// a file in a subdirectory goes up under its base name; no known extension: octet-stream
	f := ctTmp(t, "sub/dir/blob.zzunknown", all)
	r := ctUp(t, ctOpts{}, "100061", f, "--apply")
	u := ctLastUploads[0]
	if r.Code != 0 || u.FileName != "blob.zzunknown" || u.FileType != "application/octet-stream" || !bytes.Equal(u.FileBytes, all) {
		t.Fatalf("%+v: filename %q type %q, %d bytes", r, u.FileName, u.FileType, len(u.FileBytes))
	}
	// an empty file is allowed
	f = ctTmp(t, "empty.txt", nil)
	r = ctUp(t, ctOpts{}, "100061", f)
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "would upload empty.txt (0 bytes, text/plain) as a new attachment") {
		t.Errorf("%+v", r)
	}
	r = ctUp(t, ctOpts{}, "100061", f, "--apply")
	if u = ctLastUploads[0]; r.Code != 0 || r.Writes != 1 || len(u.FileBytes) != 0 || u.ContentLen != int64(u.BodyLen) {
		t.Errorf("%+v: %d bytes, length %d vs %d", r, len(u.FileBytes), u.ContentLen, u.BodyLen)
	}
	// a name with spaces, non-ASCII and a quote survives in the part header
	f = ctTmp(t, `my "ä" file.png`, []byte("x"))
	r = ctUp(t, ctOpts{}, "100061", f, "--apply")
	if u = ctLastUploads[0]; u.FileName != `my "ä" file.png` || u.FileType != "image/png" {
		t.Errorf("filename %q type %q", u.FileName, u.FileType)
	}
}

func TestUploadExistingNameNeedsReplace(t *testing.T) {
	opts := ctOpts{}
	// the name matches case-insensitively: EXAMPLE-1.PNG is example-1.png (att100019, v1)
	f := ctTmp(t, "EXAMPLE-1.PNG", []byte("whatever"))
	for _, extra := range [][]string{nil, {"--apply"}, {"--json"}} {
		r := ctUp(t, opts, append([]string{"100005", f}, extra...)...)
		want := "error: example-1.png already exists on page 100005 (att100019 v1); add --replace to upload version 2\n"
		if r.Code != 1 || r.Writes != 0 || r.Stdout != "" || r.Stderr != want || len(ctLastUploads) != 0 {
			t.Errorf("%v: %+v", extra, r)
		}
	}
}

func replaceOpts(t *testing.T, remote []byte) ctOpts {
	m := ctNewMedia(t, func(w http.ResponseWriter, r *http.Request, id string) {
		if id != "att100110" {
			t.Errorf("media host asked for %s", id)
		}
		w.Header().Set("Content-Type", "text/plain")
		w.Write(remote)
	})
	return ctOpts{attListExtra: []string{aRow}, download: ctRedirectTo(m.srv.URL)}
}

func TestUploadReplaceIdenticalBytesIsNothingToDo(t *testing.T) {
	f := ctTmp(t, "A.TXT", []byte("hello one\n")) // case differs from the remote a.txt
	for _, extra := range [][]string{nil, {"--apply"}} {
		opts := replaceOpts(t, []byte("hello one\n"))
		r := ctUp(t, opts, append([]string{"100005", f, "--replace"}, extra...)...)
		if r.Code != 0 || r.Writes != 0 || r.Stdout != "" || r.Stderr != "nothing to do: a.txt on page 100005 already has this content\n" || len(ctLastUploads) != 0 {
			t.Errorf("%v: %+v", extra, r)
		}
		if !hasReq("GET /wiki/rest/api/content/100005/child/attachment/att100110/download") {
			t.Errorf("no download: %s", lastReqs())
		}
	}
	opts := replaceOpts(t, []byte("hello one\n"))
	r := ctUp(t, opts, "100005", f, "--replace", "--json")
	if r.Stdout != `{"attachmentId":"att100110","id":"100005","nothingToDo":true,"reason":"a.txt on page 100005 already has this content"}`+"\n" {
		t.Errorf("json %q", r.Stdout)
	}
}

func TestUploadDownloadFollowsTheMediaHostRule(t *testing.T) {
	m := ctNewMedia(t, func(w http.ResponseWriter, r *http.Request, id string) { w.Write([]byte("hello one\n")) })
	opts := ctOpts{attListExtra: []string{aRow}, download: ctRedirectTo(m.srv.URL)}
	f := ctTmp(t, "a.txt", []byte("hello one\n"))
	r := ctUp(t, opts, "100005", f, "--replace")
	if r.Code != 0 || r.Writes != 0 {
		t.Fatalf("%+v", r)
	}
	got := m.all()
	if len(got) != 1 {
		t.Fatalf("media host saw %d requests, want 1", len(got))
	}
	for _, h := range []string{"Authorization", "Cookie", "Proxy-Authorization"} {
		if v := got[0].Header.Get(h); v != "" {
			t.Errorf("media host got %s: %q", h, v)
		}
	}
	if strings.Contains(r.Stdout+r.Stderr, ctSecret) {
		t.Errorf("the signed query leaked: %q %q", r.Stdout, r.Stderr)
	}
}

func TestUploadReplaceSameSizeDifferentBytesUploadsANewVersion(t *testing.T) {
	f := ctTmp(t, "a.txt", []byte("hello two\n")) // 10 bytes like the remote
	opts := replaceOpts(t, []byte("hello one\n"))
	r := ctUp(t, opts, "100005", f, "--replace")
	if r.Code != 0 || r.Writes != 0 || !strings.HasPrefix(r.Stdout, "would upload version 2 of a.txt (att100110, 10 bytes, text/plain) to page 100005 ") {
		t.Fatalf("%+v", r)
	}
	opts = replaceOpts(t, []byte("hello one\n"))
	r = ctUp(t, opts, "100005", f, "--replace", "--apply", "--message", "fix")
	if r.Code != 0 || r.Writes != 1 || !strings.HasPrefix(r.Stdout, "uploaded a.txt v2 (att100110, 21 bytes, text/plain) to page 100005 ") || !strings.HasSuffix(r.Stdout, " (new version)\n") {
		t.Fatalf("%+v", r)
	}
	if u := ctLastUploads[0]; u.Path != "/wiki/rest/api/content/100005/child/attachment" || u.FileName != "a.txt" || string(u.FileBytes) != "hello two\n" || u.Fields["comment"] != "fix" {
		t.Errorf("%+v", u)
	}
	r = ctUp(t, replaceOpts(t, []byte("hello one\n")), "100005", f, "--replace", "--apply", "--json")
	if !strings.Contains(r.Stdout, `"replace":true`) || !strings.Contains(r.Stdout, `"version":2`) || !strings.Contains(r.Stdout, `"attachmentId":"att100110"`) {
		t.Errorf("json %q", r.Stdout)
	}
}

func TestUploadReplaceDifferentSizeDoesNotDownload(t *testing.T) {
	// opts.download is nil: the fake fails the test if a download is asked for
	f := ctTmp(t, "a.txt", []byte("a longer body than ten bytes\n"))
	r := ctUp(t, ctOpts{attListExtra: []string{aRow}}, "100005", f, "--replace")
	if r.Code != 0 || r.Writes != 0 || !strings.HasPrefix(r.Stdout, "would upload version 2 of a.txt (att100110, 29 bytes, text/plain) to page 100005 ") {
		t.Fatalf("%+v", r)
	}
	for _, q := range ctLastRequests {
		if strings.Contains(q, "/download") {
			t.Errorf("downloaded: %s", q)
		}
	}
	r = ctUp(t, ctOpts{attListExtra: []string{aRow}}, "100005", f, "--replace", "--apply")
	if r.Code != 0 || r.Writes != 1 || len(ctLastUploads) != 1 {
		t.Errorf("%+v", r)
	}
}

func TestUploadLocalAndModeErrorsAreUsageErrorsWithoutRequests(t *testing.T) {
	f := ctTmp(t, "a.txt", []byte("x"))
	dir := t.TempDir()
	cases := map[string][]string{
		"missing file":  {"100061", filepath.Join(dir, "none.txt")},
		"a directory":   {"100061", dir},
		"stdin":         {"100061", "-"},
		"foreign host":  {"https://other.example.org/wiki/spaces/EX/pages/100061", f},
		"tiny link":     {"https://example.atlassian.net/wiki/x/AAAA", f},
		"-n and apply":  {"100061", f, "-n", "--apply"},
		"bare title":    {"Some Title", f},
		"unknown flag":  {"100061", f, "--nope"},
		"missing PAGE":  {f},
		"extra operand": {"100061", f, "x"},
	}
	for name, args := range cases {
		r := ctUp(t, ctOpts{}, args...)
		if r.Code != 2 || r.Work != 0 || r.Stdout != "" || !strings.HasPrefix(r.Stderr, "error: ") {
			t.Errorf("%s: %+v", name, r)
		}
	}
}

func TestUploadTrashedPageIsRefused(t *testing.T) {
	f := ctTmp(t, "a.txt", []byte("x"))
	for _, extra := range [][]string{nil, {"--apply"}} {
		r := ctUp(t, ctOpts{}, append([]string{"100032", f}, extra...)...)
		if r.Code != 1 || r.Writes != 0 || r.Stderr != "error: page 100032 is in the trash: nothing was uploaded\n" {
			t.Errorf("%v: %+v", extra, r)
		}
	}
}

func TestUploadLiveDoc(t *testing.T) {
	f := ctTmp(t, "a.txt", []byte("hello one\n"))
	r := ctUp(t, ctOpts{}, "100033", f, "--apply")
	if r.Code != 0 || r.Writes != 1 || r.Stdout != `uploaded a.txt v1 (att100110, 10 bytes, text/plain) to live 100033 "Example Page 21"`+"\n" {
		t.Errorf("%+v", r)
	}
}

func TestUploadErrorsAreOneCleanLine(t *testing.T) {
	f := ctTmp(t, "a.txt", []byte("x"))
	cases := map[string]string{
		"trashed": "error: upload refused: page 100061 is in the trash\n",
		"missing": "error: upload refused: page 100061 does not exist or is not visible to this account\n",
		"nofile":  "error: upload refused: the server did not accept the upload body (org.springframework.web.HttpMediaTypeNotSupportedException: Content type '' not supported)\n",
		"post":    "error: upload refused: Cannot add a new attachment with same file name as an existing attachment: a.txt\n",
	}
	for e, want := range cases {
		r := ctUp(t, ctOpts{uploadErr: e}, "100061", f, "--apply")
		if r.Code != 1 || r.Writes != 1 || r.Stdout != "" || r.Stderr != want {
			t.Errorf("%s: %+v", e, r)
		}
	}
}

func TestUploadWritesAreNeverRetried(t *testing.T) {
	f := ctTmp(t, "a.txt", []byte("x"))
	r := ctUp(t, ctOpts{uploadErr: "boom"}, "100061", f, "--apply")
	if r.Code != 1 || r.Writes != 1 || len(ctLastUploads) != 1 || !strings.Contains(r.Stderr, "HTTP 503") {
		t.Errorf("%+v", r)
	}
}

func TestUploadRedirectIsNotFollowed(t *testing.T) {
	m := ctNewMedia(t, func(w http.ResponseWriter, r *http.Request, id string) { w.Write([]byte("x")) })
	f := ctTmp(t, "a.txt", []byte("x"))
	r := ctUp(t, ctOpts{uploadRedirect: m.srv.URL}, "100061", f, "--apply")
	if r.Code != 1 || r.Writes != 1 || len(ctLastUploads) != 1 || r.Stdout != "" ||
		!strings.Contains(r.Stderr, "redirected to "+m.srv.URL+"/landing, not followed") || strings.Contains(r.Stderr, ctSecret) || strings.Count(r.Stderr, "\n") != 1 {
		t.Errorf("%+v", r)
	}
	if n := len(m.all()); n != 0 {
		t.Errorf("the redirect target got %d requests", n)
	}
}

func TestUploadAnswered429IsNotRetried(t *testing.T) {
	f := ctTmp(t, "a.txt", []byte("x"))
	r := ctUp(t, ctOpts{uploadErr: "429"}, "100061", f, "--apply")
	if r.Code != 1 || r.Writes != 1 || len(ctLastUploads) != 1 || !strings.Contains(r.Stderr, "HTTP 429") {
		t.Errorf("%+v", r)
	}
}

func TestUploadReplaceFailedComparisonWarnsAndUploads(t *testing.T) {
	f := ctTmp(t, "a.txt", []byte("hello two\n")) // 10 bytes like the remote
	fail := func() ctOpts {
		return ctOpts{attListExtra: []string{aRow}, download: func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(500)
			w.Write([]byte(`{"message":"download broke"}`))
		}}
	}
	warn := "warning: could not compare with the current version ("
	r := ctUp(t, fail(), "100005", f, "--replace")
	if r.Code != 0 || r.Writes != 0 || len(ctLastUploads) != 0 || !strings.HasPrefix(r.Stderr, warn) || !strings.Contains(r.Stderr, "download broke") ||
		!strings.Contains(r.Stderr, "); treating the file as changed\n") ||
		!strings.HasPrefix(r.Stdout, "would upload version 2 of a.txt (att100110, 10 bytes, text/plain) to page 100005 ") {
		t.Fatalf("dry run: %+v", r)
	}
	r = ctUp(t, fail(), "100005", f, "--replace", "--apply")
	if r.Code != 0 || r.Writes != 1 || len(ctLastUploads) != 1 || !strings.HasPrefix(r.Stderr, warn) ||
		!strings.HasPrefix(r.Stdout, "uploaded a.txt v2 ") {
		t.Errorf("apply: %+v", r)
	}
}

// The file grows or shrinks after the stat: the request is aborted with one
// clean line, and nothing is stored.
func TestUploadFileChangedWhileUploadingIsOneCleanLine(t *testing.T) {
	f := ctTmp(t, "a.txt", []byte("hello one\n")) // 10 bytes when measured
	for name, content := range map[string]string{"grew": "hello one\nmore\n", "shrank": "hello"} {
		old := openUploadFile
		openUploadFile = func(string) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(content)), nil }
		r := ctUp(t, ctOpts{}, "100061", f, "--apply")
		openUploadFile = old
		want := "error: file changed while uploading (size was 10 bytes); nothing was stored\n"
		if r.Code != 1 || r.Stdout != "" || r.Stderr != want {
			t.Errorf("%s: %+v", name, r)
		}
		if len(ctLastUploads) != 0 {
			t.Errorf("%s: the server stored a complete upload: %+v", name, ctLastUploads)
		}
	}
}
