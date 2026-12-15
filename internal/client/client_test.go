package client_test

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/paulochang/confluence-cli/internal/client"
	"github.com/paulochang/confluence-cli/internal/config"
)

func TestBasicAuthAndRequestShape(t *testing.T) {
	site, log := fakeHost(t, func(r rec, w http.ResponseWriter) { io.WriteString(w, fixture(t, "user-current.json")) })
	c := newClient(t, site.URL+"/wiki/") // a pasted /wiki is stripped by New
	var out struct{ AccountID, Type string }
	var raw map[string]any
	if err := c.Do("GET", "/wiki/rest/api/user/current", nil, nil, &raw); err != nil {
		t.Fatal(err)
	}
	_ = out
	if raw["type"] != "known" {
		t.Errorf("decoded %v", raw["type"])
	}
	r := log.reqs[0]
	if r.Path != "/wiki/rest/api/user/current" || r.Header.Get("Authorization") != basic(testEmail, testToken) || r.Header.Get("Accept") != "application/json" {
		t.Errorf("request %+v", r)
	}
}

func TestPathRules(t *testing.T) {
	site, log := fakeHost(t, func(r rec, w http.ResponseWriter) { io.WriteString(w, `{}`) })
	c := newClient(t, site.URL)
	for _, bad := range []string{
		"/rest/api/user/current", "wiki/api/v2/pages", "https://evil.example/wiki/x", "//evil.example/wiki/x", "/wiki/../admin",
		"/wiki/api/%2e%2e/x", "/wiki/api/v2/pages?x=1", "/wiki/a#b", "/wiki/a b", "/wiki//x", "/wiki/./x", "/wiki/a\\b", "/wiki", "",
	} {
		if err := get(c, bad); err == nil || !strings.Contains(err.Error(), "bad API path") {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
	if log.n() != 0 {
		t.Errorf("bad paths sent %d requests", log.n())
	}
}

func TestNewValidates(t *testing.T) {
	for name, tc := range map[string]struct {
		cfg  config.Config
		want string
	}{
		"url":      {config.Config{Email: "a@x", Token: "t"}, "CONFLUENCE_URL"},
		"token":    {config.Config{URL: "https://x.atlassian.net", Email: "a@x"}, "CONFLUENCE_TOKEN"},
		"email":    {config.Config{URL: "https://x.atlassian.net", Token: "t"}, "CONFLUENCE_EMAIL"},
		"http":     {config.Config{URL: "http://x.example.com", Email: "a@x", Token: "t"}, "https"},
		"with-dir": {config.Config{URL: "https://x.atlassian.net/other", Email: "a@x", Token: "t"}, "without the path"},
	} {
		if _, err := client.New(&tc.cfg, client.Options{}); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	c, err := client.New(&config.Config{URL: "https://x.atlassian.net/wiki", Email: "a@x", Token: "t"}, client.Options{})
	if err != nil || c.Base() != "https://x.atlassian.net" {
		t.Errorf("%v %v", c, err)
	}
	if _, err := client.New(&config.Config{URL: "https://x.atlassian.net", Email: "a@x", Token: "t"}, client.Options{CAFile: "/nonexistent.pem"}); err == nil {
		t.Error("missing CA file accepted")
	}
}

func TestInsecureOption(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{}`) }))
	t.Cleanup(srv.Close)
	cfg := &config.Config{URL: srv.URL, Email: "a@x", Token: "t"}
	c, _ := client.New(cfg, client.Options{})
	if err := get(c, "/wiki/api/v2/spaces"); err == nil {
		t.Error("untrusted certificate accepted")
	}
	c, _ = client.New(cfg, client.Options{Insecure: true})
	if err := get(c, "/wiki/api/v2/spaces"); err != nil {
		t.Errorf("insecure: %v", err)
	}
}

func TestNonJSONSuccessIsAnError(t *testing.T) {
	site, _ := fakeHost(t, func(r rec, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, "<html><head><title>Sign in</title></head><body>x</body></html>")
	})
	c := newClient(t, site.URL)
	var out map[string]any
	err := c.Do("GET", "/wiki/api/v2/spaces", nil, nil, &out)
	if err == nil || !contains(err.Error(), "not JSON", "Sign in") {
		t.Errorf("err = %v", err)
	}
}

// ---- error parsing ----

func errClient(t *testing.T, status int, body string, cfg config.Config) *client.Client {
	t.Helper()
	site, _ := fakeHost(t, func(r rec, w http.ResponseWriter) {
		if r.Path == "/_edge/tenant_info" {
			w.WriteHeader(404) // no gateway fallback in these tests
			return
		}
		w.WriteHeader(status)
		io.WriteString(w, body)
	})
	cfg.URL = site.URL
	return newClientCfg(t, cfg)
}

func TestErrorFixtures(t *testing.T) {
	kc := config.Config{TokenSource: config.SourceKeychain}
	// 403 "caller cannot access Confluence" (real body, v1 and v2 refusal)
	err := get(errClient(t, 403, fixture(t, "error-403-cannot-access.json"), kc), "/wiki/rest/api/user/current")
	want := "confluence: HTTP 403: login refused: the email or API token is wrong, or the account or token has no Confluence access (the site answers both the same way) (token from keychain (cfl login))"
	if err == nil || err.Error() != want {
		t.Errorf("403:\n got %v\nwant %s", err, want)
	}
	if strings.Contains(err.Error(), "StacklessResponse") || strings.Contains(err.Error(), "\n") {
		t.Errorf("server text leaked or multi-line: %q", err)
	}
	// 404 v2 (real body)
	err = get(errClient(t, 404, fixture(t, "error-404-v2.json"), kc), "/wiki/api/v2/pages/0")
	if err == nil || err.Error() != "confluence: HTTP 404: not found or not visible to this account" {
		t.Errorf("404: %v", err)
	}
}

func TestErrorBodies(t *testing.T) {
	kc := config.Config{TokenSource: config.SourceKeychain}
	for name, tc := range map[string]struct {
		status int
		body   string
		cfg    config.Config
		want   string
	}{
		"v2 conflict with detail": {409, `{"errors":[{"status":409,"code":"CONFLICT","title":"Conflict","detail":"A page with this title already exists"}]}`, kc,
			"confluence: HTTP 409: A page with this title already exists"},
		"v2 title only": {400, `{"errors":[{"status":400,"code":"X","title":"Bad Request","detail":null}]}`, kc, "confluence: HTTP 400: Bad Request"},
		"v1 message":    {400, `{"statusCode":400,"message":"bad cql"}`, kc, "confluence: HTTP 400: bad cql"},
		"plain 403":     {403, `{"statusCode":403,"message":"No permission"}`, kc, "confluence: HTTP 403: No permission (token from keychain (cfl login))"},
		"403 env":       {403, `{"statusCode":403,"message":"No permission"}`, config.Config{TokenSource: config.SourceEnvToken}, "confluence: HTTP 403: No permission (token from CONFLUENCE_TOKEN (no keychain login))"},
		"401 stdin":     {401, `{"message":"Unauthorized"}`, config.Config{TokenSource: config.SourceStdin, EmailSource: config.SourceFlag}, "confluence: HTTP 401: unauthorized (check the email and token): Unauthorized (email from --email, token from stdin)"},
		"401 empty":     {401, ``, kc, "confluence: HTTP 401: unauthorized (check the email and token) (token from keychain (cfl login))"},
		"401 unknown":   {401, ``, config.Config{}, "confluence: HTTP 401: unauthorized (check the email and token)"},
		"500 no source": {500, `{"message":"boom"}`, kc, "confluence: HTTP 500: boom"},
		"html":          {502, "<html><title>Bad gateway</title><body>" + strings.Repeat("x", 5000) + "</body></html>", kc, "confluence: HTTP 502: Bad gateway"},
		"text":          {500, "plain\ntext  body", kc, "confluence: HTTP 500: plain text body"},
		"empty 500":     {500, ``, kc, "confluence: HTTP 500: Internal Server Error"},
		"429 hint":      {429, `{"message":"slow down"}`, kc, "confluence: HTTP 429: slow down"},
	} {
		t.Run(name, func(t *testing.T) {
			noSleep(t)
			err := get(errClient(t, tc.status, tc.body, tc.cfg), "/wiki/api/v2/pages")
			if err == nil || err.Error() != tc.want {
				t.Errorf("\n got %v\nwant %s", err, tc.want)
			}
		})
	}
}

func TestErrorsNeverContainTheToken(t *testing.T) {
	for _, st := range []int{401, 403, 404, 500} {
		err := get(errClient(t, st, `{"message":"x"}`, config.Config{TokenSource: config.SourceEnvToken}), "/wiki/api/v2/pages")
		if err == nil || strings.Contains(err.Error(), testToken) {
			t.Errorf("%d: %v", st, err)
		}
	}
}

// ---- redirects ----

func TestRedirectNotFollowed(t *testing.T) {
	target, targetLog := fakeHost(t, func(r rec, w http.ResponseWriter) { io.WriteString(w, `{}`) })
	for _, method := range []string{"GET", "POST", "PUT", "DELETE"} {
		for _, code := range []int{301, 302, 303, 307, 308} {
			site, siteLog := fakeHost(t, func(r rec, w http.ResponseWriter) {
				w.Header().Set("Location", target.URL+"/landing?X-Amz-Signature=SECRETSIG")
				w.WriteHeader(code)
			})
			c := newClient(t, site.URL)
			err := c.Do(method, "/wiki/api/v2/pages", nil, map[string]string{"a": "b"}, nil)
			if err == nil || !contains(err.Error(), fmt.Sprintf("HTTP %d", code), "redirected to "+target.URL+"/landing", "not followed") {
				t.Errorf("%s %d: %v", method, code, err)
				continue
			}
			if strings.Contains(err.Error(), "SECRETSIG") || strings.Contains(err.Error(), "?") {
				t.Errorf("query leaked: %v", err)
			}
			if siteLog.n() != 1 {
				t.Errorf("%s %d: site saw %d requests", method, code, siteLog.n())
			}
		}
	}
	if targetLog.n() != 0 {
		t.Errorf("redirect target was requested %d times: %v", targetLog.n(), targetLog.paths())
	}
}

func TestRelativeRedirectNamesAbsoluteTargetWithoutQuery(t *testing.T) {
	site, _ := fakeHost(t, func(r rec, w http.ResponseWriter) {
		w.Header().Set("Location", "/wiki/login?next=secret#frag")
		w.WriteHeader(302)
	})
	err := get(newClient(t, site.URL), "/wiki/api/v2/pages")
	if err == nil || !strings.Contains(err.Error(), "redirected to "+site.URL+"/wiki/login,") || strings.Contains(err.Error(), "secret") {
		t.Errorf("err = %v", err)
	}
	// no Location at all
	site2, _ := fakeHost(t, func(r rec, w http.ResponseWriter) { w.WriteHeader(302) })
	if err := get(newClient(t, site2.URL), "/wiki/api/v2/pages"); err == nil || !strings.Contains(err.Error(), "redirect without a target") {
		t.Errorf("err = %v", err)
	}
}

// ---- retry ----

func TestReadRetriesOnceOn429And503(t *testing.T) {
	for _, st := range []int{429, 503} {
		sleeps := noSleep(t)
		n := 0
		site, log := fakeHost(t, func(r rec, w http.ResponseWriter) {
			n++
			if n == 1 {
				w.Header().Set("Retry-After", "3")
				w.WriteHeader(st)
				return
			}
			io.WriteString(w, `{"ok":true}`)
		})
		var out map[string]any
		if err := newClient(t, site.URL).Do("GET", "/wiki/api/v2/pages", nil, nil, &out); err != nil || out["ok"] != true {
			t.Fatalf("%d: %v %v", st, out, err)
		}
		if log.n() != 2 || len(*sleeps) != 1 || (*sleeps)[0] != "3s" {
			t.Errorf("%d: requests %d sleeps %v", st, log.n(), *sleeps)
		}
		if log.reqs[1].Header.Get("Authorization") != basic(testEmail, testToken) {
			t.Error("retry lost the credentials")
		}
	}
}

func TestReadRetryIsOnlyOnce(t *testing.T) {
	sleeps := noSleep(t)
	site, log := fakeHost(t, func(r rec, w http.ResponseWriter) {
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(429)
		io.WriteString(w, `{"message":"slow down"}`)
	})
	err := get(newClient(t, site.URL), "/wiki/api/v2/pages")
	if err == nil || !contains(err.Error(), "HTTP 429", "Retry-After 1") {
		t.Errorf("err = %v", err)
	}
	if log.n() != 2 || len(*sleeps) != 1 {
		t.Errorf("requests %d sleeps %v", log.n(), *sleeps)
	}
}

func TestRetryAfterHandling(t *testing.T) {
	for name, tc := range map[string]struct {
		header string
		retry  bool
		sleep  string
	}{
		"none":      {"", true, "1s"},
		"zero":      {"0", true, "0s"},
		"ten":       {"10", true, "10s"},
		"eleven":    {"11", false, ""},
		"huge":      {"3600", false, ""},
		"junk":      {"soon", true, "1s"},
		"past date": {"Wed, 21 Oct 2015 07:28:00 GMT", true, "0s"},
	} {
		t.Run(name, func(t *testing.T) {
			sleeps := noSleep(t)
			site, log := fakeHost(t, func(r rec, w http.ResponseWriter) {
				if tc.header != "" {
					w.Header().Set("Retry-After", tc.header)
				}
				w.WriteHeader(503)
			})
			get(newClient(t, site.URL), "/wiki/api/v2/pages")
			wantReqs := 1
			if tc.retry {
				wantReqs = 2
			}
			if log.n() != wantReqs || (tc.retry && (len(*sleeps) != 1 || (*sleeps)[0] != tc.sleep)) || (!tc.retry && len(*sleeps) != 0) {
				t.Errorf("requests %d sleeps %v", log.n(), *sleeps)
			}
		})
	}
}

func TestWritesAreNeverRetried(t *testing.T) {
	for _, method := range []string{"POST", "PUT", "DELETE"} {
		for _, st := range []int{429, 503} {
			sleeps := noSleep(t)
			site, log := fakeHost(t, func(r rec, w http.ResponseWriter) {
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(st)
			})
			err := newClient(t, site.URL).Do(method, "/wiki/api/v2/pages", nil, map[string]string{"a": "b"}, nil)
			if err == nil || log.n() != 1 || len(*sleeps) != 0 {
				t.Errorf("%s %d: err %v requests %d sleeps %v", method, st, err, log.n(), *sleeps)
			}
		}
	}
}

// ---- gateway route ----

// cloudFakes sets up a site whose answer to every API request is siteStatus
// with siteBody, serving tenant_info, and a gateway (GatewayBase) running gwFn
// (default: 200 JSON).
func cloudFakes(t *testing.T, siteStatus int, siteBody string, gwFn ...func(rec, http.ResponseWriter)) (site, gw *httptest.Server, siteLog, gwLog *hostLog) {
	t.Helper()
	site, siteLog = fakeHost(t, func(r rec, w http.ResponseWriter) {
		if r.Path == "/_edge/tenant_info" {
			io.WriteString(w, `{"cloudId":"`+cloudID+`"}`)
			return
		}
		w.WriteHeader(siteStatus)
		io.WriteString(w, siteBody)
	})
	gw, gwLog = fakeHost(t, func(r rec, w http.ResponseWriter) {
		if len(gwFn) > 0 {
			gwFn[0](r, w)
			return
		}
		io.WriteString(w, `{"accountId":"acc-1"}`)
	})
	old := client.GatewayBase
	client.GatewayBase = gw.URL + "/ex/confluence"
	t.Cleanup(func() { client.GatewayBase = old })
	return
}

func TestGatewayFallbackOnCannotAccess403(t *testing.T) {
	site, _, siteLog, gwLog := cloudFakes(t, 403, fixture(t, "error-403-cannot-access.json"))
	c := newClient(t, site.URL)
	var out map[string]any
	if err := c.Do("GET", "/wiki/rest/api/user/current", nil, nil, &out); err != nil || out["accountId"] != "acc-1" {
		t.Fatalf("%v %v", out, err)
	}
	if got := strings.Join(siteLog.paths(), ","); got != "GET /wiki/rest/api/user/current,GET /_edge/tenant_info" {
		t.Errorf("site requests: %s", got)
	}
	if h := siteLog.reqs[1].Header.Get("Authorization"); h != "" {
		t.Errorf("tenant_info got credentials: %q", h)
	}
	if got := gwLog.paths(); len(got) != 1 || got[0] != "GET /ex/confluence/"+cloudID+"/wiki/rest/api/user/current" {
		t.Errorf("gateway requests: %v", got)
	}
	if a := gwLog.reqs[0].Header.Get("Authorization"); a != basic(testEmail, testToken) {
		t.Errorf("gateway auth %q", a)
	}
	if !c.Gateway() || !strings.HasSuffix(c.Base(), "/ex/confluence/"+cloudID) {
		t.Errorf("gateway %v base %q", c.Gateway(), c.Base())
	}
	// the rest of the run goes straight to the gateway
	if err := get(c, "/wiki/api/v2/spaces"); err != nil {
		t.Fatal(err)
	}
	if siteLog.n() != 2 || gwLog.n() != 2 {
		t.Errorf("site %v gateway %v", siteLog.paths(), gwLog.paths())
	}
}

func TestGatewayFallbackOn401(t *testing.T) {
	site, _, _, gwLog := cloudFakes(t, 401, `{"message":"Unauthorized"}`)
	c := newClient(t, site.URL)
	if err := get(c, "/wiki/api/v2/spaces"); err != nil || !c.Gateway() || gwLog.n() != 1 {
		t.Errorf("err %v gateway %v requests %d", err, c.Gateway(), gwLog.n())
	}
}

func TestGatewayReplaysTheBodyOfAWrite(t *testing.T) {
	site, _, siteLog, gwLog := cloudFakes(t, 403, fixture(t, "error-403-cannot-access.json"))
	c := newClient(t, site.URL)
	if err := c.Do("POST", "/wiki/api/v2/footer-comments", nil, map[string]string{"x": "hello"}, nil); err != nil {
		t.Fatal(err)
	}
	r := gwLog.reqs[0]
	if r.Method != "POST" || string(r.Body) != `{"x":"hello"}` || r.Header.Get("Content-Type") != "application/json" {
		t.Errorf("%s %s %q", r.Method, r.Path, r.Body)
	}
	if siteLog.reqs[0].Method != "POST" || siteLog.n() != 2 {
		t.Errorf("site %v", siteLog.paths())
	}
}

func TestGatewayFailureRoutesBackToTheSite(t *testing.T) {
	body403 := fixture(t, "error-403-cannot-access.json")
	for name, gwBody := range map[string]struct {
		status int
		body   string
	}{
		"403 cannot access": {403, body403},
		"401":               {401, `{"code":401,"message":"Unauthorized"}`},
	} {
		t.Run(name, func(t *testing.T) {
			site, _, siteLog, gwLog := cloudFakes(t, 403, body403, func(r rec, w http.ResponseWriter) {
				w.WriteHeader(gwBody.status)
				io.WriteString(w, gwBody.body)
			})
			c := newClientCfg(t, config.Config{URL: site.URL, TokenSource: config.SourceKeychain})
			err := get(c, "/wiki/rest/api/user/current")
			// the site's own refusal is reported, not the gateway's
			if err == nil || err.Error() != "confluence: HTTP 403: login refused: the email or API token is wrong, or the account or token has no Confluence access (the site answers both the same way) (token from keychain (cfl login))" {
				t.Errorf("err = %v", err)
			}
			if c.Gateway() || c.Base() != site.URL {
				t.Errorf("kept the gateway: %q", c.Base())
			}
			if gwLog.n() != 1 {
				t.Errorf("gateway requests %v", gwLog.paths())
			}
			// one attempt per run: the next request goes to the site only
			get(c, "/wiki/rest/api/user/current")
			if gwLog.n() != 1 || siteLog.n() != 3 { // API, tenant_info, API
				t.Errorf("site %v gateway %v", siteLog.paths(), gwLog.paths())
			}
		})
	}
}

func TestGatewayAnswerWithoutAuthRefusalKeepsTheRoute(t *testing.T) {
	// the gateway accepted the credentials and says the page is missing: that is
	// a real answer from the right route, with the gateway named in the error
	site, _, _, _ := cloudFakes(t, 403, fixture(t, "error-403-cannot-access.json"), func(r rec, w http.ResponseWriter) {
		w.WriteHeader(404)
		io.WriteString(w, fixture(t, "error-404-v2.json"))
	})
	c := newClient(t, site.URL)
	err := get(c, "/wiki/api/v2/pages/0")
	if err == nil || err.Error() != "confluence gateway: HTTP 404: not found or not visible to this account" || !c.Gateway() {
		t.Errorf("err %v gateway %v", err, c.Gateway())
	}
}

func TestGatewayScopeErrorKeepsTheRoute(t *testing.T) {
	site, _, _, _ := cloudFakes(t, 403, fixture(t, "error-403-cannot-access.json"), func(r rec, w http.ResponseWriter) {
		w.WriteHeader(401)
		io.WriteString(w, `{"code":401,"message":"Unauthorized; scope does not match"}`)
	})
	c := newClient(t, site.URL)
	if err := get(c, "/wiki/api/v2/spaces"); err == nil || !strings.Contains(err.Error(), "scope does not match") {
		t.Errorf("err = %v", err)
	}
	if !c.Gateway() {
		t.Error("route reverted to the site")
	}
}

func TestNoFallbackForOtherAnswers(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"plain 403": {403, `{"statusCode":403,"message":"No permission"}`},
		"404":       {404, fixture(t, "error-404-v2.json")},
		"500":       {500, `{}`},
	} {
		t.Run(name, func(t *testing.T) {
			site, _, siteLog, gwLog := cloudFakes(t, tc.status, tc.body)
			c := newClient(t, site.URL)
			if err := get(c, "/wiki/api/v2/pages"); err == nil {
				t.Fatal("want an error")
			}
			if siteLog.n() != 1 || gwLog.n() != 0 || c.Gateway() {
				t.Errorf("site %v gateway %v", siteLog.paths(), gwLog.paths())
			}
		})
	}
}

func TestNoTenantInfoKeepsTheOriginalError(t *testing.T) {
	site, siteLog := fakeHost(t, func(r rec, w http.ResponseWriter) {
		if r.Path == "/_edge/tenant_info" {
			w.WriteHeader(404)
			return
		}
		w.WriteHeader(403)
		io.WriteString(w, fixture(t, "error-403-cannot-access.json"))
	})
	c := newClient(t, site.URL)
	for i := 0; i < 2; i++ {
		if err := get(c, "/wiki/api/v2/pages"); err == nil || !strings.Contains(err.Error(), "has no Confluence access") {
			t.Errorf("err = %v", err)
		}
	}
	// one lookup per run, not one per request
	if got := strings.Join(siteLog.paths(), ","); got != "GET /wiki/api/v2/pages,GET /_edge/tenant_info,GET /wiki/api/v2/pages" {
		t.Errorf("site requests: %s", got)
	}
}

func TestTransientAnswersDoNotSettleTheRoute(t *testing.T) {
	noSleep(t)
	n := 0
	site, _ := fakeHost(t, func(r rec, w http.ResponseWriter) {
		if r.Path == "/_edge/tenant_info" {
			io.WriteString(w, `{"cloudId":"`+cloudID+`"}`)
			return
		}
		n++
		if n <= 2 { // the request and its one retry
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(403)
		io.WriteString(w, fixture(t, "error-403-cannot-access.json"))
	})
	gw, _ := fakeHost(t, func(r rec, w http.ResponseWriter) { io.WriteString(w, `{}`) })
	old := client.GatewayBase
	client.GatewayBase = gw.URL + "/ex/confluence"
	t.Cleanup(func() { client.GatewayBase = old })
	c := newClient(t, site.URL)
	if err := get(c, "/wiki/api/v2/pages"); err == nil {
		t.Fatal("expected the 503")
	}
	if err := get(c, "/wiki/api/v2/pages"); err != nil || !c.Gateway() {
		t.Errorf("%v gateway=%v", err, c.Gateway())
	}
}

func TestTenantInfoCloudIDIsValidated(t *testing.T) {
	site, _ := fakeHost(t, func(r rec, w http.ResponseWriter) {
		if r.Path == "/_edge/tenant_info" {
			io.WriteString(w, `{"cloudId":"../evil?x=1"}`)
			return
		}
		w.WriteHeader(401)
	})
	c := newClient(t, site.URL)
	if err := get(c, "/wiki/api/v2/pages"); err == nil || c.Gateway() {
		t.Errorf("err %v gateway %v", err, c.Gateway())
	}
}

// ---- credentials never cross hosts ----

// authRecorder logs the host and Authorization header of every request that
// leaves the client, whatever server answers it.
type authRecorder struct {
	next http.RoundTripper
	mu   chan struct{}
	seen []string // "host auth?"
}

func (a *authRecorder) RoundTrip(r *http.Request) (*http.Response, error) {
	a.mu <- struct{}{}
	a.seen = append(a.seen, r.URL.Host+" "+fmt.Sprint(r.Header.Get("Authorization") != ""))
	<-a.mu
	return a.next.RoundTrip(r)
}

func TestAuthorizationOnlyGoesToTheConfiguredOriginOrGateway(t *testing.T) {
	foreign, foreignLog := fakeHost(t, func(r rec, w http.ResponseWriter) { io.WriteString(w, `{"results":[]}`) })
	site, gw, _, _ := cloudFakes(t, 403, fixture(t, "error-403-cannot-access.json"), func(r rec, w http.ResponseWriter) {
		if strings.HasSuffix(r.Path, "/redirect") {
			w.Header().Set("Location", foreign.URL+"/x?sig=1")
			w.WriteHeader(302)
			return
		}
		// a list whose first page's next points at the foreign host
		if strings.Contains(r.Query, "cursor") {
			io.WriteString(w, `{"results":[{"id":"2"}]}`)
			return
		}
		io.WriteString(w, `{"results":[{"id":"1"}],"_links":{"next":"`+foreign.URL+`/wiki/api/v2/pages?cursor=c2"}}`)
	})
	c := newClient(t, site.URL)
	rt := &authRecorder{next: c.HTTP.Transport, mu: make(chan struct{}, 1)}
	c.HTTP.Transport = rt
	if err := get(c, "/wiki/api/v2/redirect"); err == nil { // resolves the gateway, then hits the redirect there
		t.Fatal("want the redirect error")
	}
	if _, err := c.List("/wiki/api/v2/pages", nil, 0, 25); err != nil {
		t.Fatal(err)
	}
	if foreignLog.n() != 0 {
		t.Errorf("foreign host requested: %v", foreignLog.paths())
	}
	siteHost, gwHost := strings.TrimPrefix(site.URL, "http://"), strings.TrimPrefix(gw.URL, "http://")
	sawGateway := false
	for _, s := range rt.seen {
		host, auth, _ := strings.Cut(s, " ")
		if host != siteHost && host != gwHost {
			t.Errorf("request to unexpected host %q", host)
		}
		sawGateway = sawGateway || host == gwHost
		_ = auth
	}
	if !sawGateway {
		t.Error("scenario never reached the gateway")
	}
}

func TestErrorDropsAJavaClassPrefix(t *testing.T) {
	for in, want := range map[string]string{
		"com.atlassian.confluence.api.service.exceptions.api.BadRequestException: Missing closing parenthesis near field (()": "Missing closing parenthesis near field (()",
		"java.lang.IllegalStateException: boom": "boom",
		"Bad request: not a class":              "Bad request: not a class",
		"see com.example.Foo: inside":           "see com.example.Foo: inside",
	} {
		e := client.ParseErrorForTest(400, []byte(`{"statusCode":400,"message":`+strconv.Quote(in)+`}`))
		if got := strings.Join(e.Messages, ";"); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestTLSHintTellsTheCasesApart(t *testing.T) {
	wrap := func(e error) error { return &tls.CertificateVerificationError{Err: e} }
	cases := []struct {
		name    string
		err     error
		want    string
		advises bool
	}{
		{"unknown authority", wrap(x509.UnknownAuthorityError{}), "is not trusted; add the proxy's CA with --ca-file FILE", true},
		{"expired", wrap(x509.CertificateInvalidError{Reason: x509.Expired}), "the server's TLS certificate is expired or not yet valid", false},
		{"hostname", wrap(x509.HostnameError{Host: "x"}), "the TLS certificate does not match the host", false},
		{"other invalid", wrap(x509.CertificateInvalidError{Reason: x509.NotAuthorizedToSign}), "the TLS certificate could not be verified", false},
		{"bare verification error", &tls.CertificateVerificationError{Err: errors.New("x")}, "the TLS certificate could not be verified", false},
	}
	for _, tc := range cases {
		got := client.TLSHintForTest(tc.err).Error()
		if !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q lacks %q", tc.name, got, tc.want)
		}
		if has := strings.Contains(got, "--ca-file") || strings.Contains(got, "--insecure"); has != tc.advises {
			t.Errorf("%s: flag advice = %v, want %v: %q", tc.name, has, tc.advises, got)
		}
	}
	plain := errors.New("boom")
	if client.TLSHintForTest(plain) != plain {
		t.Error("a non-TLS error must pass unchanged")
	}
}
