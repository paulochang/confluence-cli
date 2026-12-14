package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/paulochang/confluence-cli/internal/config"
)

// checkJSONFields is the contract of `cfl check --json`: agents and scripts
// read these names. Changing them is an interface change (skill, help,
// changelog).
var checkJSONFields = []string{"accountId", "apiUrl", "email", "emailSource", "route", "site", "tokenSource", "user"}

func TestCheckText(t *testing.T) {
	r := ctRunCLI(t, "check")
	want := "site: https://example.atlassian.net\nroute: site\nuser: Example User (557058:00000000-0000-0000-0000-000000000000)\n" +
		"login: email from CONFLUENCE_EMAIL (no keychain login), token from CONFLUENCE_TOKEN (no keychain login)\n"
	if r.Code != 0 || r.Stdout != want || r.Stderr != "" {
		t.Errorf("exit %d\n%q\nwant %q\nstderr %q", r.Code, r.Stdout, want, r.Stderr)
	}
	if r.Work != 1 || r.Writes != 0 || len(ctLastRequests) != 1 || ctLastRequests[0] != "GET /wiki/rest/api/user/current" {
		t.Errorf("requests %v", ctLastRequests)
	}
}

// TestCheckJSONContract pins the field set and the single compact line.
func TestCheckJSONContract(t *testing.T) {
	r := ctRunCLI(t, "check", "--json")
	if r.Code != 0 || !ctOneLine(r.Stdout) {
		t.Fatalf("exit %d stdout %q", r.Code, r.Stdout)
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(r.Stdout), &m); err != nil {
		t.Fatal(err)
	}
	var got []string
	for k := range m {
		got = append(got, k)
	}
	sort.Strings(got)
	if strings.Join(got, ",") != strings.Join(checkJSONFields, ",") {
		t.Errorf("check --json fields = %v, want %v", got, checkJSONFields)
	}
	want := map[string]string{"site": "https://example.atlassian.net", "route": "site", "apiUrl": "https://example.atlassian.net",
		"user": "Example User", "accountId": "557058:00000000-0000-0000-0000-000000000000", "email": "ann@example.com",
		"emailSource": "CONFLUENCE_EMAIL (no keychain login)", "tokenSource": "CONFLUENCE_TOKEN (no keychain login)"}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("%s = %q, want %q", k, m[k], v)
		}
	}
	// The help documents exactly these names.
	help := ctRunCLI(t, "check", "-h").Stdout
	if !strings.Contains(help, "JSON fields: "+strings.Join([]string{"site", "route", "apiUrl", "user", "accountId", "email", "emailSource", "tokenSource"}, ",")+"\n") {
		t.Errorf("check -h JSON fields line differs from the contract:\n%s", help)
	}
}

func TestCheckWrongEnvTokenNamesTheRoute(t *testing.T) {
	r := ctRunFull(t, ctOpts{}, "wrong-env-token", "check")
	if r.Code != 1 || r.Stdout != "" || !strings.Contains(r.Stderr, "token from CONFLUENCE_TOKEN (no keychain login)") || !strings.Contains(r.Stderr, "HTTP 403") {
		t.Errorf("%+v", r)
	}
	if strings.Contains(r.all(), "wrong-env-token") {
		t.Errorf("the token value is shown: %q", r.all())
	}
}

func TestCheckStdinTokenIsTestedAndNotSaved(t *testing.T) {
	kc := memKeychain{}
	f, cfgPath := loginSetup(t, kc) // the environment holds a wrong token
	withStdin(t, ctGoodToken+"\n")
	r := runPlain("check", "--token-stdin", "--url", f.srv.URL, "--email", "ann@example.com", "--json")
	if r.Code != 0 || !strings.Contains(r.Stdout, `"tokenSource":"stdin"`) || !strings.Contains(r.Stdout, `"emailSource":"--email"`) {
		t.Errorf("%+v", r)
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) || len(kc) != 0 {
		t.Errorf("check saved something (file err %v, keychain %v)", err, kc)
	}
	withStdin(t, "bad-candidate")
	r = runPlain("check", "--token-stdin")
	if r.Code != 1 || !strings.Contains(r.Stderr, "token from stdin") || strings.Contains(r.all(), "bad-candidate") {
		t.Errorf("bad candidate: %+v", r)
	}
}

