package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paulochang/confluence-cli/internal/config"
)

// memKeychain is an in-memory keychain: no test touches the real one.
type memKeychain map[string]string

func (m memKeychain) Get(server string) (string, error) {
	if t, ok := m[server]; ok {
		return t, nil
	}
	return "", config.ErrNotFound
}
func (m memKeychain) Set(server, token string) error { m[server] = token; return nil }
func (m memKeychain) Delete(server string) error     { delete(m, server); return nil }

// useKeychain installs kc for one test (TestMain sets nil, so this is the
// only way a keychain exists in tests).
func useKeychain(t *testing.T, kc config.KeychainStore) {
	t.Helper()
	old := config.Keychain
	config.Keychain = kc
	t.Cleanup(func() { config.Keychain = old })
}

// withStdin makes os.Stdin read text for the rest of the test.
func withStdin(t *testing.T, text string) {
	t.Helper()
	in, err := os.CreateTemp(t.TempDir(), "stdin")
	if err != nil {
		t.Fatal(err)
	}
	in.WriteString(text)
	in.Seek(0, 0)
	old := os.Stdin
	os.Stdin = in
	t.Cleanup(func() { os.Stdin = old; in.Close() })
}

// loginSetup starts a fake, an empty config path and a keychain, and returns
// the config path. The environment points at the fake with a WRONG token, so
// a test sees whether a login or the environment answered.
func loginSetup(t *testing.T, kc config.KeychainStore) (f *ctFake, cfgPath string) {
	t.Helper()
	f = ctSetupFake(t, ctOpts{}, "wrong-env-token")
	cfgPath = filepath.Join(t.TempDir(), "sub", "config.json")
	t.Setenv("CFL_CONFIG", cfgPath)
	useKeychain(t, kc)
	return f, cfgPath
}

func runPlain(args ...string) ctResult {
	var out, errb strings.Builder
	code := run(args, &out, &errb)
	return ctResult{Stdout: out.String(), Stderr: errb.String(), Code: code}
}

func TestLoginVerifiesThenSaves(t *testing.T) {
	kc := memKeychain{}
	f, cfgPath := loginSetup(t, kc)
	withStdin(t, " "+ctGoodToken+" \n")
	r := runPlain("login", "--url", f.srv.URL+"/wiki/", "--email", "ann@example.com", "--token-stdin")
	if r.Code != 0 || r.Stderr != "" {
		t.Fatalf("exit %d stderr %q", r.Code, r.Stderr)
	}
	if want := "saved " + cfgPath + " (token in the keychain)\nroute: site\n"; r.Stdout != want {
		t.Errorf("stdout %q, want %q", r.Stdout, want)
	}
	if got := kc[config.Origin(f.srv.URL)]; got != ctGoodToken {
		t.Errorf("keychain holds %q under the site origin", got)
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), ctGoodToken) || !strings.Contains(string(data), f.srv.URL) || !strings.Contains(string(data), "ann@example.com") {
		t.Errorf("config file: %s", data)
	}
	if fi, _ := os.Stat(cfgPath); fi.Mode().Perm() != 0o600 {
		t.Errorf("config mode %v", fi.Mode().Perm())
	}
	if len(f.reqs) != 1 || f.reqs[0] != "GET /wiki/rest/api/user/current" {
		t.Errorf("requests: %v", f.reqs)
	}
}

func TestLoginThenCommandsUseTheKeychainNotTheEnvironment(t *testing.T) {
	kc := memKeychain{}
	f, _ := loginSetup(t, kc)
	withStdin(t, ctGoodToken)
	if r := runPlain("login", "--url", f.srv.URL, "--email", "ann@example.com", "--token-stdin"); r.Code != 0 {
		t.Fatalf("login: %+v", r)
	}
	// The environment still holds a wrong token: the saved login must win.
	r := runPlain("space", "list", "--limit", "1")
	if r.Code != 0 {
		t.Errorf("space list with a login and a wrong CONFLUENCE_TOKEN: %+v", r)
	}
	r = runPlain("check")
	if r.Code != 0 || !strings.Contains(r.Stdout, "login: email from config file (cfl login), token from keychain (cfl login)\n") {
		t.Errorf("check: %+v", r)
	}
	// A wrong keychain token is an error naming the keychain, even though the
	// environment would have been accepted.
	t.Setenv("CONFLUENCE_TOKEN", ctGoodToken)
	kc[config.Origin(f.srv.URL)] = "stale-keychain-token"
	r = runPlain("space", "list")
	if r.Code != 1 || !strings.Contains(r.Stderr, "token from keychain (cfl login)") || strings.Contains(r.all(), "stale-keychain-token") {
		t.Errorf("stale keychain: %+v", r)
	}
}

func TestLoginBadCredentialsSaveNothing(t *testing.T) {
	kc := memKeychain{}
	f, cfgPath := loginSetup(t, kc)
	withStdin(t, "not-the-token")
	r := runPlain("login", "--url", f.srv.URL, "--email", "ann@example.com", "--token-stdin")
	if r.Code != 1 || !strings.Contains(r.Stderr, "login failed, nothing saved") || !strings.Contains(r.Stderr, "token from stdin") || strings.Contains(r.all(), "not-the-token") {
		t.Errorf("%+v", r)
	}
	if _, err := os.Stat(cfgPath); !errors.Is(err, os.ErrNotExist) || len(kc) != 0 {
		t.Errorf("saved something: file err %v, keychain %v", err, kc)
	}
}

