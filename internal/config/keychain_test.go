package config

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// fakeSecurity writes a stand-in for /usr/bin/security that records its argv
// and stdin, and answers find-generic-password with findOut/findExit.
func fakeSecurity(t *testing.T, findOut string, findExit int) (Security, string) {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "security")
	os.WriteFile(script, []byte(`#!/bin/sh
echo "$*" >> "`+dir+`/argv"
if [ "$1" = "-i" ]; then cat >> "`+dir+`/stdin"; exit 0; fi
if [ "$1" = "find-generic-password" ]; then printf '%s\n' '`+findOut+`'; exit `+strconv.Itoa(findExit)+`; fi
exit 0
`), 0o700)
	return Security{Path: script}, dir
}

func TestSecuritySetPassesTokenOnStdin(t *testing.T) {
	s, dir := fakeSecurity(t, `SE"KR\IT`, 0)
	if err := s.Set("https://x.atlassian.net", `SE"KR\IT`); err != nil {
		t.Fatal(err)
	}
	argv, _ := os.ReadFile(filepath.Join(dir, "argv"))
	stdin, _ := os.ReadFile(filepath.Join(dir, "stdin"))
	if strings.Contains(string(argv), "KR") {
		t.Errorf("token in argv: %q", argv)
	}
	if want := `add-generic-password -U -s cfl -a "https://x.atlassian.net" -l "cfl token" -w "SE\"KR\\IT"` + "\n"; string(stdin) != want {
		t.Errorf("stdin = %q, want %q", stdin, want)
	}
}

func TestSecuritySetDetectsSilentFailure(t *testing.T) {
	s, _ := fakeSecurity(t, "", 44) // -i "succeeded", but nothing was stored
	if err := s.Set("https://x.atlassian.net", "pat"); err == nil {
		t.Fatal("want an error")
	}
	if err := s.Set("https://x.atlassian.net", "a\nb"); err == nil {
		t.Fatal("line break: want an error")
	}
}

func TestSecurityGetNotFound(t *testing.T) {
	s, _ := fakeSecurity(t, "", 44)
	if _, err := s.Get("https://x.atlassian.net"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
	s, _ = fakeSecurity(t, "pat", 0)
	if got, err := s.Get("https://x.atlassian.net"); err != nil || got != "pat" {
		t.Errorf("got %q, %v", got, err)
	}
	s, _ = fakeSecurity(t, "", 1)
	if _, err := s.Get("https://x.atlassian.net"); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("other failure: %v", err)
	}
}

func TestOrigin(t *testing.T) {
	if got := Origin("https://X.atlassian.net:443/wiki"); got != "https://x.atlassian.net" {
		t.Errorf("Origin = %q", got)
	}
}
