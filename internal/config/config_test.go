package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type memKeychain map[string]string

func (m memKeychain) Get(s string) (string, error) {
	if t, ok := m[s]; ok {
		return t, nil
	}
	return "", ErrNotFound
}
func (m memKeychain) Set(s, t string) error { m[s] = t; return nil }
func (m memKeychain) Delete(s string) error { delete(m, s); return nil }

var envNames = []string{"CONFLUENCE_URL", "CONFLUENCE_EMAIL", "CONFLUENCE_TOKEN", "JIRA_URL", "JIRA_EMAIL", "JIRA_TOKEN"}

// setup points CFL_CONFIG at a fresh file with the given content (skipped when
// empty), installs kc and sets the environment (everything else is cleared).
func setup(t *testing.T, file string, kc KeychainStore, env map[string]string) string {
	t.Helper()
	for _, k := range envNames {
		t.Setenv(k, env[k])
	}
	p := filepath.Join(t.TempDir(), "config.json")
	if file != "" {
		if err := os.WriteFile(p, []byte(file), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("CFL_CONFIG", p)
	Keychain = kc
	t.Cleanup(func() { Keychain = nil })
	return p
}

func load(t *testing.T) *Config {
	t.Helper()
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

const login = `{"url":"https://J.example.com/wiki/","email":"me@x"}`

func TestKeychainLoginBeatsEnvironment(t *testing.T) {
	kc := memKeychain{"https://j.example.com": "kc-token"}
	setup(t, login, kc, map[string]string{
		"CONFLUENCE_URL": "https://other.example.com", "CONFLUENCE_EMAIL": "env@x", "CONFLUENCE_TOKEN": "env-token",
		"JIRA_URL": "https://jira", "JIRA_EMAIL": "j@x", "JIRA_TOKEN": "jt",
	})
	c := load(t)
	if c.URL != "https://j.example.com" || c.Email != "me@x" || c.Token != "kc-token" {
		t.Errorf("login values: %+v", c)
	}
	if c.TokenSource != SourceKeychain || c.URLSource != SourceLoginFile || c.EmailSource != SourceLoginFile {
		t.Errorf("sources: %+v", c)
	}
	if string(c.TokenSource) != "keychain (cfl login)" {
		t.Errorf("source text %q", c.TokenSource)
	}
}

func TestEnvironmentUsedOnlyWithoutLogin(t *testing.T) {
	env := map[string]string{"CONFLUENCE_URL": "https://e.example.com/wiki", "CONFLUENCE_EMAIL": " e@x\r", "CONFLUENCE_TOKEN": "env-token\r\n"}
	cases := map[string]struct {
		file string
		kc   KeychainStore
	}{
		"no file":                {"", memKeychain{}},
		"file but no token":      {login, memKeychain{}},
		"token for another site": {login, memKeychain{"https://other.example.com": "x"}},
		"no keychain":            {login, nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			setup(t, tc.file, tc.kc, env)
			c := load(t)
			if c.URL != "https://e.example.com" || c.Email != "e@x" || c.Token != "env-token" {
				t.Errorf("env values: %+v", c)
			}
			if c.TokenSource != SourceEnvToken || c.URLSource != SourceEnvURL || c.EmailSource != SourceEnvEmail {
				t.Errorf("sources: %+v", c)
			}
			if string(c.TokenSource) != "CONFLUENCE_TOKEN (no keychain login)" {
				t.Errorf("source text %q", c.TokenSource)
			}
		})
	}
}

func TestEmptyEnvironmentNeverClears(t *testing.T) {
	kc := memKeychain{"https://j.example.com": "kc-token"}
	// Empty and whitespace-only variables change nothing about a saved login.
	setup(t, login, kc, map[string]string{"CONFLUENCE_URL": "", "CONFLUENCE_EMAIL": " \r", "CONFLUENCE_TOKEN": "\n"})
	if c := load(t); c.URL != "https://j.example.com" || c.Email != "me@x" || c.Token != "kc-token" {
		t.Errorf("login cleared: %+v", c)
	}
	// Without a login they yield an empty config, not an error.
	setup(t, "", memKeychain{}, map[string]string{"CONFLUENCE_URL": " ", "CONFLUENCE_TOKEN": "\r"})
	if c := load(t); c.URL != "" || c.Token != "" || c.TokenSource != "" {
		t.Errorf("empty env: %+v", c)
	}
}

func TestNoJiraFallback(t *testing.T) {
	setup(t, "", memKeychain{}, map[string]string{"JIRA_URL": "https://j", "JIRA_EMAIL": "j@x", "JIRA_TOKEN": "jt"})
	if c := load(t); c.URL != "" || c.Email != "" || c.Token != "" {
		t.Errorf("JIRA_* leaked: %+v", c)
	}
}

func TestLockedKeychainIsAnErrorNotAFallback(t *testing.T) {
	setup(t, login, errKeychain{}, map[string]string{"CONFLUENCE_URL": "https://e.example.com", "CONFLUENCE_TOKEN": "env-token"})
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "locked") {
		t.Errorf("err = %v", err)
	}
}

type errKeychain struct{ memKeychain }

func (errKeychain) Get(string) (string, error) { return "", errors.New("keychain is locked") }

func TestNormalizeURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://x.atlassian.net":           "https://x.atlassian.net",
		"https://x.atlassian.net/":          "https://x.atlassian.net",
		"https://x.atlassian.net/wiki":      "https://x.atlassian.net",
		"https://x.atlassian.net/wiki/":     "https://x.atlassian.net",
		"  https://X.atlassian.net//wiki//": "https://x.atlassian.net",
		"http://127.0.0.1:8080/wiki":        "http://127.0.0.1:8080",
		"http://localhost:1":                "http://localhost:1",
		"http://[::1]:2/":                   "http://[::1]:2",
	} {
		got, err := NormalizeURL("CONFLUENCE_URL", in)
		if err != nil || got != want {
			t.Errorf("%q -> %q, %v (want %q)", in, got, err, want)
		}
	}
	for _, bad := range []string{
		"http://x.atlassian.net", "ftp://x", "x.atlassian.net", "", "https://x.atlassian.net/wiki/spaces/A",
		"https://x.atlassian.net/other", "https://x.atlassian.net/?a=b", "https://u:p@x.atlassian.net", "https://x.atlassian.net/#f",
	} {
		if got, err := NormalizeURL("CONFLUENCE_URL", bad); err == nil || !strings.Contains(err.Error(), "CONFLUENCE_URL") {
			t.Errorf("%q accepted as %q (err %v)", bad, got, err)
		}
	}
}

