// Package client is a minimal Confluence Cloud REST client (v2 and v1).
//
// Safety rules, each pinned by a test:
//   - Credentials go only to the configured site or, once resolved, to the
//     Atlassian gateway built from that site's cloudId. Every request URL is
//     built from our own base and a site-relative path; a URL supplied by the
//     server is never requested.
//   - Redirects are never followed; a 3xx is an error naming the target
//     without its query.
//   - Reads retry once on 429/503; writes are never retried.
package client

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/paulochang/confluence-cli/internal/config"
)

// Options are the client's TLS options for corporate proxies, set by the
// --insecure and --ca-file flags. They apply to every host the client talks
// to: the site, the gateway and the media host of an attachment download.
type Options struct {
	Insecure bool   // skip certificate verification (every host)
	CAFile   string // extra root certificates, PEM (every host)
}

// Client talks to Confluence with Basic email:token, on the site or on the
// Atlassian gateway.
type Client struct {
	BaseURL string // the site, or the gateway once resolved
	Email   string
	Token   string
	HTTP    *http.Client

	// Where the credentials came from (config.Source values), for the source
	// note on 401 and 403 errors. Empty means unknown.
	emailSource, tokenSource config.Source

	site    string // the configured site; BaseURL's origin until the route changes
	settled bool   // the route is final: the site answered definitely, or the gateway was resolved
}

// GatewayBase is the Atlassian gateway; the target becomes
// GatewayBase + "/" + cloudId when the site refuses the token. A variable so
// tests can point it at a fake.
var GatewayBase = "https://api.atlassian.com/ex/confluence"

// sleep waits between a failed read and its one retry. A variable so tests
// can record the delay instead of waiting.
var sleep = time.Sleep

const (
	// maxRetryAfter is the longest Retry-After a read honours; a longer wait
	// is reported instead.
	maxRetryAfter = 10 * time.Second
	// defaultRetryWait applies when a 429/503 carries no usable Retry-After.
	defaultRetryWait = time.Second
	// maxBody caps how much of a response is read.
	maxBody = 64 << 20
)

// Error is a parsed Confluence error response.
type Error struct {
	Status   int
	Messages []string
	Raw      string
	// Gateway marks an answer from the Atlassian gateway, not the site.
	Gateway bool
	// Source says where the rejected credential came from, e.g. "token from
	// keychain (cfl login)". Set on 401 and 403 only; never a value, length
	// or prefix.
	Source string

	// cannotAccess: 403 "Request rejected because caller cannot access Confluence".
	cannotAccess bool
}

const (
	cannotAccessMarker = "cannot access Confluence"
	cannotAccessHint   = "login refused: the email or API token is wrong, or the account or token has no Confluence access (the site answers both the same way)"
	notFoundMsg        = "not found or not visible to this account"
	credentialsHint    = "unauthorized (check the email and token)"
)

func (e *Error) Error() string {
	msg := strings.Join(e.Messages, "; ")
	if msg == "" {
		msg = http.StatusText(e.Status)
	}
	if msg == "" {
		msg = "no details"
	}
	if e.Source != "" {
		msg += " (" + e.Source + ")"
	}
	svc := "confluence"
	if e.Gateway {
		svc = "confluence gateway"
	}
	return fmt.Sprintf("%s: HTTP %d: %s", svc, e.Status, msg)
}

// credentialSource describes where the credentials came from, or "" when
// unknown. The email is named only when it was given on its own (a flag).
func (c *Client) credentialSource() string {
	if c.tokenSource == "" {
		return ""
	}
	tok := "token from " + string(c.tokenSource)
	if c.emailSource == config.SourceFlag {
		return "email from --email, " + tok
	}
	return tok
}

