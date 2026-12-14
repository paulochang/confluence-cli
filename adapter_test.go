package main

// Copy as adapter_test.go. This is the only contract-test file a tool edits.
// Everything the other templates need to know about the CLI is here. Each
// `// ADAPT:` comment marks a value or a function to change; the rest can stay.
// The templates prefix their own identifiers with ct/CT, so they don't collide
// with the CLI's names.

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/paulochang/confluence-cli/internal/config"
)

// TestMain keeps every test away from the real macOS keychain.
func TestMain(m *testing.M) {
	config.Keychain = nil
	os.Exit(m.Run())
}

// Where things live, relative to the directory the tests run in (the package
// directory).
const (
	ctCLIName       = "cfl"       // ADAPT: the binary name, as it appears in `cfl ...` examples
	ctSkillDir      = "skill/cfl" // ADAPT: the skill folder holding SKILL.md and references/
	ctReadmePath    = "README.md" // ADAPT: "" when there is no README to check
	ctVersionPath   = "VERSION"   // ADAPT
	ctChangelogPath = "CHANGELOG.md"
)

// Conventions, with the plugin's defaults.
const (
	ctUsageExit            = 2                 // ADAPT: the exit code of a usage error (a mistyped command line)
	ctCommandsHeader       = "Commands:"       // ADAPT: the root help line that starts the command list (ends at a blank line)
	ctEnvPrefix            = "Environment:"    // ADAPT: the help line naming every environment variable the tool reads
	ctUnknownFlagText      = "unknown flag"    // ADAPT: what the parser's error says for an unknown flag
	ctApplyFlag            = "--apply"         // ADAPT: the flag that turns a write's dry run into a write
	ctMoreLinePrefix       = "more: "          // the stderr status line of a capped list
	ctEmptyLine            = "no results"      // the stderr line of an empty result
	ctDryRunLine           = "dry run:"        // the stderr prefix of a dry run
	ctSkillUnprefixedSpans = false             // ADAPT: true when the skill names commands in spans without the tool name (`pr view ID` after `tool pr list`); the default needs `tool pr view`
	ctSkillBudget          = 6000              // ADAPT: bytes allowed for SKILL.md (references/ are not counted)
	ctGoldenDir            = "testdata/golden" // golden outputs live here; regenerate with: go test -run Golden -update-golden
)

// ctHelpFlagRe finds the flags a leaf's -h lists. Group 1 is the flag's long
// name, group 2 the value placeholder (empty for a bool flag).
// ADAPT: match your help layout. This one reads `  --limit N   text` lines.
var ctHelpFlagRe = regexp.MustCompile(`(?m)^  --([a-z][a-z0-9-]*)(?: ([A-Z][A-Z0-9_]*))?  `)

var (
	// ctGlobalFlags are flags that exist outside the leaves (root --version).
	// ADAPT
	ctGlobalFlags = []string{"help", "version", "insecure", "ca-file"} // the last two: added to every connecting leaf by dispatch (tls_test.go)
	// ctCommonFlags are registered on every leaf but may be left off the root
	// usage lines. ADAPT: none here.
	ctCommonFlags = []string{}
	// ctEnvNotConfig lists variables the code reads that are not configuration
	// and so need not be on the Environment line: caller attribution for a
	// usage log (the agent-detection variables the usage log reads). A kill-switch or any
	// other variable that changes behaviour (the usage log's off switch) IS
	// configuration and stays on the line. ADAPT: empty by default.
	ctEnvNotConfig = []string{}
	// ctOtherFlags are flags of other programs that the docs mention (a `git`
	// or `curl` example). ADAPT: keep empty unless a doc needs one.
	ctOtherFlags = []string{}
)

// ctHelpBudget is the byte budget of -h output for a node: the root (empty
// path), a group or a leaf. ADAPT: set the numbers per tool.
func ctHelpBudget(path []string) int {
	switch len(path) {
	case 0:
		return 1836 // 7c: comment add and label add|remove added 86 bytes over 1600; step 8: +40 for the default config path; step 9: +96 for stripped in four format lists, the page find rule and the --insecure/--ca-file line
	case 1:
		return 800
	}
	return 900
}