func TestCheckKeychainLoginBeatsEnvironment(t *testing.T) {
	kc := memKeychain{}
	f, cfgPath := loginSetup(t, kc)
	os.MkdirAll(filepath.Dir(cfgPath), 0o700)
	os.WriteFile(cfgPath, []byte(`{"url":"`+f.srv.URL+`","email":"ann@example.com"}`), 0o600)
	kc[config.Origin(f.srv.URL)] = ctGoodToken
	r := runPlain("check", "--json")
	if r.Code != 0 || !strings.Contains(r.Stdout, `"tokenSource":"keychain (cfl login)"`) {
		t.Errorf("%+v", r)
	}
	kc[config.Origin(f.srv.URL)] = "stale-keychain-token"
	t.Setenv("CONFLUENCE_TOKEN", ctGoodToken) // would work, but must not be used
	r = runPlain("check")
	if r.Code != 1 || !strings.Contains(r.Stderr, "token from keychain (cfl login)") {
		t.Errorf("%+v", r)
	}
}

// TestCheckSavedCredentialsStayOnTheirSite: --url naming another site never
// sends the configured credentials there.
func TestCheckSavedCredentialsStayOnTheirSite(t *testing.T) {
	var hits atomic.Int64
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer other.Close()
	f := ctSetupFake(t, ctOpts{}, ctGoodToken)
	for _, args := range [][]string{
		{"check", "--url", other.URL},
		{"check", "--url", other.URL, "--email", "a@x"},
		{"check", "--url", other.URL, "--token-stdin"},
	} {
		withStdin(t, "candidate")
		r := runPlain(args...)
		if r.Code != 2 || !strings.Contains(r.Stderr, "credentials are not sent there") {
			t.Errorf("%v: %+v", args, r)
		}
	}
	if hits.Load() != 0 || f.work.Load() != 0 {
		t.Errorf("requests: other %d, configured site %d", hits.Load(), f.work.Load())
	}
	// With both candidates given, the other site gets only those.
	withStdin(t, "candidate")
	runPlain("check", "--url", other.URL, "--email", "cand@x", "--token-stdin")
	if hits.Load() == 0 || f.work.Load() != 0 {
		t.Errorf("requests: other %d, configured site %d", hits.Load(), f.work.Load())
	}
}

func TestCheckUsageErrorsDoNoWork(t *testing.T) {
	cases := map[string][]string{
		"empty url":   {"check", "--url", ""},
		"bad url":     {"check", "--url", "ftp://x"},
		"empty email": {"check", "--email", " "},
		"positional":  {"check", "extra"},
	}
	for name, args := range cases {
		r := ctRunCLI(t, args...)
		ctWantUsageError(t, r, name, args)
	}
	withStdin(t, "\n")
	r := ctRunCLI(t, "check", "--token-stdin")
	ctWantUsageError(t, r, "empty stdin", []string{"check", "--token-stdin"})
}

// TestCheckEnvCredentialsStayOnTheirSite: with no login and no CONFLUENCE_URL,
// --url naming a host never receives the environment's email and token.
func TestCheckEnvCredentialsStayOnTheirSite(t *testing.T) {
	var hits atomic.Int64
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer other.Close()
	f := ctSetupFake(t, ctOpts{}, ctGoodToken)
	t.Setenv("CONFLUENCE_URL", "")
	t.Setenv("CONFLUENCE_EMAIL", "ann@example.com")
	for _, args := range [][]string{
		{"check", "--url", other.URL},
		{"check", "--url", other.URL, "--email", "a@x"},
		{"check", "--url", other.URL, "--token-stdin"},
	} {
		withStdin(t, "candidate")
		r := runPlain(args...)
		if r.Code != 2 || !strings.Contains(r.Stderr, "credentials are not sent there") || strings.Contains(r.all(), ctGoodToken) {
			t.Errorf("%v: %+v", args, r)
		}
	}
	if hits.Load() != 0 || f.work.Load() != 0 {
		t.Errorf("requests: other %d, fake %d", hits.Load(), f.work.Load())
	}
	// The env site's own origin still works.
	t.Setenv("CONFLUENCE_URL", f.srv.URL)
	if r := runPlain("check", "--url", f.srv.URL); r.Code != 0 {
		t.Errorf("same origin: %+v", r)
	}
}
