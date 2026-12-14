package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/paulochang/confluence-cli/internal/client"
)

// Fake data for attachment download. REAL: attachment-single.json (att100019)
// and the second row of attachments-list.json (att100020), the download 302 and
// media 200 of attachment-download-redirect.txt. MADE UP: every id in
// attExtra of a test, the bodies (generated, sized as the fixtures say) and the
// media hosts, which are httptest servers.

// attachment serves GET /attachments/{id}.
func (f *ctFake) attachment(t *testing.T, w http.ResponseWriter, id string) {
	switch id {
	case "att100019":
		w.Write(ctFixture(t, "attachment-single.json"))
		return
	case "att100020":
		w.Write(ctResults(t, "attachments-list.json")[1])
		return
	}
	if raw, ok := f.opts.attExtra[id]; ok {
		w.Write([]byte(raw))
		return
	}
	w.WriteHeader(404)
	w.Write(ctFixture(t, "error-404-v2.json"))
}

// ctAttJSON is a made-up attachment of page 100005.
func ctAttJSON(id, title string, size int) string {
	b, _ := json.Marshal(map[string]any{"id": id, "title": title, "fileSize": size, "pageId": "100005", "mediaType": "image/png"})
	return string(b)
}

// ctBody is the made-up content of an attachment: n bytes, the same for the same id.
func ctBody(id string, n int) []byte {
	out := make([]byte, 0, n)
	for i := 0; len(out) < n; i++ {
		h := sha256.Sum256([]byte(fmt.Sprintf("%s/%d", id, i)))
		out = append(out, h[:]...)
	}
	return out[:n]
}

var ctSizes = map[string]int{"att100019": 57487, "att100020": 164064}

// ctMediaReq is one request the media host saw.
type ctMediaReq struct {
	Method, Path, Query string
	Header              http.Header
}

// ctMedia is the fake media host: a TLS server on loopback that records what
// it is asked. The CLI trusts its certificate through clientOptions.CAFile.
type ctMedia struct {
	srv  *httptest.Server
	mu   sync.Mutex
	reqs []ctMediaReq
}

func (m *ctMedia) all() []ctMediaReq {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]ctMediaReq(nil), m.reqs...)
}

// ctNewMedia starts the media host; h answers (attachment id from the path).
func ctNewMedia(t *testing.T, h func(w http.ResponseWriter, r *http.Request, id string)) *ctMedia {
	t.Helper()
	m := &ctMedia{}
	m.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		m.reqs = append(m.reqs, ctMediaReq{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Clone()})
		m.mu.Unlock()
		h(w, r, path.Base(path.Dir(r.URL.Path)))
	}))
	t.Cleanup(m.srv.Close)
	pemFile := filepath.Join(t.TempDir(), "media-ca.pem")
	crt := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: m.srv.Certificate().Raw})
	if err := os.WriteFile(pemFile, crt, 0o600); err != nil {
		t.Fatal(err)
	}
	old := clientOptions
	clientOptions = client.Options{CAFile: pemFile}
	t.Cleanup(func() { clientOptions = old })
	return m
}

// ctGoodMedia serves each attachment's made-up body in full.
func ctGoodMedia(t *testing.T) *ctMedia {
	return ctNewMedia(t, func(w http.ResponseWriter, r *http.Request, id string) {
		w.Header().Set("Content-Type", "image/png")
		w.Write(ctBody(id, ctSizes[id]))
	})
}

const ctSecret = "SECRET"

// ctRedirectTo is the site's answer to a download: a cookie, and 302 to the
// signed media URL (query token=SECRET). The Location path ends in
// /{attachment id}/binary, which the media fake reads the id from.
func ctRedirectTo(base string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := path.Base(path.Dir(r.URL.Path))
		w.Header().Set("Set-Cookie", "sess=abc; Path=/")
		w.Header().Set("Location", base+"/file/"+id+"/binary?token="+ctSecret+"&client=c&name=n")
		w.WriteHeader(302)
	}
}