// New builds a client from a resolved configuration. A missing value is an
// error naming how to supply it.
func New(cfg *config.Config, opts Options) (*Client, error) {
	if cfg.URL == "" {
		return nil, errors.New("no Confluence URL configured (run `cfl login` or set CONFLUENCE_URL)")
	}
	if cfg.Token == "" {
		return nil, errors.New("no credentials configured (run `cfl login` or set CONFLUENCE_TOKEN)")
	}
	if cfg.Email == "" {
		return nil, errors.New("no Confluence email configured (run `cfl login` or set CONFLUENCE_EMAIL)")
	}
	site, err := config.NormalizeURL("Confluence URL", cfg.URL)
	if err != nil {
		return nil, err
	}
	if err := config.CheckURL("gateway URL", GatewayBase); err != nil {
		return nil, err
	}
	tlsCfg := &tls.Config{InsecureSkipVerify: opts.Insecure}
	if opts.CAFile != "" {
		pem, err := os.ReadFile(opts.CAFile)
		if err != nil {
			return nil, fmt.Errorf("--ca-file: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("--ca-file: no certificates found in %s", opts.CAFile)
		}
		tlsCfg.RootCAs = pool
	}
	// Clone the default transport so HTTP/2, proxy and dial/TLS timeouts are kept.
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = tlsCfg
	tr.ResponseHeaderTimeout = 60 * time.Second
	return &Client{
		BaseURL: site,
		Email:   cfg.Email,
		Token:   cfg.Token,
		HTTP:    &http.Client{Timeout: 60 * time.Second, Transport: tr, CheckRedirect: noRedirect},
		site:    site,

		emailSource: cfg.EmailSource, tokenSource: cfg.TokenSource,
	}, nil
}

// tlsHint appends what to do to a certificate verification failure, so a
// corporate TLS proxy is recognised at once. Other errors pass unchanged.
func tlsHint(err error) error {
	var ua x509.UnknownAuthorityError
	var ci x509.CertificateInvalidError
	var he x509.HostnameError
	var cv *tls.CertificateVerificationError
	switch {
	case errors.As(err, &ua):
		return &tlsError{err, "the TLS certificate is not trusted; add the proxy's CA with --ca-file FILE, or skip verification with --insecure"}
	case errors.As(err, &ci):
		if ci.Reason == x509.Expired {
			return &tlsError{err, "the server's TLS certificate is expired or not yet valid"}
		}
		return &tlsError{err, "the TLS certificate could not be verified"}
	case errors.As(err, &he):
		return &tlsError{err, "the TLS certificate does not match the host"}
	case errors.As(err, &cv):
		return &tlsError{err, "the TLS certificate could not be verified"}
	}
	return err
}

type tlsError struct {
	err  error
	hint string
}

func (e *tlsError) Error() string { return e.err.Error() + " (" + e.hint + ")" }
func (e *tlsError) Unwrap() error { return e.err }

// noRedirect makes an http.Client hand back a 3xx response instead of
// following it: following would send the credentials wherever the server says
// and replay a POST/PUT as a bodyless GET.
func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// Base is the URL requests go to now. It changes to the gateway when the site
// refuses the token and the gateway accepts it.
func (c *Client) Base() string { return c.BaseURL }

// Site is the configured site origin, whatever route requests take now. Use it
// to build browser URLs and to recognise URLs on the configured host.
func (c *Client) Site() string { return c.site }

// Gateway reports whether requests go through the Atlassian gateway instead
// of the site.
func (c *Client) Gateway() bool {
	return c.site != "" && !config.SameServer(c.BaseURL, c.site)
}

// jsonClient returns HTTP, or a redirect-refusing default for a Client built
// without New.
func (c *Client) jsonClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 60 * time.Second, CheckRedirect: noRedirect}
}

// checkPath enforces the path rule: site-relative, starting /wiki/, no query
// or fragment (those go in the query argument), no dot segments and no
// absolute URL.
func checkPath(p string) error {
	bad := func(why string) error { return fmt.Errorf("bad API path %q: %s", p, why) }
	if !strings.HasPrefix(p, "/wiki/") {
		return bad("must start with /wiki/")
	}
	if strings.ContainsAny(p, "?#\\") {
		return bad("must not contain ? # or a backslash (use the query)")
	}
	for _, r := range p {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return bad("must not contain control characters or spaces")
		}
	}
	dec, err := url.PathUnescape(p)
	if err != nil {
		return bad("bad percent-encoding")
	}
	for _, s := range []string{p, dec} {
		if strings.Contains(s, "//") {
			return bad("must not contain //")
		}
		for _, seg := range strings.Split(s, "/") {
			if seg == ".." || seg == "." {
				return bad("must not contain . or .. segments")
			}
		}
	}
	return nil
}

