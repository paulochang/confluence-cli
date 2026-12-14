package main

import (
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tlsSite is a site with a self-signed certificate (a stand-in for a
// corporate TLS proxy) that answers `cfl check`. It returns the URL and the
// certificate as a PEM file.
func tlsSite(t *testing.T) (url, caFile string) {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"accountId":"a1","displayName":"Ann"}`)
	}))
	t.Cleanup(srv.Close)
	caFile = filepath.Join(t.TempDir(), "ca.pem")
	crt := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(caFile, crt, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CFL_CONFIG", filepath.Join(t.TempDir(), "none.json"))
	t.Setenv("CONFLUENCE_URL", srv.URL)
	t.Setenv("CONFLUENCE_EMAIL", "ann@example.com")
	t.Setenv("CONFLUENCE_TOKEN", "tok")
	useKeychain(t, memKeychain{})
	return srv.URL, caFile
}

func TestSelfSignedSiteFailsWithAClearError(t *testing.T) {
	tlsSite(t)
	r := runPlain("check")
	if r.Code != 1 || r.Stdout != "" {
		t.Fatalf("exit %d stdout %q stderr %q; want exit 1", r.Code, r.Stdout, r.Stderr)
	}
	for _, want := range []string{"certificate", "--ca-file FILE", "--insecure"} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("stderr %q does not mention %q", r.Stderr, want)
		}
	}
}

func TestCAFileTrustsASelfSignedSite(t *testing.T) {
	_, ca := tlsSite(t)
	for _, args := range [][]string{{"check", "--ca-file", ca}, {"space", "list", "--ca-file", ca}} {
		r := runPlain(args...)
		if strings.Contains(r.Stderr, "certificate") {
			t.Errorf("%v: --ca-file did not make the certificate trusted: %q", args, r.Stderr)
		}
	}
	r := runPlain("check", "--ca-file", ca)
	if r.Code != 0 || !strings.Contains(r.Stdout, "user: Ann") || r.Stderr != "" {
		t.Errorf("exit %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
}

func TestInsecureSkipsVerificationAndWarns(t *testing.T) {
	tlsSite(t)
	r := runPlain("check", "--insecure")
	if r.Code != 0 || !strings.Contains(r.Stdout, "user: Ann") {
		t.Fatalf("exit %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	if !strings.HasPrefix(r.Stderr, "warning: --insecure:") || strings.Count(r.Stderr, "warning:") != 1 {
		t.Errorf("stderr %q; want one --insecure warning", r.Stderr)
	}
}

func TestCAFileProblemsAreUsageClear(t *testing.T) {
	tlsSite(t)
	r := runPlain("check", "--ca-file", filepath.Join(t.TempDir(), "missing.pem"))
	if r.Code != 1 || !strings.Contains(r.Stderr, "--ca-file:") {
		t.Errorf("missing file: exit %d stderr %q", r.Code, r.Stderr)
	}
	junk := filepath.Join(t.TempDir(), "junk.pem")
	os.WriteFile(junk, []byte("not a certificate"), 0o600)
	r = runPlain("check", "--ca-file", junk)
	if r.Code != 1 || !strings.Contains(r.Stderr, "no certificates found") {
		t.Errorf("junk file: exit %d stderr %q", r.Code, r.Stderr)
	}
}

func TestOfflineCommandsRefuseTLSFlags(t *testing.T) {
	for _, args := range [][]string{{"version", "--insecure"}, {"api", "search", "page", "--ca-file", "x"}, {"api", "describe", "GET", "/x", "--insecure"}} {
		if r := runPlain(args...); r.Code != 2 || !strings.Contains(r.Stderr, "unknown flag") {
			t.Errorf("%v: exit %d stderr %q; want a usage error", args, r.Code, r.Stderr)
		}
	}
}

func TestHelpPathAndUnknownSubcommand(t *testing.T) {
	for _, path := range []string{"page view", "page", "check", "api post"} {
		want := runPlain(append(strings.Fields(path), "-h")...)
		got := runPlain(append([]string{"help"}, strings.Fields(path)...)...)
		if want.Code != 0 || got != want {
			t.Errorf("help %s: %+v, want %+v", path, got, want)
		}
	}
	for _, args := range [][]string{{"help", "page", "bogus"}, {"help", "bogus"}, {"page", "bogus", "-h"}, {"bogus", "-h"}} {
		r := runPlain(args...)
		if r.Code != 2 || r.Stdout != "" || strings.Count(r.Stderr, "error:") != 1 || !strings.Contains(r.Stderr, "valid: ") {
			t.Errorf("%v: exit %d stdout %q stderr %q; want one error line listing the valid names, exit 2", args, r.Code, r.Stdout, r.Stderr)
		}
	}
}

func TestInsecureWarningOnlyOnceAClientIsBuilt(t *testing.T) {
	t.Setenv("CFL_CONFIG", filepath.Join(t.TempDir(), "none.json"))
	for _, k := range []string{"CONFLUENCE_URL", "CONFLUENCE_EMAIL", "CONFLUENCE_TOKEN"} {
		t.Setenv(k, "")
	}
	r := runPlain("check", "--insecure")
	if r.Code != 1 || strings.Contains(r.Stderr, "warning:") || !strings.Contains(r.Stderr, "no Confluence URL configured") {
		t.Errorf("exit %d stderr %q; want the config error and no warning", r.Code, r.Stderr)
	}
}

func TestEmptyCAFileIsAUsageError(t *testing.T) {
	tlsSite(t)
	for _, args := range [][]string{{"check", "--ca-file", ""}, {"check", "--ca-file="}, {"space", "list", "--ca-file="}} {
		r := runPlain(args...)
		if r.Code != 2 || r.Stdout != "" || !strings.Contains(r.Stderr, "--ca-file needs a file") {
			t.Errorf("%v: exit %d stdout %q stderr %q; want a usage error", args, r.Code, r.Stdout, r.Stderr)
		}
	}
}
