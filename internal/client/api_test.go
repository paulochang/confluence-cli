package client_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/paulochang/confluence-cli/internal/client"
)

func TestRawSendsBodyAsGivenAndReturnsTheBodyAsReceived(t *testing.T) {
	site, log := fakeHost(t, func(r rec, w http.ResponseWriter) { io.WriteString(w, "{ \"a\" : 1 }\n") })
	c := newClient(t, site.URL)
	out, err := c.Raw("POST", "/wiki/api/v2/pages?z=1&a=2", []byte(`{"t":"<x>"}`))
	if err != nil || string(out) != "{ \"a\" : 1 }\n" {
		t.Fatalf("%q %v", out, err)
	}
	r := log.reqs[0]
	if r.Method != "POST" || r.Path != "/wiki/api/v2/pages" || r.Query != "a=2&z=1" || string(r.Body) != `{"t":"<x>"}` || r.Header.Get("Content-Type") != "application/json" {
		t.Errorf("%+v", r)
	}
	if _, err := c.Raw("GET", "/wiki/x", nil); err != nil || log.reqs[1].Header.Get("Content-Type") != "" || len(log.reqs[1].Body) != 0 {
		t.Errorf("GET: %v %+v", err, log.reqs[1])
	}
}

func TestRawRefusesBadPathsWithoutARequest(t *testing.T) {
	site, log := fakeHost(t, func(r rec, w http.ResponseWriter) { io.WriteString(w, `{}`) })
	c := newClient(t, site.URL)
	for _, p := range []string{"", "/wiki", "/rest/x", "https://evil.example/wiki/x", "//evil/wiki/x", "/wiki/%2e%2e/x", "/wiki/%2E./x", "/wiki/a%2fb",
		"/wiki/..%2fx", "/wiki/%252e%252e/x", "/wiki/a%5cb", "/wiki/a\\b", "/wiki/a#b", "/wiki/a\x00b", "/wiki/a%00b", "/wiki/a?x=\n", "/wiki/a?x=%zz", "/wiki/../x", "/wiki/..;/x", "/wiki/a/..;/b", "/wiki/a%3Bb"} {
		if _, err := c.Raw("GET", p, nil); err == nil || !strings.Contains(err.Error(), "bad API path") {
			t.Errorf("%q: err = %v", p, err)
		}
	}
	if _, err := c.Raw("PATCH", "/wiki/x", nil); err == nil {
		t.Error("PATCH accepted")
	}
	if log.n() != 0 {
		t.Errorf("%d requests", log.n())
	}
}

func TestRawGatewayRouteAndWriteReplay(t *testing.T) {
	site, _, siteLog, gwLog := cloudFakes(t, 403, fixture(t, "error-403-cannot-access.json"))
	c := newClient(t, site.URL)
	out, err := c.Raw("PUT", "/wiki/api/v2/pages/1?x=1", []byte(`{"k":1}`))
	if err != nil || string(out) != `{"accountId":"acc-1"}` {
		t.Fatalf("%q %v", out, err)
	}
	r := gwLog.reqs[0]
	if r.Method != "PUT" || r.Path != "/ex/confluence/"+cloudID+"/wiki/api/v2/pages/1" || r.Query != "x=1" || string(r.Body) != `{"k":1}` || siteLog.n() != 2 {
		t.Errorf("gateway %+v site %v", r, siteLog.paths())
	}
}

func TestRawErrorsAndRetryRules(t *testing.T) {
	_ = client.Raw{}
	n := 0
	site, log := fakeHost(t, func(r rec, w http.ResponseWriter) {
		n++
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(503)
		io.WriteString(w, `{"message":"busy"}`)
	})
	c := newClient(t, site.URL)
	if _, err := c.Raw("GET", "/wiki/x", nil); err == nil || !strings.Contains(err.Error(), "HTTP 503") || log.n() != 2 {
		t.Errorf("read: %v requests %d", err, log.n())
	}
	if _, err := c.Raw("DELETE", "/wiki/x", nil); err == nil || log.n() != 3 {
		t.Errorf("write: %v requests %d", err, log.n())
	}
}