// ctLeafList describes every runnable leaf command. Keep it in step with the
// dispatcher (the drift test fails when a leaf is missing from here or from
// the root help).
func ctLeafList() []ctLeaf {
	return []ctLeaf{
		{
			Path:    []string{"version"},
			FlagSet: func() *flag.FlagSet { return ctFlagSetOf("version") },
			MaxArgs: 0,
			Kind:    "other",
			Golden:  true,
		},
		{
			Path:    []string{"page", "view"},
			FlagSet: func() *flag.FlagSet { return ctFlagSetOf("page view") },
			MinArgs: 1,
			MaxArgs: -1,
			Args:    []string{"100009"}, // the live doc: its body is one empty paragraph
			Kind:    "read",
			JSON:    true,
			Golden:  true,
		},
		{
			Path:      []string{"page", "find"},
			FlagSet:   func() *flag.FlagSet { return ctFlagSetOf("page find") },
			MinArgs:   0,
			MaxArgs:   -1,
			Args:      []string{"macro"},
			Kind:      "list",
			JSON:      true,
			Golden:    true,
			CapArgs:   []string{"--limit", "1"},
			EmptyArgs: []string{"--space", "NOPE"}, // the fake finds nothing in an unknown space
		},
		{
			Path:      []string{"page", "recent"},
			FlagSet:   func() *flag.FlagSet { return ctFlagSetOf("page recent") },
			MaxArgs:   0,
			Kind:      "list",
			JSON:      true,
			Golden:    true,
			CapArgs:   []string{"--limit", "1"},
			EmptyArgs: []string{"--space", "NOPE"},
		},
		{
			Path:    []string{"page", "children"},
			FlagSet: func() *flag.FlagSet { return ctFlagSetOf("page children") },
			MinArgs: 1,
			MaxArgs: 1,
			Args:    []string{"100011"}, // the space homepage: two real children and a made-up folder
			Kind:    "list",
			JSON:    true,
			Golden:  true,
			CapArgs: []string{"--limit", "1"},
		},
		{
			Path:    []string{"page", "ancestors"},
			FlagSet: func() *flag.FlagSet { return ctFlagSetOf("page ancestors") },
			MinArgs: 1,
			MaxArgs: 1,
			Args:    []string{"100003"},
			Kind:    "read", // not paged: no cap, and an empty chain is covered by its own test
			JSON:    true,
			Golden:  true,
		},
		{
			Path:      []string{"page", "create"},
			FlagSet:   func() *flag.FlagSet { return ctFlagSetOf("page create") },
			MaxArgs:   0,
			WriteArgs: []string{"--title", "Created Page", "--space", "EX", "--file", "testdata/page-body.md", "--format", "markdown"},
			Kind:      "write",
			JSON:      true,
			Golden:    true,
		},
		{
			Path:      []string{"page", "update"},
			FlagSet:   func() *flag.FlagSet { return ctFlagSetOf("page update") },
			MinArgs:   1,
			MaxArgs:   1,
			Args:      []string{"100003"},
			WriteArgs: []string{"--title", "Renamed Page"},
			Kind:      "write",
			JSON:      true,
			Golden:    true,
		},
		{
			Path:      []string{"page", "move"},
			FlagSet:   func() *flag.FlagSet { return ctFlagSetOf("page move") },
			MinArgs:   1,
			MaxArgs:   1,
			Args:      []string{"100065"}, // probe page under folder 100030
			WriteArgs: []string{"--after", "100061"},
			Kind:      "write",
			JSON:      true,
			Golden:    true,
		},
		{
			Path:    []string{"page", "delete"},
			FlagSet: func() *flag.FlagSet { return ctFlagSetOf("page delete") },
			MinArgs: 1,
			MaxArgs: -1,
			Args:    []string{"100065"},
			Kind:    "write",
			JSON:    true,
			Golden:  true,
		},
		{
			Path:    []string{"comment", "list"},
			FlagSet: func() *flag.FlagSet { return ctFlagSetOf("comment list") },
			MinArgs: 1,
			MaxArgs: 1,
			Args:    []string{"100031"}, // made-up page with a reply and an unknown author
			Kind:    "list",
			JSON:    true,
			Golden:  true,
			CapArgs: []string{"--limit", "1"},
		},
		{
			Path:      []string{"comment", "add"},
			FlagSet:   func() *flag.FlagSet { return ctFlagSetOf("comment add") },
			MinArgs:   1,
			MaxArgs:   1,
			Args:      []string{"100061"},
			WriteArgs: []string{"--body", "A **bold** remark"},
			Kind:      "write",
			JSON:      true,
			Golden:    true,
		},
		{
			Path:    []string{"attachment", "list"},
			FlagSet: func() *flag.FlagSet { return ctFlagSetOf("attachment list") },
			MinArgs: 1,
			MaxArgs: 1,
			Args:    []string{"100005"},
			Kind:    "list",
			JSON:    true,
			Golden:  true,
			CapArgs: []string{"--limit", "1"},
		},
		{
			Path:    []string{"attachment", "download"},
			FlagSet: func() *flag.FlagSet { return ctFlagSetOf("attachment download") },
			MinArgs: 0, // IDs or --page: the command checks that
			MaxArgs: -1,
			Args:    []string{"att100019"},
			// It writes local files but sends only GETs: "read" (a "write" leaf is a Confluence
			// write behind --apply). Every generic call is a dry run, so none writes a file.
			WriteArgs: []string{"--dry-run"},
			Kind:      "read",
			JSON:      true,
			Golden:    true,
		},
		{
			Path:    []string{"attachment", "upload"},
			FlagSet: func() *flag.FlagSet { return ctFlagSetOf("attachment upload") },
			MinArgs: 2,
			MaxArgs: 2,
			Args:    []string{"100061", "testdata/upload-sample.txt"}, // a name page 100061 does not have
			Kind:    "write",
			JSON:    true,
			Golden:  true,
		},
		{
			Path:    []string{"label", "list"},
			FlagSet: func() *flag.FlagSet { return ctFlagSetOf("label list") },
			MinArgs: 1,
			MaxArgs: 1,
			Args:    []string{"100031"}, // made-up page with two labels
			Kind:    "list",
			JSON:    true,
			Golden:  true,
			CapArgs: []string{"--limit", "1"},
		},
		{
			Path:    []string{"label", "add"},
			FlagSet: func() *flag.FlagSet { return ctFlagSetOf("label add") },
			MinArgs: 2,
			MaxArgs: -1,
			Args:    []string{"100061", "New-Label"}, // the fake's page 100061 has two labels
			Kind:    "write",
			JSON:    true,
			Golden:  true,
		},
		{
			Path:    []string{"label", "remove"},
			FlagSet: func() *flag.FlagSet { return ctFlagSetOf("label remove") },
			MinArgs: 2,
			MaxArgs: -1,
			Args:    []string{"100061", "example-label"},
			Kind:    "write",
			JSON:    true,
			Golden:  true,
		},
		{
			Path:    []string{"api", "search"},
			FlagSet: func() *flag.FlagSet { return ctFlagSetOf("api search") },
			MinArgs: 1,
			MaxArgs: -1,
			Args:    []string{"attachments"},
			Kind:    "list",
			JSON:    true,
			Golden:  true,
			CapArgs: []string{"--limit", "1"},
			// no EmptyArgs: no hit is an error (exit 1), not an empty list
		},
		{
			Path:    []string{"api", "describe"},
			FlagSet: func() *flag.FlagSet { return ctFlagSetOf("api describe") },
			MinArgs: 2,
			MaxArgs: 2,
			Args:    []string{"GET", "/wiki/api/v2/spaces"},
			Kind:    "read",
			JSON:    true,
			Golden:  true,
		},
		{
			Path:    []string{"api", "get"},
			FlagSet: func() *flag.FlagSet { return ctFlagSetOf("api get") },
			MinArgs: 1,
			MaxArgs: 1,
			Args:    []string{"/wiki/api/v2/spaces/100002"},
			Kind:    "read",
			Golden:  true,
		},
		{
			Path:      []string{"api", "post"},
			FlagSet:   func() *flag.FlagSet { return ctFlagSetOf("api post") },
			MinArgs:   1,
			MaxArgs:   1,
			Args:      []string{"/wiki/api/v2/pages"},
			WriteArgs: []string{"--dry-run"}, // api writes are sent unless --dry-run, so the generic calls are dry runs
			Kind:      "other",
			Golden:    true,
		},
		{
			Path:      []string{"api", "put"},
			FlagSet:   func() *flag.FlagSet { return ctFlagSetOf("api put") },
			MinArgs:   1,
			MaxArgs:   1,
			Args:      []string{"/wiki/api/v2/pages"},
			WriteArgs: []string{"--dry-run"}, // api writes are sent unless --dry-run, so the generic calls are dry runs
			Kind:      "other",
			Golden:    true,
		},
		{
			Path:      []string{"api", "delete"},
			FlagSet:   func() *flag.FlagSet { return ctFlagSetOf("api delete") },
			MinArgs:   1,
			MaxArgs:   1,
			Args:      []string{"/wiki/api/v2/pages"},
			WriteArgs: []string{"--dry-run"}, // api writes are sent unless --dry-run, so the generic calls are dry runs
			Kind:      "other",
			Golden:    true,
		},
		{
			Path:    []string{"check"},
			FlagSet: func() *flag.FlagSet { return ctFlagSetOf("check") },
			MaxArgs: 0,
			Kind:    "read",
			JSON:    true,
			Golden:  true,
		},
		{
			// With no --token-stdin every generic call is a usage error, so
			// login sends nothing and saves nothing here; login_test.go
			// covers the real runs with a fake keychain.
			Path:    []string{"login"},
			FlagSet: func() *flag.FlagSet { return ctFlagSetOf("login") },
			MaxArgs: 0,
			Kind:    "other",
		},
		{
			Path:      []string{"space", "list"},
			FlagSet:   func() *flag.FlagSet { return ctFlagSetOf("space list") },
			MaxArgs:   0,
			Kind:      "list",
			JSON:      true,
			Golden:    true,
			CapArgs:   []string{"--limit", "1"},
			EmptyArgs: []string{"--type", "personal"}, // the default fake sees no personal spaces (see ctRunCLI)
		},
	}
}