// Do sends a JSON request to the configured site (or its resolved gateway).
// path is site-relative and starts /wiki/; body and out may be nil.
func (c *Client) Do(method, path string, query url.Values, body, out any) error {
	var payload []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = b
	}
	return c.doBytes(method, path, query.Encode(), payload, out)
}

// doBytes is Do with the body and the query already encoded. It checks the
// path, then runs the request through the route resolution.
func (c *Client) doBytes(method, path, rawQuery string, payload []byte, out any) error {
	if err := checkPath(path); err != nil {
		return err
	}
	attempt := func() error {
		u := c.BaseURL + path
		if rawQuery != "" {
			u += "?" + rawQuery
		}
		var rdr io.Reader
		if payload != nil {
			rdr = bytes.NewReader(payload)
		}
		req, err := http.NewRequest(method, u, rdr)
		if err != nil {
			return err
		}
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		return c.send(req, out)
	}
	return c.settleRoute(attempt(), attempt)
}

// refusesSite reports whether err is the site saying "this credential does not
// work here": a 401, or the 403 "caller cannot access Confluence" that a
// scoped token gets on the site (the site then needs the gateway).
func refusesSite(err error) (*Error, bool) {
	var e *Error
	if !errors.As(err, &e) {
		return nil, false
	}
	return e, e.Status == 401 || (e.Status == 403 && e.cannotAccess)
}

// settleRoute is the route resolution. Without a settled route, such a refusal
// from the site makes it look up the cloudId (unauthenticated), switch to the
// gateway and retry once; any other definite answer from the site settles the
// route as it is. If the gateway refuses too, the route goes back to the site
// and the site's own error is returned: an answer from the gateway says
// nothing about the configured site.
func (c *Client) settleRoute(err error, retry func() error) error {
	if c.settled {
		return err
	}
	e, refused := refusesSite(err)
	if !refused {
		// Settle only on a definite answer: success, or a client error that
		// is not transient. 5xx, 408, 429 and network errors say nothing
		// about the route.
		if err == nil || (errors.As(err, &e) && e.Status >= 400 && e.Status < 500 && e.Status != 408 && e.Status != 429) {
			c.settled = true
		}
		return err
	}
	c.settled = true // one attempt per run, whatever happens
	site := c.BaseURL
	gw, gerr := c.gatewayURL(site)
	if gerr != nil {
		return err // not a Cloud site, or no tenant info: the site's error stands
	}
	c.BaseURL = gw
	rerr := retry()
	if _, gwRefused := refusesSite(rerr); gwRefused {
		if ge, _ := refusesSite(rerr); strings.Contains(strings.Join(ge.Messages, " "), scopeMismatch) {
			return rerr // the gateway knows this token but not this scope: keep the route
		}
		c.BaseURL = site // the gateway refuses the credentials too
		return err
	}
	var re *Error
	if errors.As(rerr, &re) {
		re.Gateway = true
	}
	return rerr
}

const scopeMismatch = "scope does not match"

var cloudIDRe = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