func TestLoadRejectsInsecureEnvURL(t *testing.T) {
	setup(t, "", memKeychain{}, map[string]string{"CONFLUENCE_URL": "http://evil.example.com"})
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "CONFLUENCE_URL") {
		t.Errorf("err = %v", err)
	}
}

func TestSameServer(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		same bool
	}{
		{"https://x.atlassian.net", "https://X.atlassian.net/", true},
		{"https://x.atlassian.net:443", "https://x.atlassian.net", true},
		{"http://x.example.com:80/", "http://x.example.com", true},
		{"https://x.atlassian.net/wiki", "https://x.atlassian.net", true},
		{"https://x.atlassian.net", "http://x.atlassian.net", false},
		{"https://x.atlassian.net", "https://y.atlassian.net", false},
		{"https://x.atlassian.net:8443", "https://x.atlassian.net", false},
	} {
		if got := SameServer(tc.a, tc.b); got != tc.same {
			t.Errorf("SameServer(%q, %q) = %v", tc.a, tc.b, got)
		}
	}
}

func TestPath(t *testing.T) {
	want := filepath.Join(t.TempDir(), "cfl.json")
	t.Setenv("CFL_CONFIG", want+"\r")
	if got, err := Path(); err != nil || got != want {
		t.Errorf("got %q %v", got, err)
	}
	t.Setenv("CFL_CONFIG", " \r")
	t.Setenv("HOME", "/h")
	if got, _ := Path(); got != filepath.Join("/h", ".config", "cfl", "config.json") {
		t.Errorf("default path %q", got)
	}
}