// ctFlagSetOf builds the leaf's FlagSet the way the CLI does.
func ctFlagSetOf(name string) *flag.FlagSet {
	var o options
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	leaves[name].flags(fs, &o)
	// the flags -h leaves out (-n, --dry-run next to --apply) are accepted but not listed
	listed := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.VisitAll(func(f *flag.Flag) {
		if !hiddenFlag(fs, f) {
			listed.Var(f.Value, f.Name, f.Usage)
		}
	})
	return listed
}

// ctSampleValue is a value to give a non-bool flag when the tests only need
// the parser to accept it. ADAPT: return something valid for flags that
// validate their value.
func ctSampleValue(leaf ctLeaf, flagName string) string {
	if flagName == "limit" {
		return "1"
	}
	return "x"
}

// ctRunCLI runs the CLI in-process against the counting fake (ctFake) with a
// valid token. Each call starts from a fresh fake, so one call never leaks into
// the next.
//
// The default fake models an account with no personal space visible: a call
// that asks for "personal" gets an empty list (the EmptyArgs of space list).
// Use ctRunFull for a fake that has one.
func ctRunCLI(t *testing.T, args ...string) ctResult {
	t.Helper()
	noPersonal := false
	for _, a := range args {
		noPersonal = noPersonal || a == "personal"
	}
	return ctRunFull(t, ctOpts{noPersonal: noPersonal}, ctGoodToken, args...)
}

