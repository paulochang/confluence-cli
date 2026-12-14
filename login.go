package main

import (
	"flag"
	"fmt"
	"strings"

	"github.com/paulochang/confluence-cli/internal/client"
	"github.com/paulochang/confluence-cli/internal/config"
)

const loginTrailer = `The token is read from stdin only and stored in the macOS keychain; the config file
(default ~/.config/cfl/config.json, or CFL_CONFIG) keeps URL and email. The credentials are verified first; if that fails, nothing is saved.
The token of a previous site stays in the keychain.
Environment: none (CONFLUENCE_* are ignored)
`

var loginLeaf = leafDef{
	short: "save URL and email, and the token in the keychain",
	help: `usage: cfl login --url URL --email EMAIL --token-stdin
Verify and save a login; later commands use it before CONFLUENCE_*.
`,
	flags: func(fs *flag.FlagSet, o *options) {
		fs.Var(&o.siteURL, "url", "site `URL`, like https://example.atlassian.net")
		fs.Var(&o.email, "email", "Atlassian account `EMAIL`")
		fs.BoolVar(&o.tokenIn, "token-stdin", false, "read the API token from stdin (required)")
	},
	maxArgs: 0,
	run:     runLogin,
}

func runLogin(c *ctx, o *options, _ []string) error {
	const hint = "cfl login -h"
	if !o.siteURL.set || !o.email.set || !o.tokenIn {
		return usageError{"login needs --url, --email and --token-stdin (the token is read from stdin only, never from an argument)", hint}
	}
	u, err := config.NormalizeURL("--url", o.siteURL.s)
	if err != nil {
		return usageError{err.Error(), hint}
	}
	email := strings.TrimSpace(o.email.s)
	if email == "" {
		return usageError{"--email is empty", hint}
	}
	token, err := readTokenStdin("--token-stdin", hint)
	if err != nil {
		return err
	}
	if config.Keychain == nil {
		return fmt.Errorf("no keychain on this system: cfl login needs the macOS keychain (use CONFLUENCE_URL, CONFLUENCE_EMAIL and CONFLUENCE_TOKEN instead)")
	}
	// Prove the credentials and find the route before anything is saved.
	cl, err := client.New(&config.Config{URL: u, Email: email, Token: token,
		EmailSource: config.SourceFlag, TokenSource: config.SourceStdin}, clientOptions)
	if err != nil {
		return err
	}
	if _, err := cl.CurrentUser(); err != nil {
		return fmt.Errorf("login failed, nothing saved: %w", err)
	}
	old, _ := config.LoadFile()
	path, err := config.SaveLogin(u, email, token)
	if err != nil {
		return err
	}
	// The keychain is keyed by site only, so another config file may still
	// need the old site's token: it is kept, and the user is told.
	if old != nil && old.URL != "" && !config.SameServer(old.URL, u) {
		o := config.Origin(old.URL)
		fmt.Fprintf(c.err, "note: the keychain still holds a token for %s; remove it with: security delete-generic-password -s cfl -a %s\n", o, o)
	}
	route := "site"
	if cl.Gateway() {
		route = "gateway"
	}
	fmt.Fprintf(c.out, "saved %s (token in the keychain)\nroute: %s\n", path, route)
	return nil
}
