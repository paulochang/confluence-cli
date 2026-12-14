// Package config resolves the connection settings of cfl: a saved login
// (config.json for URL and email, the macOS keychain for the token) first,
// the CONFLUENCE_* environment only when there is no saved login.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Config holds the connection settings for one Confluence Cloud site.
//
// Only URL and Email are ever written to disk. The token is never part of the
// JSON form, so no code path can save it to a file.
type Config struct {
	// URL is the site origin, e.g. https://x.atlassian.net (no /wiki).
	URL   string `json:"url"`
	Email string `json:"email,omitempty"`
	Token string `json:"-"`

	// Insecure and CAFile are client options for corporate TLS proxies. They
	// are set by flags (added in a later commit), never read from the
	// environment or saved.
	Insecure bool   `json:"-"`
	CAFile   string `json:"-"`

	// Where each value came from, for error messages and `check`. Set by Load
	// (a command may override them for --email or --token-stdin), never saved.
	// Empty when unknown.
	URLSource   Source `json:"-"`
	EmailSource Source `json:"-"`
	TokenSource Source `json:"-"`
}

// Source names where a credential came from. The values are the phrases shown
// in error messages, never a value, length or prefix of the secret.
type Source string

const (
	SourceKeychain  Source = "keychain (cfl login)"
	SourceLoginFile Source = "config file (cfl login)"
	SourceEnvURL    Source = "CONFLUENCE_URL (no keychain login)"
	SourceEnvEmail  Source = "CONFLUENCE_EMAIL (no keychain login)"
	SourceEnvToken  Source = "CONFLUENCE_TOKEN (no keychain login)"
	SourceStdin     Source = "stdin"
	SourceFlag      Source = "flag" // check --email (printed as "--email")
)

// Path is the config file: $CFL_CONFIG or ~/.config/cfl/config.json.
func Path() (string, error) {
	if p := envValue("CFL_CONFIG"); p != "" {
		return p, nil
	}
	dir, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, ".config", "cfl", "config.json"), nil
}

// LoadFile reads only the config file (no keychain, no environment). A missing
// file yields an empty config.
func LoadFile() (*Config, error) {
	c := &Config{}
	p, err := Path()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, c); err != nil {
			return nil, errors.New("invalid config file " + p + ": " + err.Error())
		}
	case !errors.Is(err, os.ErrNotExist):
		return nil, err
	}
	return c, nil
}

// envValue returns the trimmed value of an environment variable, so CRLF line
// endings or stray spaces never reach a header or URL. All-whitespace counts
// as empty.
func envValue(name string) string { return strings.TrimSpace(os.Getenv(name)) }

// Load resolves the configuration.
//
//  1. A saved login wins: config.json has a URL and the keychain holds a token
//     for that site's origin. URL and email come from the file, the token from
//     the keychain, and the environment is not consulted at all (it never
//     overrides a login, and an empty variable changes nothing).
//  2. Only without a saved login are CONFLUENCE_URL, CONFLUENCE_EMAIL and
//     CONFLUENCE_TOKEN used. There is no fallback to JIRA_* and none to a
//     token in a file.
//
// A keychain that cannot be read (locked) is an error, not a silent switch to
// the environment.
func Load() (*Config, error) {
	f, err := LoadFile()
	if err != nil {
		return nil, err
	}
	if f.URL != "" && Keychain != nil {
		u, err := NormalizeURL("config file url", f.URL)
		if err != nil {
			return nil, err
		}
		t, err := Keychain.Get(Origin(u))
		if err != nil && !errors.Is(err, ErrNotFound) {
			return nil, err
		}
		if t != "" {
			c := &Config{URL: u, Email: strings.TrimSpace(f.Email), Token: t,
				URLSource: SourceLoginFile, TokenSource: SourceKeychain}
			if c.Email != "" {
				c.EmailSource = SourceLoginFile
			}
			return c, nil
		}
	}
	c := &Config{}
	if v := envValue("CONFLUENCE_URL"); v != "" {
		u, err := NormalizeURL("CONFLUENCE_URL", v)
		if err != nil {
			return nil, err
		}
		c.URL, c.URLSource = u, SourceEnvURL
	}
	if v := envValue("CONFLUENCE_EMAIL"); v != "" {
		c.Email, c.EmailSource = v, SourceEnvEmail
	}
	if v := envValue("CONFLUENCE_TOKEN"); v != "" {
		c.Token, c.TokenSource = v, SourceEnvToken
	}
	return c, nil
}