func TestLoginUsageErrorsDoNothing(t *testing.T) {
	cases := map[string][]string{
		"no token flag":   {"login", "--url", "{SITE}", "--email", "a@x"},
		"no url":          {"login", "--email", "a@x", "--token-stdin"},
		"no email":        {"login", "--url", "{SITE}", "--token-stdin"},
		"empty email":     {"login", "--url", "{SITE}", "--email", " ", "--token-stdin"},
		"token as a flag": {"login", "--url", "{SITE}", "--email", "a@x", "--token", "secret-in-argv"},
		"http url":        {"login", "--url", "http://example.com", "--email", "a@x", "--token-stdin"},
		"path in the url": {"login", "--url", "https://x.atlassian.net/other", "--email", "a@x", "--token-stdin"},
		"positional":      {"login", "extra", "--url", "{SITE}", "--email", "a@x", "--token-stdin"},
	}
	for name, args := range cases {
		kc := memKeychain{}
		f, cfgPath := loginSetup(t, kc)
		withStdin(t, ctGoodToken)
		for i := range args {
			args[i] = strings.ReplaceAll(args[i], "{SITE}", f.srv.URL)
		}
		r := runPlain(args...)
		if r.Code != 2 || !strings.Contains(r.Stderr, "error:") || r.Stdout != "" || len(f.reqs) != 0 || len(kc) != 0 {
			t.Errorf("%s: %+v requests %v keychain %v", name, r, f.reqs, kc)
		}
		if _, err := os.Stat(cfgPath); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: wrote a config file", name)
		}
	}
	// An empty stdin is a usage error too.
	f, _ := loginSetup(t, memKeychain{})
	withStdin(t, " \n")
	r := runPlain("login", "--url", f.srv.URL, "--email", "a@x", "--token-stdin")
	if r.Code != 2 || !strings.Contains(r.Stderr, "stdin is empty") || len(f.reqs) != 0 {
		t.Errorf("empty stdin: %+v", r)
	}
}

func TestLoginWithoutAKeychainFailsBeforeAnyRequest(t *testing.T) {
	f, cfgPath := loginSetup(t, nil)
	withStdin(t, ctGoodToken)
	r := runPlain("login", "--url", f.srv.URL, "--email", "ann@example.com", "--token-stdin")
	if r.Code != 1 || !strings.Contains(r.Stderr, "no keychain on this system") || len(f.reqs) != 0 {
		t.Errorf("%+v requests %v", r, f.reqs)
	}
	if _, err := os.Stat(cfgPath); !errors.Is(err, os.ErrNotExist) {
		t.Error("wrote a config file without a keychain")
	}
}

func TestLoginToAnotherSiteKeepsTheOldTokenAndSaysSo(t *testing.T) {
	kc := memKeychain{"https://old.example.com": "old-token"}
	f, cfgPath := loginSetup(t, kc)
	os.MkdirAll(filepath.Dir(cfgPath), 0o700)
	os.WriteFile(cfgPath, []byte(`{"url":"https://old.example.com","email":"old@x"}`), 0o600)
	withStdin(t, ctGoodToken)
	r := runPlain("login", "--url", f.srv.URL, "--email", "ann@example.com", "--token-stdin")
	if r.Code != 0 {
		t.Fatalf("%+v", r)
	}
	if kc["https://old.example.com"] != "old-token" || kc[config.Origin(f.srv.URL)] != ctGoodToken {
		t.Errorf("keychain %v", kc)
	}
	want := "note: the keychain still holds a token for https://old.example.com; remove it with: security delete-generic-password -s cfl -a https://old.example.com\n"
	if r.Stderr != want || strings.Contains(r.all(), "old-token") {
		t.Errorf("stderr %q", r.Stderr)
	}
}

// roConfig makes the config file unwritable by pointing CFL_CONFIG into a
// directory that does not exist and cannot be created (a file is its parent).
func roConfig(t *testing.T) {
	t.Helper()
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CFL_CONFIG", filepath.Join(blocker, "config.json"))
}

func TestSaveLoginRollsBackOnSaveFailure(t *testing.T) {
	// Same site, re-login: the previous token comes back.
	kc := memKeychain{"https://a.example.com": "old-token"}
	useKeychain(t, kc)
	roConfig(t)
	_, err := config.SaveLogin("https://a.example.com", "ann@x", "new-token")
	if err == nil || strings.Contains(err.Error(), "token") && strings.Contains(err.Error(), "new-token") || strings.Contains(err.Error(), "restoring") {
		t.Fatalf("err %v", err)
	}
	if kc["https://a.example.com"] != "old-token" {
		t.Errorf("keychain %v", kc)
	}
	// New site: the new entry is deleted, the other stays.
	_, err = config.SaveLogin("https://b.example.com", "ann@x", "new-token")
	if err == nil {
		t.Fatal("no error")
	}
	if _, ok := kc["https://b.example.com"]; ok || kc["https://a.example.com"] != "old-token" {
		t.Errorf("keychain %v", kc)
	}
}

type brokenRollback struct{ memKeychain }

func (b brokenRollback) Delete(string) error { return errors.New("locked") }

func TestSaveLoginReportsFailedRollbackWithoutTheToken(t *testing.T) {
	kc := brokenRollback{memKeychain{}}
	useKeychain(t, kc)
	roConfig(t)
	_, err := config.SaveLogin("https://b.example.com", "ann@x", "new-token")
	if err == nil || !strings.Contains(err.Error(), "restoring the previous keychain entry for https://b.example.com failed") || strings.Contains(err.Error(), "new-token") {
		t.Errorf("err %v", err)
	}
}