// ctChdir runs the rest of the test in a fresh directory and returns it.
func ctChdir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	return dir
}

func ctListDir(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func ctDownloads() []string {
	var out []string
	for _, r := range ctLastRequests {
		if strings.Contains(r, "/download") {
			out = append(out, r)
		}
	}
	return out
}

func ctRunDL(t *testing.T, opts ctOpts, args ...string) ctResult {
	t.Helper()
	return ctRunFull(t, opts, ctGoodToken, append([]string{"attachment", "download"}, args...)...)
}

func ctSameBytes(t *testing.T, file string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("%s: %d bytes (err %v), want the %d expected bytes", file, len(got), err, len(want))
	}
}

func TestDownloadByID(t *testing.T) {
	dir := ctChdir(t)
	m := ctGoodMedia(t)
	r := ctRunDL(t, ctOpts{download: ctRedirectTo(m.srv.URL)}, "att100019")
	if r.Code != 0 || r.Stderr != "" || r.Stdout != "saved att100019 example-1.png (57487 bytes) to ./example-1.png\n" {
		t.Fatalf("exit %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	ctSameBytes(t, filepath.Join(dir, "example-1.png"), ctBody("att100019", 57487))
	if got := ctListDir(t, dir); len(got) != 1 {
		t.Errorf("directory holds %v, want only the file", got)
	}
	want := "GET /wiki/api/v2/attachments/att100019|GET /wiki/rest/api/content/100005/child/attachment/att100019/download"
	if reqs() != want || r.Writes != 0 {
		t.Errorf("requests %q, want %q", reqs(), want)
	}
	// digits alone mean att + digits
	os.Remove(filepath.Join(dir, "example-1.png"))
	m2 := ctGoodMedia(t)
	r = ctRunDL(t, ctOpts{download: ctRedirectTo(m2.srv.URL)}, "100019", "att100019", "--dir", ".")
	if r.Code != 0 || strings.Count(r.Stdout, "saved") != 1 || len(ctDownloads()) != 1 {
		t.Errorf("digits id: exit %d stdout %q requests %q", r.Code, r.Stdout, reqs())
	}
}

// The media host is a different host: it must see none of the site's credentials.
func TestDownloadMediaHostGetsNoCredentials(t *testing.T) {
	ctChdir(t)
	m := ctGoodMedia(t)
	r := ctRunDL(t, ctOpts{download: ctRedirectTo(m.srv.URL)}, "att100019", "att100020")
	if r.Code != 0 {
		t.Fatalf("exit %d stderr %q", r.Code, r.Stderr)
	}
	got := m.all()
	if len(got) != 2 {
		t.Fatalf("media host saw %d requests, want 2", len(got))
	}
	for _, q := range got {
		if q.Method != "GET" || !strings.HasSuffix(q.Path, "/binary") || !strings.HasPrefix(q.Query, "token="+ctSecret) {
			t.Errorf("media request %s %s?%s", q.Method, q.Path, q.Query)
		}
		for _, h := range []string{"Authorization", "Cookie", "Proxy-Authorization"} {
			if v := q.Header.Get(h); v != "" {
				t.Errorf("media host got %s: %q", h, v)
			}
		}
	}
	if strings.Contains(r.Stdout+r.Stderr, ctSecret) {
		t.Errorf("the signed query leaked into the output: %q %q", r.Stdout, r.Stderr)
	}
}

func TestDownloadSecondRedirectIsRefused(t *testing.T) {
	dir := ctChdir(t)
	third := ctGoodMedia(t) // reached only if the second redirect were followed
	first := ctNewMedia(t, func(w http.ResponseWriter, r *http.Request, id string) {
		w.Header().Set("Location", third.srv.URL+"/file/"+id+"/binary?token="+ctSecret)
		w.WriteHeader(302)
	})
	r := ctRunDL(t, ctOpts{download: ctRedirectTo(first.srv.URL)}, "att100019")
	if r.Code != 1 || r.Stdout != "" || !strings.Contains(r.Stderr, "second redirect") || !strings.Contains(r.Stderr, "127.0.0.1") {
		t.Errorf("exit %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	if n := len(third.all()); n != 0 {
		t.Errorf("the second redirect was followed: %d requests to the third host", n)
	}
	if len(first.all()) != 1 {
		t.Errorf("first media host saw %d requests, want 1", len(first.all()))
	}
	if strings.Contains(r.Stderr, ctSecret) {
		t.Errorf("the signed query leaked: %q", r.Stderr)
	}
	if got := ctListDir(t, dir); len(got) != 0 {
		t.Errorf("directory holds %v", got)
	}
}

func TestDownloadRefusesAnUnsafeLocation(t *testing.T) {
	var hits sync.Mutex
	plainHits := 0
	insecure := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Lock()
		plainHits++
		hits.Unlock()
		w.Write(ctBody("att100019", 57487))
	}))
	t.Cleanup(insecure.Close)
	good := ctGoodMedia(t)
	userinfo := strings.Replace(good.srv.URL, "https://", "https://user:pw@", 1)
	for _, c := range []struct{ name, loc, want string }{
		{"http", insecure.URL + "/file/att100019/binary?token=" + ctSecret, "must be an absolute https URL"},
		{"relative", "/file/att100019/binary?token=" + ctSecret, "must be an absolute https URL"},
		{"userinfo", userinfo + "/file/att100019/binary?token=" + ctSecret, "carries credentials"},
		{"ftp", "ftp://127.0.0.1/x?token=" + ctSecret, "must be an absolute https URL"},
	} {
		dir := ctChdir(t)
		site := func(w http.ResponseWriter, r *http.Request) { w.Header().Set("Location", c.loc); w.WriteHeader(302) }
		r := ctRunDL(t, ctOpts{download: site}, "att100019")
		if r.Code != 1 || r.Stdout != "" || !strings.Contains(r.Stderr, c.want) {
			t.Errorf("%s: exit %d stdout %q stderr %q, want %q", c.name, r.Code, r.Stdout, r.Stderr, c.want)
		}
		if strings.Contains(r.Stderr, ctSecret) || strings.Contains(r.Stderr, "pw@") {
			t.Errorf("%s: a secret leaked into %q", c.name, r.Stderr)
		}
		if got := ctListDir(t, dir); len(got) != 0 {
			t.Errorf("%s: directory holds %v", c.name, got)
		}
	}
	if plainHits != 0 || len(good.all()) != 0 {
		t.Errorf("a refused Location was requested: http %d, https %d", plainHits, len(good.all()))
	}
}