// NormalizeURL turns what a user typed into the site origin. A trailing slash
// and a trailing /wiki are dropped (people paste the wiki URL). Any other
// path, a query, a fragment or user info is refused, as is anything but https
// (credentials are sent to it), except loopback hosts, which keeps local fakes
// usable. name is the setting's name for the error message.
func NormalizeURL(name, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", errors.New(name + " must be an https URL, got " + raw)
	}
	if u.RawQuery != "" || u.Fragment != "" || u.User != nil || u.ForceQuery {
		return "", errors.New(name + " must be the site URL without query, fragment or user info")
	}
	p := strings.TrimRight(u.Path, "/")
	if p != "" {
		p = path.Clean(p) // "//wiki//" is /wiki
	}
	if strings.EqualFold(p, "/wiki") {
		p = ""
	}
	if p != "" {
		return "", errors.New(name + " must be the site URL (like https://x.atlassian.net), without the path " + p)
	}
	u.Path, u.RawPath = "", ""
	u.Host = strings.ToLower(u.Host)
	out := u.String()
	if err := CheckURL(name, out); err != nil {
		return "", err
	}
	return out, nil
}

// CheckURL requires an https URL for name (credentials travel to it), except
// for loopback hosts (127.0.0.1, ::1, localhost). An empty URL is fine: other
// checks report missing values.
func CheckURL(name, raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return errors.New(name + " must be an https URL, got " + raw)
	}
	if u.Scheme == "https" {
		return nil
	}
	if h := u.Hostname(); u.Scheme == "http" && (h == "localhost" || h == "127.0.0.1" || h == "::1") {
		return nil
	}
	return errors.New(name + " must be an https URL (credentials are sent to it), got " + raw)
}

// SameServer reports whether two base URLs name the same scheme and host,
// ignoring case, a trailing slash, the path and a default port.
func SameServer(a, b string) bool {
	return origin(a) == origin(b)
}

func origin(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return strings.ToLower(strings.TrimRight(raw, "/"))
	}
	scheme, host := strings.ToLower(u.Scheme), strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" || (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if strings.Contains(host, ":") { // IPv6 literal
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	return scheme + "://" + host
}

// Save writes URL and email (nothing else exists in the JSON form) with 0600
// permissions. The data goes to a 0600 temp file in the same directory that
// is renamed over the target, so a failed write keeps the old file. A
// symlinked config file is written through, so the link survives.
func Save(c *Config) (string, error) {
	p, err := Path()
	if err != nil {
		return "", err
	}
	target := p
	if r, err := filepath.EvalSymlinks(p); err == nil {
		target = r
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, ".config-*.tmp") // created 0600
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	ok := false
	defer func() {
		if !ok {
			f.Close()
			os.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		return "", err
	}
	if err := f.Sync(); err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, target); err != nil {
		return "", err
	}
	ok = true
	return p, nil
}

// SaveLogin is what `cfl login` does after it verified the credentials: normalise the URL, store the token in
// the keychain (read back to confirm), then write URL and email to the config
// file. The keychain comes first, so a failure never leaves a file that points
// at a missing token. There is no file fallback: without a keychain it fails.
func SaveLogin(rawURL, email, token string) (path string, err error) {
	u, err := NormalizeURL("url", rawURL)
	if err != nil {
		return "", err
	}
	email = strings.TrimSpace(email)
	if email == "" {
		return "", errors.New("email is required")
	}
	if strings.TrimSpace(token) == "" {
		return "", errors.New("token is empty")
	}
	if Keychain == nil {
		return "", errors.New("no keychain on this system: cfl login needs the macOS keychain (use CONFLUENCE_URL, CONFLUENCE_EMAIL and CONFLUENCE_TOKEN instead)")
	}
	acct := Origin(u)
	prev, perr := Keychain.Get(acct)
	if perr != nil && !errors.Is(perr, ErrNotFound) {
		return "", perr
	}
	if err := Keychain.Set(acct, token); err != nil {
		return "", err
	}
	p, err := Save(&Config{URL: u, Email: email})
	if err != nil {
		// Undo the keychain write so token and file stay a matching pair.
		var rerr error
		if perr == nil && prev != "" {
			rerr = Keychain.Set(acct, prev)
		} else {
			rerr = Keychain.Delete(acct)
		}
		if rerr != nil {
			return "", fmt.Errorf("%w (and restoring the previous keychain entry for %s failed: %v)", err, acct, rerr)
		}
		return "", err
	}
	return p, nil
}
