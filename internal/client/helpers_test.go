package client_test

import (
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/paulochang/confluence-cli/internal/client"
	"github.com/paulochang/confluence-cli/internal/config"
)

// rec is one request as a fake host saw it.
type rec struct {
	Method, Path, Query string
	Header              http.Header
	Body                []byte
}

// hostLog is a fake host that records every request it gets.
type hostLog struct {
	mu   sync.Mutex
	reqs []rec
}

func (h *hostLog) add(r rec) { h.mu.Lock(); h.reqs = append(h.reqs, r); h.mu.Unlock() }
func (h *hostLog) n() int    { h.mu.Lock(); defer h.mu.Unlock(); return len(h.reqs) }
func (h *hostLog) paths() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var p []string
	for _, r := range h.reqs {
		p = append(p, r.Method+" "+r.Path)
	}
	return p
}

func fakeHost(t *testing.T, h func(r rec, w http.ResponseWriter)) (*httptest.Server, *hostLog) {
	t.Helper()
	log := &hostLog{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r := rec{req.Method, req.URL.Path, req.URL.RawQuery, req.Header.Clone(), b}
		log.add(r)
		h(r, w)
	}))
	t.Cleanup(srv.Close)
	return srv, log
}

func basic(email, token string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(email+":"+token))
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("../../testdata/confluence/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const (
	cloudID   = "11111111-2222-3333-4444-555555555555"
	testEmail = "ann@example.com"
	testToken = "s3cret-token"
)

// newClient builds a client for site with the keychain as the token source.
func newClient(t *testing.T, site string) *client.Client {
	t.Helper()
	return newClientCfg(t, config.Config{URL: site, TokenSource: config.SourceKeychain})
}

func newClientCfg(t *testing.T, cfg config.Config) *client.Client {
	t.Helper()
	if cfg.Email == "" {
		cfg.Email = testEmail
	}
	if cfg.Token == "" {
		cfg.Token = testToken
	}
	c, err := client.New(&cfg, client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// get is a one-line GET of path with no decoding.
func get(c *client.Client, path string) error { return c.Do("GET", path, nil, nil, nil) }

func noSleep(t *testing.T) *[]string {
	t.Helper()
	var got []string
	restore := client.SetSleep(func(d time.Duration) { got = append(got, d.String()) })
	t.Cleanup(restore)
	return &got
}

func contains(s string, subs ...string) bool {
	for _, x := range subs {
		if !strings.Contains(s, x) {
			return false
		}
	}
	return true
}