// gatewayURL fetches <site>/_edge/tenant_info, without credentials, and
// builds the gateway URL from its cloudId.
func (c *Client) gatewayURL(site string) (string, error) {
	req, err := http.NewRequest("GET", strings.TrimRight(site, "/")+"/_edge/tenant_info", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.jsonClient().Do(req)
	if err != nil {
		return "", tlsHint(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	var ti struct {
		CloudID string `json:"cloudId"`
	}
	if resp.StatusCode != 200 || json.Unmarshal(data, &ti) != nil || !cloudIDRe.MatchString(ti.CloudID) {
		return "", fmt.Errorf("no tenant info at %s", site)
	}
	return strings.TrimRight(GatewayBase, "/") + "/" + ti.CloudID, nil
}

// send runs one request (with the one read retry) and decodes a JSON answer
// into out. The credentials are set here, on a URL built from BaseURL.
func (c *Client) send(req *http.Request, out any) error {
	return c.sendWith(c.jsonClient(), req, out)
}

// sendWith is send through the given http.Client (an upload needs a longer timeout).
func (c *Client) sendWith(hc *http.Client, req *http.Request, out any) error {
	if c.Email == "" {
		return errors.New("no Confluence email configured (run `cfl login` or set CONFLUENCE_EMAIL)")
	}
	req.SetBasicAuth(c.Email, c.Token)
	req.Header.Set("Accept", "application/json")
	resp, data, err := c.exchange(hc, req)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		return c.responseError(req, resp, data)
	}
	if raw, ok := out.(*Raw); ok { // keep the bytes as received; they are still checked as JSON below
		raw.Body = data
		out = nil
	}
	var bad bool
	switch {
	case out != nil && len(data) > 0:
		bad = json.Unmarshal(data, out) != nil
	case out == nil && len(bytes.TrimSpace(data)) > 0:
		bad = !json.Valid(data)
	}
	if bad {
		// Typically a captive portal, SSO page or wrong site URL answering 200 with HTML.
		ct, _, _ := strings.Cut(resp.Header.Get("Content-Type"), ";")
		return fmt.Errorf("confluence: %s %s: HTTP %d but response is not JSON (%s): %s",
			req.Method, req.URL.Path, resp.StatusCode, strings.TrimSpace(ct), bodySummary(data, 200))
	}
	return nil
}

// exchange performs the HTTP call. A GET answered 429 or 503 is repeated once
// after Retry-After (at most maxRetryAfter; a longer wait is not taken). Any
// other method is sent exactly once: a write that may have been applied must
// not be replayed.
func (c *Client) exchange(hc *http.Client, req *http.Request) (*http.Response, []byte, error) {
	do := func(r *http.Request) (*http.Response, []byte, error) {
		resp, err := hc.Do(r)
		if err != nil {
			return nil, nil, tlsHint(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
		return resp, data, err
	}
	resp, data, err := do(req)
	if err != nil || req.Method != http.MethodGet || (resp.StatusCode != 429 && resp.StatusCode != 503) {
		return resp, data, err
	}
	wait, ok := retryAfter(resp.Header.Get("Retry-After"))
	if !ok {
		return resp, data, nil
	}
	sleep(wait)
	return do(req.Clone(req.Context()))
}

// retryAfter parses a Retry-After header (seconds or an HTTP date). ok is
// false when the wait is longer than maxRetryAfter. A missing or unusable
// header means defaultRetryWait.
func retryAfter(h string) (wait time.Duration, ok bool) {
	h = strings.TrimSpace(h)
	wait = defaultRetryWait
	if n, err := strconv.Atoi(h); err == nil && n >= 0 {
		wait = time.Duration(n) * time.Second
	} else if t, err := http.ParseTime(h); err == nil {
		wait = max(time.Until(t), 0)
	}
	return wait, wait <= maxRetryAfter
}

// responseError turns a non-2xx response and its (already read) body into an
// *Error: parsed body, credential source on 401/403, and for a 3xx the
// Location without its query string or fragment, since a signed redirect URL
// carries a secret in its query.
func (c *Client) responseError(req *http.Request, resp *http.Response, body []byte) *Error {
	e := parseError(resp.StatusCode, body)
	switch {
	case resp.StatusCode == 401 || resp.StatusCode == 403:
		e.Source = c.credentialSource()
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		shown := resp.Header.Get("Location")
		if shown == "" {
			e.Messages = []string{"redirect without a target (check the Confluence URL)"}
			break
		}
		if next, err := req.URL.Parse(shown); err == nil {
			shown = next.String()
		}
		// A redirect has no useful body; name where it pointed. Nothing was requested there.
		e.Messages = []string{"redirected to " + hideQuery(shown) + ", not followed (check the Confluence URL)"}
	case (resp.StatusCode == 429 || resp.StatusCode == 503) && resp.Header.Get("Retry-After") != "":
		e.Messages = append(e.Messages, "Retry-After "+strings.TrimSpace(resp.Header.Get("Retry-After")))
	}
	return e
}

// hideQuery drops the query string, fragment and user info of a URL. An
// unparsable value is cut at the first '?' or '#'.
func hideQuery(loc string) string {
	if u, err := url.Parse(loc); err == nil {
		u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment, u.User = "", false, "", "", nil
		return u.String()
	}
	if i := strings.IndexAny(loc, "?#"); i >= 0 {
		return loc[:i]
	}
	return loc
}

var titleRe = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

// bodySummary describes a non-JSON body briefly: the HTML <title> if there is
// one, else the whitespace-collapsed start of the body.
func bodySummary(data []byte, max int) string {
	s := string(data)
	if m := titleRe.FindStringSubmatch(s); m != nil {
		if t := snippet(m[1], max); t != "" {
			return t
		}
	}
	return snippet(s, max)
}

// snippet collapses whitespace and truncates to at most max bytes on a rune boundary.
func snippet(s string, max int) string {
	s = strings.Join(strings.FieldsFunc(s, unicode.IsSpace), " ")
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "..."
}

// javaClassPrefix is the qualified exception class v1 puts before its reason
// ("com.atlassian...BadRequestException: Missing closing parenthesis").
var javaClassPrefix = regexp.MustCompile(`^(?:[a-z][a-z0-9_]*\.)+[A-Z][A-Za-z0-9_]*: `)

// parseError understands the two shapes Confluence uses and anything else.
//
//	v1 and v2 auth refusals, v1 errors: {"statusCode":403,"message":"..."}
//	v2:                                 {"errors":[{"status":404,"code":"NOT_FOUND","title":"Not Found","detail":null}]}
//
// A body that is neither (proxy, login page) is summarised, never dumped.
// 401, 403 "cannot access Confluence" and 404 get a fixed explanation in place
// of the server's text.
func parseError(status int, data []byte) *Error {
	e := &Error{Status: status, Raw: string(data)}
	var p struct {
		Message string          `json:"message"`
		Reason  string          `json:"reason"`
		Errors  json.RawMessage `json:"errors"`
	}
	if json.Unmarshal(data, &p) == nil {
		var list []struct {
			Title  string `json:"title"`
			Detail string `json:"detail"`
			Code   string `json:"code"`
		}
		if json.Unmarshal(p.Errors, &list) == nil {
			for _, it := range list {
				switch {
				case it.Detail != "":
					e.Messages = append(e.Messages, it.Detail)
				case it.Title != "":
					e.Messages = append(e.Messages, it.Title)
				case it.Code != "":
					e.Messages = append(e.Messages, it.Code)
				}
			}
		}
		if p.Message != "" {
			e.Messages = append(e.Messages, snippet(javaClassPrefix.ReplaceAllString(p.Message, ""), 200))
		}
		if p.Reason != "" {
			e.Messages = append(e.Messages, snippet(p.Reason, 200))
		}
	}
	if len(e.Messages) == 0 && len(bytes.TrimSpace(data)) > 0 {
		e.Messages = []string{bodySummary(data, 200)}
	}
	joined := strings.Join(e.Messages, "; ")
	switch {
	case status == 403 && strings.Contains(joined, cannotAccessMarker):
		e.cannotAccess = true
		e.Messages = []string{cannotAccessHint}
	case status == 401:
		if len(e.Messages) == 0 {
			e.Messages = []string{credentialsHint}
		} else if !strings.Contains(joined, "check the email and token") {
			e.Messages[0] = credentialsHint + ": " + e.Messages[0]
		}
	case status == 404:
		e.Messages = []string{notFoundMsg}
	}
	return e
}