func TestDownloadMediaErrorsAreAboutTheMediaHost(t *testing.T) {
	for _, status := range []int{401, 403, 404, 500} {
		dir := ctChdir(t)
		m := ctNewMedia(t, func(w http.ResponseWriter, r *http.Request, id string) {
			w.WriteHeader(status)
			w.Write([]byte(`{"message":"token=` + ctSecret + `"}`))
		})
		r := ctRunDL(t, ctOpts{download: ctRedirectTo(m.srv.URL)}, "att100019")
		if r.Code != 1 || r.Stdout != "" || !strings.Contains(r.Stderr, fmt.Sprintf("media host 127.0.0.1:%s answered HTTP %d", strings.TrimPrefix(m.srv.URL, "https://127.0.0.1:"), status)) {
			t.Errorf("%d: exit %d stdout %q stderr %q", status, r.Code, r.Stdout, r.Stderr)
		}
		for _, bad := range []string{ctSecret, "check the email and token", "keychain", "CONFLUENCE_TOKEN", "confluence:"} {
			if strings.Contains(r.Stderr, bad) {
				t.Errorf("%d: stderr names %q: %q", status, bad, r.Stderr)
			}
		}
		for _, q := range ctLastRequests { // no gateway fallback, no second try
			if strings.Contains(q, "tenant_info") {
				t.Errorf("%d: the media answer triggered the gateway lookup: %q", status, reqs())
			}
		}
		if len(ctDownloads()) != 1 || len(m.all()) != 1 {
			t.Errorf("%d: the download was retried: site %q, media %d", status, reqs(), len(m.all()))
		}
		if got := ctListDir(t, dir); len(got) != 0 {
			t.Errorf("%d: directory holds %v", status, got)
		}
	}
}