func TestSaveMode0600NoTokenInFile(t *testing.T) {
	p := setup(t, "", nil, nil)
	p = filepath.Join(filepath.Dir(p), "sub", "config.json")
	t.Setenv("CFL_CONFIG", p)
	got, err := Save(&Config{URL: "https://j.example", Email: "me@x", Token: "SECRET-TOKEN", TokenSource: SourceKeychain,
		CAFile: "/some/ca.pem", Insecure: true})
	if err != nil || got != p {
		t.Fatalf("save: %q %v", got, err)
	}
	fi, err := os.Stat(p)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v %v", fi.Mode().Perm(), err)
	}
	data, _ := os.ReadFile(p)
	for _, bad := range []string{"SECRET", "token", "keychain", "Source", "ca.pem", "insecure"} {
		if strings.Contains(string(data), bad) {
			t.Errorf("file mentions %q: %s", bad, data)
		}
	}
	// overwriting a looser file tightens it
	os.Chmod(p, 0o644)
	if _, err := Save(&Config{URL: "https://j.example"}); err != nil {
		t.Fatal(err)
	}
	if fi, _ = os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode after resave %v", fi.Mode().Perm())
	}
}

func TestSaveReplacesLooseFileAtomically(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "d")
	p := filepath.Join(dir, "config.json")
	t.Setenv("CFL_CONFIG", p)
	os.MkdirAll(dir, 0o755)
	if err := os.WriteFile(p, []byte(`{"url":"old"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Save(&Config{URL: "https://new"}); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", fi.Mode().Perm())
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Errorf("leftover files in config dir: %v", ents)
	}
	// A failing save (target is a non-empty directory) leaves no temp file.
	bad := filepath.Join(t.TempDir(), "cfg")
	os.MkdirAll(filepath.Join(bad, "x"), 0o700)
	t.Setenv("CFL_CONFIG", bad)
	if _, err := Save(&Config{URL: "u"}); err == nil {
		t.Fatal("expected error")
	}
	if ents, _ := os.ReadDir(filepath.Dir(bad)); len(ents) != 1 {
		t.Errorf("temp file not cleaned up: %v", ents)
	}
}

func TestSaveKeepsSymlink(t *testing.T) {
	d := t.TempDir()
	target := filepath.Join(d, "dotfiles", "cfl.json")
	os.MkdirAll(filepath.Dir(target), 0o700)
	os.WriteFile(target, []byte(`{"url":"https://old.example"}`), 0o600)
	link := filepath.Join(d, "cfg", "config.json")
	os.MkdirAll(filepath.Dir(link), 0o700)
	if err := os.Symlink(target, link); err != nil {
		t.Skip(err)
	}
	t.Setenv("CFL_CONFIG", link)
	if _, err := Save(&Config{URL: "https://new.example"}); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("link replaced: %v %v", fi, err)
	}
	if data, _ := os.ReadFile(target); !strings.Contains(string(data), "new.example") {
		t.Errorf("target not updated: %s", data)
	}
}

func TestSaveLogin(t *testing.T) {
	kc := memKeychain{}
	p := setup(t, "", kc, nil)
	got, err := SaveLogin("https://X.atlassian.net/wiki/", " me@x ", "the-token")
	if err != nil || got != p {
		t.Fatalf("%q %v", got, err)
	}
	if kc["https://x.atlassian.net"] != "the-token" {
		t.Errorf("keychain: %v", kc)
	}
	data, _ := os.ReadFile(p)
	if strings.Contains(string(data), "the-token") || !strings.Contains(string(data), `"https://x.atlassian.net"`) {
		t.Errorf("file: %s", data)
	}
	// and Load now finds the login, even with a different environment
	t.Setenv("CONFLUENCE_TOKEN", "env")
	if c := load(t); c.Token != "the-token" || c.TokenSource != SourceKeychain {
		t.Errorf("%+v", c)
	}
	// no keychain: refused, nothing written
	p = setup(t, "", nil, nil)
	if _, err := SaveLogin("https://x.atlassian.net", "me@x", "t"); err == nil {
		t.Error("login without keychain succeeded")
	}
	if _, err := os.Stat(p); err == nil {
		t.Error("file written without a keychain token")
	}
	// bad input: the keychain is not touched
	kc = memKeychain{}
	setup(t, "", kc, nil)
	for _, a := range [][3]string{{"http://x.example.com", "a@x", "t"}, {"https://x.example.com", "", "t"}, {"https://x.example.com", "a@x", " "}} {
		if _, err := SaveLogin(a[0], a[1], a[2]); err == nil {
			t.Errorf("accepted %v", a)
		}
	}
	if len(kc) != 0 {
		t.Errorf("keychain touched: %v", kc)
	}
}