// ctLastRequests is "METHOD /path?query" of every request the last ctRunCLI or
// ctRunFull made, for tests that assert what was sent.
var ctLastRequests []string

// ctLastBodies is "METHOD /path body" of every request with a body, same scope.
var ctLastBodies []string

// ctOpts shapes the fake.
type ctOpts struct {
	noPersonal  bool
	foreignNext string // search: the next link of the first page is absolute on this host (a second fake that must stay unrequested)
	pageBody    string // when set, page 100003 carries this storage body (made up)
	bigPage     bool   // page 100003 carries ctBigStorage instead of its fixture body (made up: the fixture is under the 32 KB markdown cap)

	usersBulkFails bool // POST /users-bulk answers 500
	titlesFail     bool // GET /pages?id=... (ancestor titles) answers 500

	// attachment download: the answer to GET .../attachment/{id}/download (nil: the
	// test fails when it is asked) and made-up GET /attachments/{id} answers
	// (id -> JSON object), served after the two real ones.
	download http.HandlerFunc
	attExtra map[string]string

	// page writes: createFails400 answers POST /pages with the duplicate-title 400;
	// race makes the first lookup of this title (in space 100002) find nothing and
	// the later ones find page 100077; putStale answers PUT /pages/{id} with the 409.
	createFails400 bool
	race           string
	putStale       bool
	pageStatus     string // GET /pages/100003 answers this status instead of current

	// page move and delete: moveErr makes PUT .../move/... answer a real v1 refusal
	// (loop, self, source, target, targettrashed); deleteRace answers DELETE /pages/{id}
	// with the 404 of a trashed page and shows the page as trashed from then on.
	moveErr    string
	deleteRace bool

	// comment add and labels: commentErr makes POST footer-comments answer a real
	// refusal (trashed, malformed, empty); labelErr does the same for POST label
	// (colon, empty, trashed); labelDeleteFails makes DELETE label of that name
	// answer 500; labelRace makes it answer the 404 of an absent label although the
	// read showed it (a race).
	commentErr       string
	labelErr         string
	labelDeleteFails string
	labelRace        bool

	// attachment upload: uploadErr makes PUT .../child/attachment answer a real
	// refusal (trashed, missing, nofile); attListExtra rows are appended to the
	// attachments of page 100005 (made-up JSON objects, see ctAttRow).
	uploadErr      string // also "boom" (503) and "429"
	uploadRedirect string // the PUT answers 307 to this host (a second fake that must stay unrequested)
	attListExtra   []string
}

const ctGoodToken = "good-token-1234"

// ctRunFull is ctRunCLI with fake options and a chosen CONFLUENCE_TOKEN. The CLI reaches
// the fake only through its own configuration (CONFLUENCE_* with no keychain
// login, CFL_CONFIG pointing at a file that does not exist); the keychain is
// nil (TestMain), so neither the real keychain nor the user's config is read.
func ctRunFull(t *testing.T, opts ctOpts, token string, args ...string) ctResult {
	t.Helper()
	f := ctSetupFake(t, opts, token)
	args = append([]string(nil), args...)
	for i := range args { // {SITE} stands for the fake's URL
		args[i] = strings.ReplaceAll(args[i], "{SITE}", f.srv.URL)
	}
	var out, errb bytes.Buffer
	code := run(args, &out, &errb)
	f.mu.Lock()
	ctLastRequests = append([]string(nil), f.reqs...)
	ctLastBodies = append([]string(nil), f.bodies...)
	ctLastUploads = append([]ctUpload(nil), f.uploads...)
	f.mu.Unlock()
	// The fake's port changes per run: goldens see a fixed host instead.
	fixed := func(b bytes.Buffer) string {
		return strings.ReplaceAll(b.String(), f.srv.URL, "https://example.atlassian.net")
	}
	return ctResult{Stdout: fixed(out), Stderr: fixed(errb), Code: code,
		Work: int(f.work.Load()), Writes: int(f.writes.Load())}
}