func TestDownloadSizeMismatchLeavesNothing(t *testing.T) {
	for name, n := range map[string]int{"short": 100, "long": 57487 + 5000, "empty": 0} {
		dir := ctChdir(t)
		m := ctNewMedia(t, func(w http.ResponseWriter, r *http.Request, id string) { w.Write(ctBody(id, n)) })
		r := ctRunDL(t, ctOpts{download: ctRedirectTo(m.srv.URL)}, "att100019")
		want := fmt.Sprintf("error: att100019 example-1.png: got %d bytes, expected 57487\n", n)
		if n > 57487 {
			want = "error: att100019 example-1.png: got 57488 bytes, expected 57487\n" // read one past the size, no more
		}
		if r.Code != 1 || r.Stdout != "" || r.Stderr != want {
			t.Errorf("%s: exit %d stdout %q stderr %q, want %q", name, r.Code, r.Stdout, r.Stderr, want)
		}
		if got := ctListDir(t, dir); len(got) != 0 {
			t.Errorf("%s: directory holds %v (a partial or temp file is left behind)", name, got)
		}
	}
}

func TestDownloadSiteAnswersDirectly(t *testing.T) {
	dir := ctChdir(t)
	site := func(w http.ResponseWriter, r *http.Request) { w.Write(ctBody("att100019", 57487)) }
	r := ctRunDL(t, ctOpts{download: site}, "att100019")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "saved att100019 ") {
		t.Fatalf("exit %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	ctSameBytes(t, filepath.Join(dir, "example-1.png"), ctBody("att100019", 57487))
}

func TestDownloadSiteErrorKeepsTheSiteRules(t *testing.T) {
	dir := ctChdir(t)
	site := func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		w.Write(ctFixture(t, "error-404-v2.json"))
	}
	r := ctRunDL(t, ctOpts{download: site}, "att100019")
	if r.Code != 1 || r.Stderr != "error: att100019 example-1.png: confluence: HTTP 404: not found or not visible to this account\n" {
		t.Errorf("exit %d stderr %q", r.Code, r.Stderr)
	}
	if len(ctDownloads()) != 1 {
		t.Errorf("requests %q: not a single try", reqs())
	}
	if got := ctListDir(t, dir); len(got) != 0 {
		t.Errorf("directory holds %v", got)
	}
}

// Every problem is reported before the first write; nothing is requested for the files.
func TestDownloadPlanRefusals(t *testing.T) {
	dir := ctChdir(t)
	os.WriteFile("example-1.png", []byte("mine"), 0o644)
	os.Mkdir("adir", 0o755)
	m := ctGoodMedia(t)
	opts := ctOpts{download: ctRedirectTo(m.srv.URL), attExtra: map[string]string{
		"att900001": ctAttJSON("att900001", "example-2.png", 10), // same name as att100020
		"att900002": ctAttJSON("att900002", "../x", 10),
		"att900003": ctAttJSON("att900003", "..", 10),
		"att900004": ctAttJSON("att900004", "", 10),
		"att900005": ctAttJSON("att900005", "adir", 10),
		"att900006": ctAttJSON("att900006", "sub/../../y", 10),
	}}
	r := ctRunDL(t, opts, "att100019", "att100020", "att900001", "att900002", "att900003", "att900004", "att900005", "att900006", "att999999")
	wantLines := []string{
		"error: attachment att999999 not found or not visible to this account",
		"error: attachment att100019: ./example-1.png exists (use --force to overwrite)",
		"error: attachment att900001: example-2.png is also the name of att100020",
		`error: attachment att900002: unsafe title "../x": it would leave the directory`,
		`error: attachment att900003: unsafe title "..": it would leave the directory`,
		`error: attachment att900004: unusable title ""`,
		"error: attachment att900005: ./adir is a directory",
		`error: attachment att900006: unsafe title "sub/../../y": it would leave the directory`,
	}
	gotLines := strings.Split(strings.TrimSuffix(r.Stderr, "\n"), "\n")
	sort.Strings(wantLines)
	sort.Strings(gotLines)
	if r.Code != 1 || r.Stdout != "" || strings.Join(gotLines, "\n") != strings.Join(wantLines, "\n") {
		t.Errorf("exit %d stdout %q\nstderr:\n%s\nwant lines:\n%s", r.Code, r.Stdout, r.Stderr, strings.Join(wantLines, "\n"))
	}
	if len(ctDownloads()) != 0 || len(m.all()) != 0 {
		t.Errorf("a refused plan still downloaded: %q, media %d", reqs(), len(m.all()))
	}
	if got := ctListDir(t, dir); strings.Join(got, ",") != "adir,example-1.png" {
		t.Errorf("directory holds %v, want it unchanged", got)
	}
	ctSameBytes(t, "example-1.png", []byte("mine"))
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "x")); err == nil {
		t.Errorf("a file escaped the directory")
	}
}

