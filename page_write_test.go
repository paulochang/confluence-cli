package main

import (
	"bytes"
	"encoding/json"
	"github.com/paulochang/confluence-cli/internal/convert"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func wfile(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "body.txt")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func lastReqs() string { return strings.Join(ctLastRequests, "\n") }

func hasReq(s string) bool {
	for _, r := range ctLastRequests {
		if r == s {
			return true
		}
	}
	return false
}

func lastBody(t *testing.T) string {
	t.Helper()
	for _, b := range ctLastBodies {
		if !strings.HasPrefix(b, "POST /wiki/api/v2/users-bulk") {
			return b
		}
	}
	t.Fatalf("no body sent; requests: %s", lastReqs())
	return ""
}

const createdLine = `created page 100032 v1 "Example Page 20" https://example.atlassian.net/wiki/spaces/EX/pages/100032/Example+Page+20` + "\n"

func TestPageCreateDryRunSendsNoWrite(t *testing.T) {
	f := wfile(t, "<p>hello</p>")
	r := ctRunCLI(t, "page", "create", "--title", "T", "--space", "EX", "--file", f, "--format", "raw")
	if r.Code != 0 || r.Writes != 0 || r.Stdout != "would create page \"T\" in EX (12 bytes)\n" || r.Stderr != "dry run: add --apply to write\n" {
		t.Fatalf("%+v", r)
	}
	// -n and --dry-run are the same
	for _, flag := range []string{"-n", "--dry-run"} {
		r = ctRunCLI(t, "page", "create", "--title", "T", "--space", "EX", "--file", f, "--format", "raw", flag)
		if r.Code != 0 || r.Writes != 0 {
			t.Errorf("%s: %+v", flag, r)
		}
	}
	r = ctRunCLI(t, "page", "create", "--title", "T", "--space", "EX", "--file", f, "--format", "raw", "--json")
	if r.Stdout != `{"bytes":12,"dryRun":true,"space":"EX","title":"T","type":"page"}`+"\n" {
		t.Errorf("json: %q", r.Stdout)
	}
}

func TestPageCreateApplySendsOneExactWrite(t *testing.T) {
	f := wfile(t, "<p>a &amp; <b>b</b></p>")
	r := ctRunCLI(t, "page", "create", "--title", "My <T>", "--space", "EX", "--file", f, "--format", "raw", "--apply")
	if r.Code != 0 || r.Writes != 1 || r.Stdout != createdLine || r.Stderr != "" {
		t.Fatalf("%+v", r)
	}
	want := `POST /wiki/api/v2/pages {"spaceId":"100002","status":"current","title":"My <T>","body":{"representation":"storage","value":"<p>a &amp; <b>b</b></p>"}}`
	if got := lastBody(t); got != want {
		t.Errorf("body\n got %s\nwant %s", got, want)
	}
	r = ctRunCLI(t, "page", "create", "--title", "T", "--space", "EX", "--file", f, "--format", "raw", "--apply", "--json")
	if r.Stdout != `{"id":"100032","space":"EX","title":"Example Page 20","type":"page","url":"https://example.atlassian.net/wiki/spaces/EX/pages/100032/Example+Page+20","version":1}`+"\n" {
		t.Errorf("json: %q", r.Stdout)
	}
}

func TestPageCreateMarkdownBody(t *testing.T) {
	f := wfile(t, "# Head\n\ntext\n")
	ctRunCLI(t, "page", "create", "--title", "T", "--space", "EX", "--file", f, "--format", "markdown", "--apply")
	if got := lastBody(t); !strings.Contains(got, `"value":"<h1>Head</h1><p>text</p>"`) {
		t.Errorf("body %s", got)
	}
}

func TestPageCreateLive(t *testing.T) {
	f := wfile(t, "<p>hello</p>")
	r := ctRunCLI(t, "page", "create", "--title", "T", "--space", "EX", "--file", f, "--format", "raw", "--live", "--apply")
	want := `POST /wiki/api/v2/pages {"spaceId":"100002","status":"current","title":"T","subtype":"live","body":{"representation":"storage","value":"<p>hello</p>"}}`
	if r.Code != 0 || r.Writes != 1 || !strings.HasPrefix(r.Stdout, "created live 100033 v1 ") || lastBody(t) != want {
		t.Errorf("%+v\n%s", r, lastBody(t))
	}
}

func TestPageCreateDuplicateTitleIsRefusedBeforeAnyWrite(t *testing.T) {
	f := wfile(t, "<p>x</p>")
	for _, extra := range [][]string{nil, {"--apply"}} {
		args := append([]string{"page", "create", "--title", "Example Page 1", "--space", "EX", "--file", f, "--format", "raw"}, extra...)
		r := ctRunCLI(t, args...)
		if r.Code != 1 || r.Writes != 0 || r.Stdout != "" || r.Stderr != "error: page \"Example Page 1\" already exists in EX: id 100003\n" {
			t.Errorf("%v: %+v", extra, r)
		}
	}
}

func TestPageCreateRaceOnTheServerIsMappedToTheExistingID(t *testing.T) {
	f := wfile(t, "<p>x</p>")
	r := ctRunFull(t, ctOpts{race: "Race Title", createFails400: true}, ctGoodToken, "page", "create", "--title", "Race Title", "--space", "EX", "--file", f, "--format", "raw", "--apply")
	if r.Code != 1 || r.Writes != 1 || r.Stderr != "error: page \"Race Title\" already exists in EX: id 100077\n" {
		t.Errorf("%+v", r)
	}
	// without a page to name, the server's own message stands
	r = ctRunFull(t, ctOpts{createFails400: true}, ctGoodToken, "page", "create", "--title", "Other", "--space", "EX", "--file", f, "--format", "raw", "--apply")
	if r.Code != 1 || !strings.Contains(r.Stderr, "HTTP 400: A page with this title already exists") {
		t.Errorf("%+v", r)
	}
}

func TestPageCreateParents(t *testing.T) {
	f := wfile(t, "<p>x</p>")
	run := func(parent string) ctResult {
		return ctRunCLI(t, "page", "create", "--title", "T", "--parent", parent, "--file", f, "--format", "raw", "--apply")
	}
	// a folder URL: parsed, the folder is read, the space comes from it
	r := run("{SITE}/wiki/spaces/EX/folder/100030")
	if r.Code != 0 || r.Writes != 1 || hasReq("GET /wiki/api/v2/pages/100030") || !hasReq("GET /wiki/api/v2/folders/100030") {
		t.Fatalf("%+v\n%s", r, lastReqs())
	}
	if !strings.HasSuffix(lastBody(t), `{"spaceId":"100010","status":"current","title":"T","parentId":"100030","body":{"representation":"storage","value":"<p>x</p>"}}`) {
		t.Errorf("body %s", lastBody(t))
	}
	// an id: /pages answers 404 for a folder, then /folders is tried
	r = run("100030")
	if r.Code != 0 || r.Writes != 1 || !hasReq("GET /wiki/api/v2/pages/100030") || !hasReq("GET /wiki/api/v2/folders/100030") || !strings.Contains(lastBody(t), `"parentId":"100030"`) {
		t.Errorf("%+v\n%s", r, lastReqs())
	}
	// a page parent takes no folder request
	r = run("100003")
	if r.Code != 0 || hasReq("GET /wiki/api/v2/folders/100003") || !strings.Contains(lastBody(t), `"spaceId":"100002","status":"current","title":"T","parentId":"100003"`) {
		t.Errorf("%+v\n%s", r, lastReqs())
	}
	// a page URL and KEY:Title work as for page view
	if r = run("{SITE}/wiki/spaces/EX/pages/100003/Example+Page+1"); r.Code != 0 || !strings.Contains(lastBody(t), `"parentId":"100003"`) {
		t.Errorf("%+v", r)
	}
	if r = run("EX:Example Page 1"); r.Code != 0 || !strings.Contains(lastBody(t), `"parentId":"100003"`) {
		t.Errorf("%+v", r)
	}
	// neither a page nor a folder
	r = run("999999")
	if r.Code != 1 || r.Writes != 0 || r.Stderr != "error: parent 999999 not found or not visible to this account (neither a page nor a folder)\n" {
		t.Errorf("%+v", r)
	}
	// dry run reads the parent and writes nothing
	r = ctRunCLI(t, "page", "create", "--title", "T", "--parent", "100030", "--file", f, "--format", "raw")
	if r.Code != 0 || r.Writes != 0 || r.Stdout != "would create page \"T\" in LV under 100030 (8 bytes)\n" {
		t.Errorf("%+v", r)
	}
}

func TestPageCreateForeignParentIsAUsageErrorWithZeroRequests(t *testing.T) {
	f := wfile(t, "<p>x</p>")
	for _, parent := range []string{
		"https://other.example.com/wiki/spaces/EX/folder/100030",
		"https://other.example.com/wiki/spaces/EX/pages/100003/X",
		"{SITE}/wiki/spaces/EX/whiteboard/100030",
		"{SITE}/wiki/x/AAAA",
	} {
		args := []string{"page", "create", "--title", "T", "--parent", parent, "--file", f, "--format", "raw", "--apply"}
		ctWantUsageError(t, ctRunCLI(t, args...), "parent "+parent, args)
	}
}

func TestPageCreateBadInputIsAUsageErrorWithZeroRequests(t *testing.T) {
	good := wfile(t, "<p>x</p>")
	html := wfile(t, "# h\n\n<div>x</div>\n")
	r := ctRunCLI(t, "page", "create", "--title", "T", "--space", "EX", "--file", html, "--format", "markdown", "--apply")
	ctWantUsageError(t, r, "unsupported markdown", nil)
	if !strings.Contains(r.Stderr, "--file: line 3: raw HTML is not supported; use --format raw") {
		t.Errorf("stderr %q", r.Stderr)
	}
	r = ctRunCLI(t, "page", "create", "--title", "T", "--space", "EX", "--file", wfile(t, "<p>unclosed"), "--format", "raw")
	ctWantUsageError(t, r, "bad storage", nil)
	if !strings.Contains(r.Stderr, "not well-formed") {
		t.Errorf("stderr %q", r.Stderr)
	}
	for name, args := range map[string][]string{
		"no title":         {"--space", "EX", "--file", good},
		"empty title":      {"--title", " ", "--space", "EX", "--file", good},
		"no place":         {"--title", "T", "--file", good},
		"both places":      {"--title", "T", "--space", "EX", "--parent", "1", "--file", good},
		"no file":          {"--title", "T", "--space", "EX"},
		"missing file":     {"--title", "T", "--space", "EX", "--file", good + ".none"},
		"bad format":       {"--title", "T", "--space", "EX", "--file", good, "--format", "wiki"},
		"-n with --apply":  {"--title", "T", "--space", "EX", "--file", good, "-n", "--apply"},
		"--dry-run, apply": {"--title", "T", "--space", "EX", "--file", good, "--dry-run", "--apply"},
		"a bad parent":     {"--title", "T", "--parent", "no id here", "--file", good},
	} {
		full := append([]string{"page", "create"}, args...)
		ctWantUsageError(t, ctRunCLI(t, full...), name, full)
	}
}

func TestPageCreateReadsStdin(t *testing.T) {
	in, err := os.CreateTemp(t.TempDir(), "stdin")
	if err != nil {
		t.Fatal(err)
	}
	in.WriteString("stdin text\n")
	in.Seek(0, 0)
	old := os.Stdin
	os.Stdin = in
	defer func() { os.Stdin = old }()
	r := ctRunCLI(t, "page", "create", "--title", "T", "--space", "EX", "--file", "-", "--format", "markdown", "--apply")
	if r.Code != 0 || r.Writes != 1 || !strings.Contains(lastBody(t), `"value":"<p>stdin text</p>"`) {
		t.Errorf("%+v %s", r, ctLastBodies)
	}
}

// ---- update ----

func TestPageUpdateTitleOnly(t *testing.T) {
	r := ctRunCLI(t, "page", "update", "100003", "--title", "New Title")
	if r.Code != 0 || r.Writes != 0 || r.Stdout != "would update page 100003 \"Example Page 1\" (v20 -> v21: title \"Example Page 1\" -> \"New Title\")\n" || r.Stderr != "dry run: add --apply to write\n" {
		t.Fatalf("%+v", r)
	}
	r = ctRunCLI(t, "page", "update", "100003", "--title", "New Title", "--apply")
	if r.Code != 0 || r.Writes != 1 || r.Stderr != "" || !strings.HasPrefix(r.Stdout, `updated page 100031 v3 "Example Page 22 probe" `) {
		t.Fatalf("%+v", r)
	}
	if got := lastBody(t); got != `PUT /wiki/api/v2/pages/100003/title {"status":"current","title":"New Title"}` {
		t.Errorf("body %s", got)
	}
}

func TestPageUpdateBodyIsOneFullPutWithTheNextVersion(t *testing.T) {
	f := wfile(t, "<p>new &amp; <b>body</b></p>")
	args := []string{"page", "update", "100003", "--file", f, "--format", "raw", "--message", "why", "--expected-version", "20"}
	r := ctRunCLI(t, args...)
	if r.Code != 0 || r.Writes != 0 || r.Stdout != "would update page 100003 \"Example Page 1\" (v20 -> v21: body 28 bytes)\n" {
		t.Fatalf("dry: %+v", r)
	}
	if !strings.Contains(r.Stderr, "warning: update drops") && r.Stderr != "dry run: add --apply to write\n" {
		t.Errorf("stderr %q", r.Stderr)
	}
	r = ctRunCLI(t, append(args, "--apply")...)
	if r.Code != 0 || r.Writes != 1 || !strings.HasPrefix(r.Stdout, "updated page 100031 v2 ") {
		t.Fatalf("apply: %+v", r)
	}
	want := `PUT /wiki/api/v2/pages/100003 {"id":"100003","status":"current","title":"Example Page 1","version":{"number":21,"message":"why"},"body":{"representation":"storage","value":"<p>new &amp; <b>body</b></p>"}}`
	if got := lastBody(t); got != want {
		t.Errorf("body\n got %s\nwant %s", got, want)
	}
	// body and title together, no message
	ctRunCLI(t, "page", "update", "100003", "--file", f, "--format", "raw", "--title", "Both", "--apply")
	want = `PUT /wiki/api/v2/pages/100003 {"id":"100003","status":"current","title":"Both","version":{"number":21},"body":{"representation":"storage","value":"<p>new &amp; <b>body</b></p>"}}`
	if got := lastBody(t); got != want {
		t.Errorf("body\n got %s\nwant %s", got, want)
	}
}

func storageOf(t *testing.T, fixture string) string {
	t.Helper()
	var d struct {
		Body struct{ Storage struct{ Value string } }
	}
	if err := json.Unmarshal(ctFixture(t, fixture), &d); err != nil {
		t.Fatal(err)
	}
	return d.Body.Storage.Value
}

func TestPageUpdateNothingToDoSendsNoWrite(t *testing.T) {
	cur := storageOf(t, "page-storage-2.json")
	f := wfile(t, cur)
	// the same body, and the same body with a macro-id the server adds
	withID := strings.Replace(cur, `ac:name="toc"`, `ac:name="toc" ac:macro-id="11111111-2222-4333-8444-555555555555"`, 1)
	if withID == cur {
		t.Fatal("test body has no toc macro to add an id to")
	}
	for name, args := range map[string][]string{
		"same body":           {"100005", "--file", f, "--format", "raw", "--apply"},
		"same body, new ids":  {"100005", "--file", wfile(t, withID), "--format", "raw", "--apply"},
		"same title":          {"100005", "--title", "Example Page 2", "--apply"},
		"same body and title": {"100005", "--file", f, "--format", "raw", "--title", "Example Page 2", "--apply"},
		"dry run says it too": {"100005", "--file", f, "--format", "raw"},
	} {
		r := ctRunCLI(t, append([]string{"page", "update"}, args...)...)
		if r.Code != 0 || r.Writes != 0 || r.Stdout != "" || !strings.HasPrefix(r.Stderr, "nothing to do: page 100005 already has this ") || strings.Contains(r.Stderr, "dry run") {
			t.Errorf("%s: %+v", name, r)
		}
	}
	r := ctRunCLI(t, "page", "update", "100005", "--title", "Example Page 2", "--json")
	if r.Stdout != `{"nothingToDo":true,"reason":"page 100005 already has this title"}`+"\n" {
		t.Errorf("json %q", r.Stdout)
	}
}

func TestPageUpdateExpectedVersionMismatch(t *testing.T) {
	f := wfile(t, "<p>x</p>")
	for _, extra := range [][]string{nil, {"--apply"}} {
		args := append([]string{"page", "update", "100003", "--file", f, "--format", "raw", "--expected-version", "19"}, extra...)
		r := ctRunCLI(t, args...)
		if r.Code != 1 || r.Writes != 0 || r.Stderr != "error: page 100003 is at version 20, not the expected 19: re-read it\n" {
			t.Errorf("%v: %+v", extra, r)
		}
	}
}

func TestPageUpdateStale409(t *testing.T) {
	f := wfile(t, "<p>x</p>")
	r := ctRunFull(t, ctOpts{putStale: true}, ctGoodToken, "page", "update", "100003", "--file", f, "--format", "raw", "--apply")
	if r.Code != 1 || r.Writes != 1 || r.Stdout != "" || !strings.HasSuffix(r.Stderr, "error: page changed: current version is 2; re-read it\n") {
		t.Errorf("%+v", r)
	}
}

func TestPageUpdateDroppedMacrosWarn(t *testing.T) {
	f := wfile(t, "just text\n")
	want := "warning: update drops 16 items: info, toc, expand (x6), image size (x8)\n"
	r := ctRunCLI(t, "page", "update", "100005", "--file", f, "--format", "markdown")
	if r.Code != 0 || r.Writes != 0 || r.Stderr != want+"dry run: add --apply to write\n" {
		t.Errorf("dry: %+v", r)
	}
	r = ctRunCLI(t, "page", "update", "100005", "--file", f, "--format", "markdown", "--apply")
	if r.Code != 0 || r.Writes != 1 || r.Stderr != want {
		t.Errorf("apply: %+v", r)
	}
	// raw gets the same warning: it says what the edit removes
	r = ctRunCLI(t, "page", "update", "100005", "--file", wfile(t, "<p>x</p>"), "--format", "raw")
	if !strings.HasPrefix(r.Stderr, "warning: update drops 16 items: info, toc, expand (x6), image size (x8)\n") {
		t.Errorf("raw: %+v", r)
	}
}

func TestPageUpdateLiveDoc(t *testing.T) {
	f := wfile(t, "<p>x</p>")
	for _, extra := range [][]string{nil, {"--apply"}} {
		args := append([]string{"page", "update", "100009", "--file", f, "--format", "raw"}, extra...)
		r := ctRunCLI(t, args...)
		if r.Code != 1 || r.Writes != 0 || !strings.HasPrefix(r.Stderr, "error: page 100009 is a live doc at version 2: pass --expected-version 2") {
			t.Errorf("%v: %+v", extra, r)
		}
	}
	r := ctRunCLI(t, "page", "update", "100009", "--file", f, "--format", "raw", "--expected-version", "2")
	if r.Code != 0 || r.Writes != 0 || r.Stderr != "warning: page 100009 is a live doc: a full-body replace can overwrite concurrent real-time edits\ndry run: add --apply to write\n" ||
		!strings.HasPrefix(r.Stdout, "would update live 100009 ") {
		t.Errorf("dry: %+v", r)
	}
	r = ctRunCLI(t, "page", "update", "100009", "--file", f, "--format", "raw", "--expected-version", "2", "--apply")
	if r.Code != 0 || r.Writes != 1 || !strings.HasPrefix(r.Stdout, "updated live 100031 ") || r.Stderr != "" {
		t.Errorf("apply: %+v", r)
	}
	if !strings.Contains(lastBody(t), `"version":{"number":3}`) {
		t.Errorf("body %s", lastBody(t))
	}
}

func TestPageUpdateRefusals(t *testing.T) {
	f := wfile(t, "<p>x</p>")
	r := ctRunCLI(t, "page", "update", "100032", "--file", f, "--format", "raw", "--apply")
	if r.Code != 1 || r.Writes != 0 || r.Stderr != "error: page 100032 is in the trash: nothing was changed\n" {
		t.Errorf("trashed: %+v", r)
	}
	r = ctRunFull(t, ctOpts{pageStatus: "archived"}, ctGoodToken, "page", "update", "100003", "--file", f, "--format", "raw", "--apply")
	if r.Code != 1 || r.Writes != 0 || r.Stderr != "error: page 100003 is archived; only current pages can be updated\n" {
		t.Errorf("archived: %+v", r)
	}
	r = ctRunCLI(t, "page", "update", "999999", "--file", f, "--format", "raw", "--apply")
	if r.Code != 1 || r.Writes != 0 || r.Stderr != "error: page 999999 not found or not visible to this account\n" {
		t.Errorf("missing: %+v", r)
	}
}

func TestPageUpdateUsageErrorsDoNoWork(t *testing.T) {
	good := wfile(t, "<p>x</p>")
	for name, args := range map[string][]string{
		"nothing to change": {"100003"},
		"empty title":       {"100003", "--title", ""},
		"bad version":       {"100003", "--title", "T", "--expected-version", "0"},
		"-n --apply":        {"100003", "--title", "T", "-n", "--apply"},
		"bad markdown":      {"100003", "--file", wfile(t, "text[^1]\n\n[^1]: n\n"), "--format", "markdown"},
		"bad storage":       {"100003", "--file", wfile(t, "<p>"), "--format", "raw"},
		"missing file":      {"100003", "--file", good + ".none"},
		"foreign page URL":  {"https://other.example.com/wiki/spaces/EX/pages/100003/T", "--title", "T"},
		"a folder URL":      {"{SITE}/wiki/spaces/EX/folder/100030", "--title", "T"},
		"bare title":        {"Some title", "--title", "T"},
	} {
		full := append([]string{"page", "update"}, args...)
		ctWantUsageError(t, ctRunCLI(t, full...), name, full)
	}
}

func TestPageUpdateReadsStdin(t *testing.T) {
	in, err := os.CreateTemp(t.TempDir(), "stdin")
	if err != nil {
		t.Fatal(err)
	}
	in.WriteString("<p>from stdin</p>")
	in.Seek(0, 0)
	old := os.Stdin
	os.Stdin = in
	defer func() { os.Stdin = old }()
	r := ctRunCLI(t, "page", "update", "100003", "--file", "-", "--format", "raw", "--apply")
	if r.Code != 0 || r.Writes != 1 || !strings.Contains(lastBody(t), `"value":"<p>from stdin</p>"`) {
		t.Errorf("%+v %s", r, ctLastBodies)
	}
}

func TestPageUpdateMessageNeedsABody(t *testing.T) {
	r := ctRunCLI(t, "page", "update", "100003", "--title", "New", "--message", "m")
	if !strings.Contains(r.Stderr, "warning: --message is not recorded by a title-only update") {
		t.Errorf("%+v", r)
	}
}

// update keeps raw as its default: markdown text is refused with a hint.
func TestPageUpdateDefaultFormatIsRaw(t *testing.T) {
	md := wfile(t, "# Head\n\ntext\n")
	args := []string{"page", "update", "100003", "--file", md, "--apply"}
	r := ctRunCLI(t, args...)
	ctWantUsageError(t, r, "markdown as raw", args)
	if !strings.Contains(r.Stderr, "use --format markdown") {
		t.Errorf("no hint in %q", r.Stderr)
	}
	r = ctRunCLI(t, "page", "update", "100003", "--file", wfile(t, "<p>unclosed"), "--apply")
	ctWantUsageError(t, r, "bad raw", nil)
	if !strings.Contains(r.Stderr, "use --format markdown") {
		t.Errorf("no hint in %q", r.Stderr)
	}
}

// create defaults to markdown: a bare markdown file is converted; raw needs --format raw.
func TestPageCreateDefaultFormatIsMarkdown(t *testing.T) {
	r := ctRunCLI(t, "page", "create", "--title", "T", "--space", "EX", "--file", wfile(t, "# Head\n\ntext\n"), "--apply")
	if r.Code != 0 || r.Writes != 1 || !strings.Contains(lastBody(t), `"value":"<h1>Head</h1><p>text</p>"`) {
		t.Errorf("%+v %s", r, ctLastBodies)
	}
	args := []string{"page", "create", "--title", "T", "--space", "EX", "--file", wfile(t, "<p>raw</p>"), "--apply"}
	r = ctRunCLI(t, args...)
	ctWantUsageError(t, r, "xhtml as markdown", args)
	if !strings.Contains(r.Stderr, "use --format raw") {
		t.Errorf("no hint in %q", r.Stderr)
	}
	r = ctRunCLI(t, append(args, "--format", "raw")...)
	if r.Code != 0 || r.Writes != 1 {
		t.Errorf("raw: %+v", r)
	}
}

// storage is the old name of raw: refused, with no alias.
func TestFormatStorageWasRenamedToRaw(t *testing.T) {
	f := wfile(t, "<p>x</p>")
	for _, args := range [][]string{
		{"page", "view", "100003", "--format", "storage"},
		{"page", "create", "--title", "T", "--space", "EX", "--file", f, "--format", "storage", "--apply"},
		{"page", "update", "100003", "--file", f, "--format", "storage", "--apply"},
	} {
		r := ctRunCLI(t, args...)
		ctWantUsageError(t, r, "storage", args)
		if !strings.Contains(r.Stderr, "--format storage was renamed to raw") {
			t.Errorf("%v: stderr %q", args, r.Stderr)
		}
	}
}

func TestPageViewBodyOnlyRoundTrip(t *testing.T) {
	v := ctRunCLI(t, "page", "view", "100005", "--format", "raw", "--body-only")
	if v.Code != 0 || v.Stderr != "" || strings.HasPrefix(v.Stdout, "id:") || v.Stdout == "" {
		t.Fatalf("view: %+v", v)
	}
	var page struct {
		Body struct{ Storage struct{ Value string } }
	}
	json.Unmarshal(ctFixture(t, "page-storage-2.json"), &page)
	if page.Body.Storage.Value != "" && v.Stdout != page.Body.Storage.Value {
		t.Errorf("body not byte-exact: %d vs %d bytes", len(v.Stdout), len(page.Body.Storage.Value))
	}
	r := ctRunCLI(t, "page", "update", "100005", "--file", wfile(t, v.Stdout), "--apply")
	if r.Code != 0 || r.Writes != 0 || !strings.Contains(r.Stderr, "nothing to do") {
		t.Errorf("update: %+v", r)
	}
}

func TestPageViewBodyOnlyUsageErrors(t *testing.T) {
	for name, args := range map[string][]string{
		"two pages": {"page", "view", "100003", "100005", "--body-only"},
		"json":      {"page", "view", "100003", "--body-only", "--json"},
		"max-bytes": {"page", "view", "100003", "--body-only", "--max-bytes", "10"},
		"max 0":     {"page", "view", "100003", "--body-only", "--max-bytes", "0"},
	} {
		ctWantUsageError(t, ctRunCLI(t, args...), name, args)
	}
	r := ctRunCLI(t, "page", "view", "100005", "--body-only")
	if r.Code != 0 || strings.HasPrefix(r.Stdout, "id:") || !strings.HasSuffix(r.Stdout, "\n") || strings.HasSuffix(r.Stdout, "\n\n") || strings.Contains(r.Stderr, "cut") {
		t.Errorf("markdown body-only: %+v", r)
	}
}

func strippedView(t *testing.T, id string) string {
	t.Helper()
	r := ctRunCLI(t, "page", "view", id, "--format", "stripped", "--body-only")
	if r.Code != 0 || r.Stderr != "" || strings.HasPrefix(r.Stdout, "id:") {
		t.Fatalf("view %s: %+v", id, r)
	}
	return r.Stdout
}

// view --body-only then update with no edit is "nothing to do", for every
// fixture page, in stripped and in raw.
func TestStrippedAndRawRoundTripIsNothingToDo(t *testing.T) {
	for _, id := range []string{"100003", "100005", "100007", "100009"} {
		for _, format := range []string{"stripped", "raw"} {
			v := ctRunCLI(t, "page", "view", id, "--format", format, "--body-only")
			if v.Code != 0 || v.Stdout == "" && id != "100009" {
				t.Fatalf("%s %s: %+v", id, format, v)
			}
			args := []string{"page", "update", id, "--file", wfile(t, v.Stdout), "--format", format, "--apply"}
			if id == "100009" {
				args = append(args, "--expected-version", "2")
			}
			r := ctRunCLI(t, args...)
			if r.Code != 0 || r.Writes != 0 || !strings.Contains(r.Stderr, "nothing to do") || strings.Contains(r.Stderr, "drops") {
				t.Errorf("%s %s: %+v", id, format, r)
			}
		}
	}
}

func TestStrippedViewIsTheRawViewWithoutIDs(t *testing.T) {
	raw := ctRunCLI(t, "page", "view", "100007", "--format", "raw", "--body-only").Stdout
	got := strippedView(t, "100007")
	if got != convert.Strip(raw) || len(got) >= len(raw) {
		t.Errorf("stripped %d bytes, raw %d", len(got), len(raw))
	}
	if strings.Contains(got, "ac:inline-comment-marker") != strings.Contains(raw, "ac:inline-comment-marker") {
		t.Errorf("the comment marker must survive")
	}
}

func TestStrippedEditSendsOnePutWithTheEditedBody(t *testing.T) {
	old := strippedView(t, "100005")
	r := ctRunCLI(t, "page", "update", "100005", "--file", wfile(t, "<p>Added line</p>"+old), "--format", "stripped", "--apply")
	if r.Code != 0 || r.Writes != 1 || strings.Contains(r.Stderr, "drops") {
		t.Fatalf("%+v", r)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.Encode("<p>Added line</p>" + old)
	want := `"value":` + strings.TrimSpace(buf.String())
	if got := lastBody(t); !strings.HasPrefix(got, "PUT /wiki/api/v2/pages/100005 ") || !strings.Contains(got, want) {
		t.Errorf("body %.300s\nwant it to contain %.200s", got, want)
	}
}

func TestInlineCommentAnchorLossIsWarned(t *testing.T) {
	for _, format := range []string{"stripped", "raw"} {
		r := ctRunCLI(t, "page", "update", "100007", "--file", wfile(t, "<p>just text</p>"), "--format", format)
		if r.Code != 0 || !strings.Contains(r.Stderr, "inline comment anchor") || strings.Contains(r.Stderr, "inline-comment-marker") {
			t.Errorf("%s: %+v", format, r)
		}
	}
	r := ctRunCLI(t, "page", "update", "100007", "--file", wfile(t, "just text\n"), "--format", "markdown")
	if !strings.Contains(r.Stderr, "inline comment anchor") {
		t.Errorf("markdown: %+v", r)
	}
	// keeping the marker keeps the anchor: no such warning
	r = ctRunCLI(t, "page", "update", "100007", "--file", wfile(t, strippedView(t, "100007")+"<p>Tail</p>"), "--format", "stripped")
	if strings.Contains(r.Stderr, "inline comment anchor") {
		t.Errorf("anchor kept but warned: %+v", r)
	}
}

func TestStrippedCutWarnsNotToUpdate(t *testing.T) {
	r := ctRunCLI(t, "page", "view", "100003", "--format", "stripped", "--max-bytes", "200")
	if !strings.Contains(r.Stderr, "body cut at") || !strings.Contains(r.Stderr, "do not use it for page update") {
		t.Errorf("%+v", r)
	}
}

func TestStrippedBodyIsCheckedAsStorage(t *testing.T) {
	args := []string{"page", "update", "100005", "--file", wfile(t, "<p>unclosed"), "--format", "stripped", "--apply"}
	ctWantUsageError(t, ctRunCLI(t, args...), "bad stripped", args)
	args = []string{"page", "update", "100005", "--file", wfile(t, "# markdown"), "--format", "stripped", "--apply"}
	r := ctRunCLI(t, args...)
	ctWantUsageError(t, r, "markdown as stripped", args)
	if !strings.Contains(r.Stderr, "use --format markdown") {
		t.Errorf("no hint: %q", r.Stderr)
	}
}

func TestFormatHybridIsAnUnknownFormat(t *testing.T) {
	f := wfile(t, "<p>x</p>")
	for _, args := range [][]string{
		{"page", "view", "100003", "--format", "hybrid"},
		{"page", "create", "--title", "T", "--space", "EX", "--file", f, "--format", "hybrid", "--apply"},
		{"page", "update", "100003", "--file", f, "--format", "hybrid", "--apply"},
	} {
		r := ctRunCLI(t, args...)
		ctWantUsageError(t, r, "hybrid", args)
		if !strings.Contains(r.Stderr, "--format must be markdown, stripped or raw") {
			t.Errorf("%v: %q", args, r.Stderr)
		}
	}
}

const codeBody = `<p>Intro</p><ac:structured-macro ac:name="code"><ac:plain-text-body><![CDATA[x := 1]]></ac:plain-text-body></ac:structured-macro><p>Tail</p>`

// raw and stripped are exact edits: losing a code macro is reported.
func TestDeletedCodeMacroWarnsInRawAndStripped(t *testing.T) {
	o := ctOpts{pageBody: codeBody}
	for _, format := range []string{"raw", "stripped"} {
		r := ctRunFull(t, o, ctGoodToken, "page", "update", "100003", "--file", wfile(t, "<p>Intro</p><p>Tail</p>"), "--format", format)
		if r.Code != 0 || !strings.Contains(r.Stderr, "warning: update drops 1 items: code\n") {
			t.Errorf("%s: %+v", format, r)
		}
	}
	r := ctRunFull(t, o, ctGoodToken, "page", "update", "100003", "--file", wfile(t, codeBody+"<p>More</p>"), "--format", "raw")
	if strings.Contains(r.Stderr, "drops") {
		t.Errorf("kept code macro warned: %+v", r)
	}
}