// ctSetupFake starts a fake and points the CLI's configuration at it.
func ctSetupFake(t *testing.T, opts ctOpts, token string) *ctFake {
	t.Helper()
	f := newCtFake(t, opts)
	t.Setenv("CFL_CONFIG", filepath.Join(t.TempDir(), "none.json"))
	t.Setenv("CONFLUENCE_URL", f.srv.URL)
	t.Setenv("CONFLUENCE_EMAIL", "ann@example.com")
	t.Setenv("CONFLUENCE_TOKEN", token)
	return f
}

// ctFake is a counting Confluence fake serving the sanitised probe fixtures in
// testdata/confluence. Work counts requests, Writes the non-GET ones. A request
// it does not expect fails the test.
type ctFake struct {
	srv          *httptest.Server
	work, writes atomic.Int64
	opts         ctOpts
	reqs         []string // "GET /path?query" of every request, for tests that assert them
	bodies       []string // "POST /path body" of every request that had a body
	mu           sync.Mutex
	raced        bool
	gone         map[string]bool     // deleteRace: pages that read as trashed now
	labels       map[string][]string // page id -> global label names, changed by POST and DELETE label
	uploads      []ctUpload          // every attachment upload the fake saw
}

func newCtFake(t *testing.T, opts ctOpts) *ctFake {
	t.Helper()
	f := &ctFake{opts: opts, gone: map[string]bool{}, labels: ctSeedLabels()}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.work.Add(1)
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.reqs = append(f.reqs, r.Method+" "+r.URL.RequestURI())
		if len(body) > 0 {
			f.bodies = append(f.bodies, r.Method+" "+r.URL.Path+" "+string(body))
		}
		f.mu.Unlock()
		// users-bulk is a POST that only reads: it is not a write.
		if r.Method != "GET" && r.URL.Path != "/wiki/api/v2/users-bulk" {
			f.writes.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/_edge/tenant_info":
			w.WriteHeader(404) // no gateway route in the fake
		case !strings.HasPrefix(r.Header.Get("Authorization"), "Basic ") || !ctAuthOK(r):
			w.WriteHeader(403) // what Confluence answers to any bad credential (probe 2026-12-14)
			w.Write(ctFixture(t, "error-403-cannot-access.json"))
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/wiki/api/v2/attachments/"):
			f.attachment(t, w, strings.TrimPrefix(r.URL.Path, "/wiki/api/v2/attachments/"))
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/wiki/rest/api/content/") && strings.HasSuffix(r.URL.Path, "/download"):
			if f.opts.download == nil {
				t.Errorf("unexpected download request %s", r.URL.Path)
				w.WriteHeader(500)
				return
			}
			f.opts.download(w, r)
		case r.Method == "POST" && r.URL.Path == "/wiki/api/v2/pages":
			f.createPage(t, w, body)
		case r.Method == "PUT" && strings.HasPrefix(r.URL.Path, "/wiki/rest/api/content/") && strings.Contains(r.URL.Path, "/move/"):
			f.movePage(t, w)
		case r.Method == "DELETE" && strings.HasPrefix(r.URL.Path, "/wiki/api/v2/pages/"):
			if f.opts.deleteRace {
				f.mu.Lock()
				f.gone[strings.TrimPrefix(r.URL.Path, "/wiki/api/v2/pages/")] = true
				f.mu.Unlock()
				w.WriteHeader(404)
				w.Write(ctFixture(t, "page-delete-again-404.json"))
				return
			}
			w.WriteHeader(204)
		case r.Method == "PUT" && strings.HasPrefix(r.URL.Path, "/wiki/api/v2/pages/") && strings.HasSuffix(r.URL.Path, "/title"):
			w.Write(ctFixture(t, "page-title.json"))
		case r.Method == "PUT" && strings.HasPrefix(r.URL.Path, "/wiki/api/v2/pages/"):
			if f.opts.putStale {
				w.WriteHeader(409)
				w.Write(ctFixture(t, "page-update-stale-409.json"))
				return
			}
			w.Write(ctFixture(t, "page-update.json"))
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/wiki/api/v2/folders/"):
			if strings.TrimPrefix(r.URL.Path, "/wiki/api/v2/folders/") == "100030/ancestors" { // synthetic: the folder sits under the homepage
				w.Write([]byte(`{"results":[{"id":"100011","type":"page"}],"_links":{}}`))
				return
			}
			if strings.TrimPrefix(r.URL.Path, "/wiki/api/v2/folders/") == "100030" {
				w.Write(ctFixture(t, "folder.json"))
				return
			}
			w.WriteHeader(404)
			w.Write(ctFixture(t, "error-404-v2.json"))
		case r.Method == "POST" && r.URL.Path == "/wiki/api/v2/footer-comments":
			f.createComment(t, w, body)
		case r.Method == "PUT" && strings.HasPrefix(r.URL.Path, "/wiki/rest/api/content/") && strings.HasSuffix(r.URL.Path, "/child/attachment"):
			f.uploadAttachment(t, w, r, body)
		case strings.HasPrefix(r.URL.Path, "/wiki/rest/api/content/") && strings.HasSuffix(r.URL.Path, "/label") && (r.Method == "POST" || r.Method == "DELETE"):
			f.labelWrite(t, w, r, body)
		case r.Method == "GET" && r.URL.Path == "/wiki/rest/api/user/current":
			w.Write(ctFixture(t, "user-current.json"))
		case r.Method == "GET" && r.URL.Path == "/wiki/rest/api/search":
			f.search(t, w, r)
		case r.Method == "GET" && r.URL.Path == "/wiki/api/v2/spaces" && r.URL.Query().Get("keys") != "":
			f.spaceByKey(t, w, r)
		case r.Method == "GET" && r.URL.Path == "/wiki/api/v2/spaces":
			f.spaces(t, w, r)
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/wiki/api/v2/spaces/"):
			f.spaceByID(t, w, strings.TrimPrefix(r.URL.Path, "/wiki/api/v2/spaces/"))
		case r.Method == "POST" && r.URL.Path == "/wiki/api/v2/users-bulk":
			f.usersBulk(t, w, r, body)
		case r.Method == "GET" && r.URL.Path == "/wiki/api/v2/pages":
			f.pagesByTitle(t, w, r)
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/wiki/api/v2/pages/") && strings.Contains(strings.TrimPrefix(r.URL.Path, "/wiki/api/v2/pages/"), "/"):
			id, sub, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/wiki/api/v2/pages/"), "/")
			f.pageSub(t, w, r, id, sub)
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/wiki/api/v2/pages/"):
			f.page(t, w, r, strings.TrimPrefix(r.URL.Path, "/wiki/api/v2/pages/"))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			w.WriteHeader(404)
			w.Write(ctFixture(t, "error-404-v2.json"))
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func ctAuthOK(r *http.Request) bool {
	user, pass, ok := r.BasicAuth()
	return ok && user == "ann@example.com" && pass == ctGoodToken
}

// ctRoot is the package directory, for tests that change into a scratch directory.
var ctRoot, _ = os.Getwd()

func ctFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(ctRoot, "testdata", "confluence", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// spaces serves GET /wiki/api/v2/spaces. Without a filter the first page is
// the probe's real response (2 spaces, relative _links.next with a cursor); the
// page behind that cursor is made up (one more space, no next). With ?type= the
// fake returns the matching spaces of those three in one page.
func (f *ctFake) spaces(t *testing.T, w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("sort") != "key" {
		t.Errorf("space list sent sort=%q, want key", q.Get("sort"))
	}
	var real struct {
		Results []json.RawMessage `json:"results"`
	}
	json.Unmarshal(ctFixture(t, "spaces-list.json"), &real)
	last := json.RawMessage(`{"id":"100099","key":"ZZ","name":"Last Space","type":"global","status":"current","homepageId":"100098"}`)
	switch {
	case q.Get("cursor") != "":
		w.Write([]byte(`{"results":[` + string(last) + `],"_links":{"base":"https://example.atlassian.net/wiki"}}`))
	case q.Get("type") != "":
		var kept []json.RawMessage
		for _, raw := range append(real.Results, last) {
			var s struct{ Type string }
			json.Unmarshal(raw, &s)
			if s.Type == q.Get("type") && !(f.opts.noPersonal && s.Type == "personal") {
				kept = append(kept, raw)
			}
		}
		b, _ := json.Marshal(map[string]any{"results": append([]json.RawMessage{}, kept...), "_links": map[string]string{}})
		w.Write(b)
	default:
		w.Write(ctFixture(t, "spaces-list.json"))
	}
}

// ctEnvVars lists the environment variables the code reads: in the CLI
// package, and in internal/config through its envValue helper.
func ctEnvVars(t *testing.T) []string {
	return ctEnvVarsInSource(t, []string{".", "internal/config", "internal/client"}, "envValue")
}

// Fake data for the page commands (ids from the probe fixtures, 2026-12-14).
// Real responses: page-storage-1..3 (ids 100003, 100005, 100007), page-live
// (100009), space-by-key, space-single, pages-by-title. Made up: the space
// 100010 that the live doc lives in, space keys other than EX, and the pair of
// pages "Twin"/"TWIN" in space 100002.
var ctPageFixtures = map[string]string{
	"100003": "page-storage-1.json", "100005": "page-storage-2.json",
	"100007": "page-storage-3.json", "100009": "page-live.json",
	"100032": "page-trashed.json", "100033": "page-live-get.json", // trashed page; live doc at version 1
	// the 7b probe: a page under page 100060 (space 100010), a page under folder 100030
	"100061": "page-after-move.json", "100065": "page-child-after-parent-trash.json",
}

// ctSeedLabels is the labels the fake's pages start with (MADE UP): 100031 and
// 100061 two labels, 100007 thirty (more than one page of the list), 100033 shared and plain.
func ctSeedLabels() map[string][]string {
	many := make([]string, 30)
	for i := range many {
		many[i] = fmt.Sprintf("lab%02d", i+1)
	}
	return map[string][]string{
		"100031": {"example-label", "second-label"},
		"100061": {"example-label", "second-label"},
		"100007": many,
		"100033": {"shared", "plain"},
		"100005": {"ä"},
	}
}

func (f *ctFake) page(t *testing.T, w http.ResponseWriter, r *http.Request, id string) {
	// a parent lookup (page create --parent) asks for no body; every other read asks for storage
	if bf := r.URL.Query().Get("body-format"); bf != "storage" && bf != "" {
		t.Errorf("page read with body-format=%s: %s", bf, r.URL.RequestURI())
	}
	if name, ok := ctPageFixtures[id]; ok {
		f.mu.Lock()
		gone := f.gone[id]
		f.mu.Unlock()
		if gone {
			name = "page-trashed.json"
		}
		raw := ctFixture(t, name)
		if f.opts.bigPage && id == "100003" {
			var p map[string]any
			json.Unmarshal(raw, &p)
			p["body"].(map[string]any)["storage"].(map[string]any)["value"] = ctBigStorage(t)
			raw, _ = json.Marshal(p)
		}
		if f.opts.pageBody != "" && id == "100003" {
			var p map[string]any
			json.Unmarshal(raw, &p)
			p["body"].(map[string]any)["storage"].(map[string]any)["value"] = f.opts.pageBody
			raw, _ = json.Marshal(p)
		}
		if f.opts.pageStatus != "" && id == "100003" {
			var p map[string]any
			json.Unmarshal(raw, &p)
			p["status"] = f.opts.pageStatus
			raw, _ = json.Marshal(p)
		}
		w.Write(raw)
		return
	}
	w.WriteHeader(404)
	w.Write(ctFixture(t, "error-404-v2.json"))
}

func (f *ctFake) spaceByKey(t *testing.T, w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("keys") == "EX" {
		w.Write(ctFixture(t, "space-by-key.json"))
		return
	}
	w.Write([]byte(`{"results":[],"_links":{"base":"https://example.atlassian.net/wiki"}}`))
}

func (f *ctFake) spaceByID(t *testing.T, w http.ResponseWriter, id string) {
	switch id {
	case "100002":
		w.Write(ctFixture(t, "space-single.json"))
	case "100010": // made up: the space of the live doc, same shape
		var s map[string]any
		json.Unmarshal(ctFixture(t, "space-single.json"), &s)
		s["id"], s["key"] = "100010", "LV"
		b, _ := json.Marshal(s)
		w.Write(b)
	default:
		w.WriteHeader(404)
		w.Write(ctFixture(t, "error-404-v2.json"))
	}
}

// pagesByTitle serves GET /pages?space-id&title&status=current. The server
// matches titles case-insensitively (probe): "Example Page 1" in any case gets
// the real response; "twin" gets two made-up pages.
func (f *ctFake) pagesByTitle(t *testing.T, w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("id") != "" {
		f.pagesByID(t, w, r)
		return
	}
	if q.Get("status") != "current" {
		t.Errorf("title lookup without status=current: %s", r.URL.RequestURI())
	}
	if f.opts.race != "" && q.Get("space-id") == "100002" && q.Get("title") == f.opts.race {
		if !f.raced {
			f.raced = true
			w.Write([]byte(`{"results":[],"_links":{}}`))
			return
		}
		w.Write([]byte(`{"results":[{"id":"100077","title":"` + f.opts.race + `","status":"current","spaceId":"100002"}],"_links":{}}`))
		return
	}
	switch {
	case q.Get("space-id") == "100002" && q.Get("title") == "Example Page 1":
		w.Write(ctFixture(t, "pages-by-title.json"))
	case q.Get("space-id") == "100002" && strings.EqualFold(q.Get("title"), "example page 1"):
		w.Write(ctFixture(t, "pages-by-title-case.json"))
	case q.Get("space-id") == "100002" && strings.EqualFold(q.Get("title"), "twin"):
		w.Write([]byte(`{"results":[{"id":"100021","title":"Twin","status":"current","spaceId":"100002"},{"id":"100022","title":"TWIN","status":"current","spaceId":"100002"}],"_links":{}}`))
	default:
		w.Write([]byte(`{"results":[],"_links":{"base":"https://example.atlassian.net/wiki"}}`))
	}
}

// ctBigStorage is the body of page 100003 under ctOpts.bigPage: the fixture
// body followed by enough top-level paragraphs to exceed 40 KB.
func ctBigStorage(t *testing.T) string {
	var page struct {
		Body struct{ Storage struct{ Value string } }
	}
	json.Unmarshal(ctFixture(t, "page-storage-1.json"), &page)
	return page.Body.Storage.Value + strings.Repeat("<p>Filler paragraph that is not in the real page.</p>\n", 200)
}

// search serves GET /wiki/rest/api/search. A cql that names the space "NOPE"
// finds nothing. Otherwise the first page is the probe's real response (3
// results, totalSize 7072, a next link with the v1 shape: no /wiki prefix, cql
// and start repeated); the page behind its cursor is made up (one more page,
// no next). Page results are rewritten to carry opts.foreignNext when set.
func (f *ctFake) search(t *testing.T, w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("cql") == "" {
		t.Errorf("search without cql: %s", r.URL.RequestURI())
	}
	// contributor = currentUser() (page recent --mine) is served from the real
	// probe fixtures search-mine.json and search-page2.json (their cursors are
	// the same, so a client must stop after page 2: use --limit 3 there).
	fixture := "search-macros.json"
	if strings.Contains(q.Get("cql"), "currentUser()") {
		fixture = "search-mine.json"
		if q.Get("cursor") != "" {
			fixture = "search-page2.json"
		}
	}
	if q.Get("cql") == "type = page AND (" { // the real v1 answer to a malformed CQL
		w.WriteHeader(400)
		w.Write(ctFixture(t, "search-error-400.json"))
		return
	}
	var env map[string]any
	json.Unmarshal(ctFixture(t, fixture), &env)
	switch {
	case strings.Contains(q.Get("cql"), `"NOPE"`):
		env["results"], env["size"], env["totalSize"] = []any{}, 0, 0
		env["_links"] = map[string]any{"base": "https://example.atlassian.net/wiki", "context": "/wiki"}
	case fixture != "search-macros.json":
		// real fixture, served as is
	case q.Get("cursor") != "":
		// made up (not from the probe): the page behind the macro search cursor
		last := map[string]any{
			"content":               map[string]any{"id": "100099", "type": "page", "status": "current", "title": "Last\tPage", "_links": map[string]any{"webui": "/spaces/ZZ/pages/100099/Last+Page"}},
			"title":                 "@@@hl@@@Last@@@endhl@@@ Page",
			"resultGlobalContainer": map[string]any{"title": "Last Space", "displayUrl": "/spaces/ZZ"},
			"lastModified":          "2026-12-10T09:00:00.000Z",
		}
		env["results"], env["size"], env["start"] = []any{last}, 1, 3
		env["_links"] = map[string]any{"base": "https://example.atlassian.net/wiki", "context": "/wiki"}
	default:
		if f.opts.foreignNext != "" && fixture == "search-macros.json" {
			env["_links"].(map[string]any)["next"] = f.opts.foreignNext + "/wiki/rest/api/search?next=true&cursor=Y3Vyc29yLTE="
		}
	}
	b, _ := json.Marshal(env)
	w.Write(b)
}

// createPage serves POST /pages: the real create answers (page or live doc), or
// the real duplicate-title 400 under opts.createFails400.
func (f *ctFake) createPage(t *testing.T, w http.ResponseWriter, body []byte) {
	if f.opts.createFails400 {
		w.WriteHeader(400)
		w.Write(ctFixture(t, "page-create-duplicate-400.json"))
		return
	}
	var in struct{ Subtype string }
	json.Unmarshal(body, &in)
	if in.Subtype == "live" {
		w.Write(ctFixture(t, "page-live-create.json"))
		return
	}
	w.Write(ctFixture(t, "page-create.json"))
}

// movePage serves PUT /wiki/rest/api/content/{id}/move/{position}/{target}: the
// real answer, or under opts.moveErr one of the real v1 refusals.
func (f *ctFake) movePage(t *testing.T, w http.ResponseWriter) {
	refusals := map[string]struct {
		status  int
		fixture string
	}{
		"loop":          {400, "page-move-loop-400.json"},
		"self":          {400, "page-move-self-400.json"},
		"source":        {404, "page-move-source-trashed-404.json"},
		"target":        {404, "page-move-target-missing-404.json"},
		"targettrashed": {404, "page-move-target-trashed-404.json"},
	}
	if e, ok := refusals[f.opts.moveErr]; ok {
		w.WriteHeader(e.status)
		w.Write(ctFixture(t, e.fixture))
		return
	}
	w.Write(ctFixture(t, "page-move.json"))
}