func TestDownloadPathSeparatorsInATitleAreReplaced(t *testing.T) {
	dir := ctChdir(t)
	m := ctNewMedia(t, func(w http.ResponseWriter, r *http.Request, id string) { w.Write(ctBody(id, 10)) })
	opts := ctOpts{download: ctRedirectTo(m.srv.URL), attExtra: map[string]string{
		"att900001": ctAttJSON("att900001", "a/b\\c\nd.txt", 10),
	}}
	r := ctRunDL(t, opts, "att900001", "--dir", dir)
	if r.Code != 0 || r.Stdout != "saved att900001 a_b_c_d.txt (10 bytes) to "+dir+"/a_b_c_d.txt\n" {
		t.Errorf("exit %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	if got := ctListDir(t, dir); strings.Join(got, ",") != "a_b_c_d.txt" {
		t.Errorf("directory holds %v", got)
	}
}

func TestDownloadMissingDir(t *testing.T) {
	ctChdir(t)
	m := ctGoodMedia(t)
	os.WriteFile("afile", nil, 0o644)
	for _, d := range []string{"nope", "afile"} {
		r := ctRunDL(t, ctOpts{download: ctRedirectTo(m.srv.URL)}, "att100019", "--dir", d)
		if r.Code != 1 || r.Stdout != "" || r.Stderr != "error: --dir "+d+": no such directory\n" || len(ctDownloads()) != 0 {
			t.Errorf("%s: exit %d stdout %q stderr %q requests %q", d, r.Code, r.Stdout, r.Stderr, reqs())
		}
	}
}

func TestDownloadForceOverwrites(t *testing.T) {
	dir := ctChdir(t)
	os.WriteFile("example-1.png", []byte("old"), 0o644)
	m := ctGoodMedia(t)
	r := ctRunDL(t, ctOpts{download: ctRedirectTo(m.srv.URL)}, "att100019", "--force")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "saved att100019 ") {
		t.Fatalf("exit %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	ctSameBytes(t, filepath.Join(dir, "example-1.png"), ctBody("att100019", 57487))
	if got := ctListDir(t, dir); len(got) != 1 {
		t.Errorf("directory holds %v", got)
	}
}

func TestDownloadDryRun(t *testing.T) {
	dir := ctChdir(t)
	m := ctGoodMedia(t)
	opts := ctOpts{download: ctRedirectTo(m.srv.URL)}
	r := ctRunDL(t, opts, "att100019", "att100020", "--dry-run")
	want := "would save att100019 example-1.png (57487 bytes) to ./example-1.png\nwould save att100020 example-2.png (164064 bytes) to ./example-2.png\n"
	if r.Code != 0 || r.Stdout != want || r.Stderr != "" {
		t.Errorf("exit %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	if reqs() != "GET /wiki/api/v2/attachments/att100019|GET /wiki/api/v2/attachments/att100020" || len(m.all()) != 0 {
		t.Errorf("requests %q, media %d", reqs(), len(m.all()))
	}
	if got := ctListDir(t, dir); len(got) != 0 {
		t.Errorf("a dry run wrote %v", got)
	}
	// an existing file is refused in a dry run too, and --force shows the overwrite
	os.WriteFile("example-1.png", []byte("old"), 0o644)
	r = ctRunDL(t, opts, "att100019", "--dry-run")
	if r.Code != 1 || !strings.Contains(r.Stderr, "exists (use --force") || r.Stdout != "" {
		t.Errorf("dry run over an existing file: exit %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	r = ctRunDL(t, opts, "att100019", "--dry-run", "--force")
	if r.Code != 0 || r.Stdout != "would save att100019 example-1.png (57487 bytes) to ./example-1.png (overwrite)\n" {
		t.Errorf("dry run --force: exit %d stdout %q", r.Code, r.Stdout)
	}
	ctSameBytes(t, "example-1.png", []byte("old"))
}

func TestDownloadPageWithNameFilter(t *testing.T) {
	dir := ctChdir(t)
	m := ctGoodMedia(t)
	opts := ctOpts{download: ctRedirectTo(m.srv.URL)}
	r := ctRunDL(t, opts, "--page", "100005", "--name", "EXAMPLE-2*")
	want := "GET /wiki/api/v2/pages/100005/attachments?limit=250|GET /wiki/rest/api/content/100005/child/attachment/att100020/download"
	if r.Code != 0 || r.Stdout != "saved att100020 example-2.png (164064 bytes) to ./example-2.png\n" || reqs() != want {
		t.Errorf("exit %d stdout %q stderr %q requests %q", r.Code, r.Stdout, r.Stderr, reqs())
	}
	if got := ctListDir(t, dir); strings.Join(got, ",") != "example-2.png" {
		t.Errorf("directory holds %v", got)
	}
	// no filter: both; no match: `no results`, exit 0, nothing requested for files
	r = ctRunDL(t, opts, "--page", "100005", "--dir", ".", "--force")
	if r.Code != 0 || strings.Count(r.Stdout, "saved att") != 2 {
		t.Errorf("both: exit %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	for _, args := range [][]string{{"--page", "100005", "--name", "*.pdf"}, {"--page", "100003"}} {
		r = ctRunDL(t, opts, args...)
		if r.Code != 0 || r.Stdout != "" || r.Stderr != "no results\n" || len(ctDownloads()) != 0 {
			t.Errorf("%v: exit %d stdout %q stderr %q requests %q", args, r.Code, r.Stdout, r.Stderr, reqs())
		}
	}
	r = ctRunDL(t, opts, "--page", "100005", "--name", "*.pdf", "--json")
	if r.Code != 0 || r.Stdout != "[]\n" || r.Stderr != "no results\n" {
		t.Errorf("--json no match: exit %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
}

func TestDownloadBatchFailureStillWritesTheOthers(t *testing.T) {
	dir := ctChdir(t)
	m := ctNewMedia(t, func(w http.ResponseWriter, r *http.Request, id string) {
		n := ctSizes[id]
		if id == "att100019" {
			n = 7 // the first file comes up short
		}
		w.Write(ctBody(id, n))
	})
	r := ctRunDL(t, ctOpts{download: ctRedirectTo(m.srv.URL)}, "--page", "100005")
	if r.Code != 1 || r.Stdout != "saved att100020 example-2.png (164064 bytes) to ./example-2.png\n" ||
		r.Stderr != "error: att100019 example-1.png: got 7 bytes, expected 57487\n" {
		t.Errorf("exit %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	if got := ctListDir(t, dir); strings.Join(got, ",") != "example-2.png" {
		t.Errorf("directory holds %v, want only the good file", got)
	}
	// --json: the saved files only, as an array
	os.Remove("example-2.png")
	r = ctRunDL(t, ctOpts{download: ctRedirectTo(m.srv.URL)}, "--page", "100005", "--json")
	var recs []dlRec
	if err := json.Unmarshal([]byte(r.Stdout), &recs); r.Code != 1 || err != nil || len(recs) != 1 || recs[0].ID != "att100020" || recs[0].DryRun {
		t.Errorf("--json: exit %d stdout %q err %v", r.Code, r.Stdout, err)
	}
}

func TestDownloadJSONShapes(t *testing.T) {
	ctChdir(t)
	m := ctGoodMedia(t)
	opts := ctOpts{download: ctRedirectTo(m.srv.URL)}
	r := ctRunDL(t, opts, "att100019", "--json")
	var one dlRec
	if err := json.Unmarshal([]byte(r.Stdout), &one); err != nil || one.ID != "att100019" || one.Path != "./example-1.png" || one.Size != 57487 || one.PageID != "100005" {
		t.Errorf("one id: %q (%v)", r.Stdout, err)
	}
	r = ctRunDL(t, opts, "att100019", "att100020", "--json", "--force")
	var many []dlRec
	if err := json.Unmarshal([]byte(r.Stdout), &many); err != nil || len(many) != 2 {
		t.Errorf("two ids: %q (%v)", r.Stdout, err)
	}
	r = ctRunDL(t, opts, "att100019", "--json") // exists now: refused, nothing on stdout
	if r.Code != 1 || r.Stdout != "" {
		t.Errorf("refused: exit %d stdout %q", r.Code, r.Stdout)
	}
}

func TestDownloadUsageErrorsSendNothing(t *testing.T) {
	ctChdir(t)
	for _, args := range [][]string{
		{},
		{"--dry-run"},
		{"att100019", "--page", "100005"},
		{"att100019", "--name", "*.png"},
		{"not-an-id"},
		{"att"},
		{"1/2"},
		{"--page", "100005", "--name", "[x"},
		{"--page", "Example Page 1"},
		{"--page", "https://other.example.net/wiki/spaces/EX/pages/100003"},
		{"--page", "100005", "att100019"},
	} {
		r := ctRunDL(t, ctOpts{}, args...)
		if r.Code != 2 || r.Work != 0 || r.Stdout != "" || !strings.HasPrefix(r.Stderr, "error: ") {
			t.Errorf("%v: exit %d, %d requests, stdout %q, stderr %q", args, r.Code, r.Work, r.Stdout, r.Stderr)
		}
	}
}

func TestDownloadDuplicateIDsAreOne(t *testing.T) {
	ctChdir(t)
	r := ctRunDL(t, ctOpts{}, "att100019", "100019", "--dry-run")
	if r.Code != 0 || strings.Count(r.Stdout, "would save") != 1 || reqs() != "GET /wiki/api/v2/attachments/att100019" {
		t.Errorf("exit %d stdout %q requests %q", r.Code, r.Stdout, reqs())
	}
}

func TestDownloadGoldens(t *testing.T) {
	ctChdir(t)
	m := ctGoodMedia(t)
	opts := ctOpts{download: ctRedirectTo(m.srv.URL)}
	ctGoldenFull(t, "attachment_download_dry_run", opts, "attachment", "download", "--page", "100005", "--dry-run")
	ctGoldenFull(t, "attachment_download_dry_run_json", opts, "attachment", "download", "--page", "100005", "--dry-run", "--json")
	ctGoldenFull(t, "attachment_download_dry_run_refused", opts, "attachment", "download", "att100019", "att999999", "--dir", "nope", "--dry-run")
	ctGoldenFull(t, "attachment_download_json", opts, "attachment", "download", "att100019", "--json")
	ctGoldenFull(t, "attachment_download_run", opts, "attachment", "download", "att100020", "--dir", ".")
	ctGoldenFull(t, "attachment_download_page", opts, "attachment", "download", "--page", "100005", "--dir", ".", "--force")
}
