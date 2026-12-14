package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/paulochang/confluence-cli/internal/client"
	"github.com/paulochang/confluence-cli/internal/config"
)

const checkTrailer = `Reads GET /wiki/rest/api/user/current; sends no write. Exit 0 ok, 1 refused or unreachable, 2 usage.
route is site, or gateway (scoped tokens, found automatically). Credentials: saved login first, CONFLUENCE_* only without one.
JSON fields: site,route,apiUrl,user,accountId,email,emailSource,tokenSource
Environment: see cfl -h. Config file: ~/.config/cfl/config.json or CFL_CONFIG.
`

var checkLeaf = leafDef{
	short: "verify the credentials and show the route",
	help: `usage: cfl check [--json] [--url URL --email EMAIL --token-stdin]
Verify the credentials; show site, route, user and where email and token came from.
`,
	flags: func(fs *flag.FlagSet, o *options) {
		fs.BoolVar(&o.json, "json", false, "print one compact JSON line")
		fs.Var(&o.siteURL, "url", "test this site `URL` (saved credentials are not sent to another site)")
		fs.Var(&o.email, "email", "test this `EMAIL` instead of the configured one")
		fs.BoolVar(&o.tokenIn, "token-stdin", false, "test the token read from stdin; nothing is saved")
	},
	maxArgs: 0,
	run:     runCheck,
}

// checkRec is the --json record. Its field names are a contract: the skill
// and checkJSONFields in the tests pin them.
type checkRec struct {
	Site        string `json:"site"`
	Route       string `json:"route"`
	APIURL      string `json:"apiUrl"`
	User        string `json:"user"`
	AccountID   string `json:"accountId"`
	Email       string `json:"email"`
	EmailSource string `json:"emailSource"`
	TokenSource string `json:"tokenSource"`
}

func runCheck(c *ctx, o *options, _ []string) error {
	const hint = "cfl check -h"
	var newURL string
	if o.siteURL.set {
		if strings.TrimSpace(o.siteURL.s) == "" {
			return usageError{"--url is empty", hint}
		}
		u, err := config.NormalizeURL("--url", o.siteURL.s)
		if err != nil {
			return usageError{err.Error(), hint}
		}
		newURL = u
	}
	if o.email.set && strings.TrimSpace(o.email.s) == "" {
		return usageError{"--email is empty", hint}
	}
	token := ""
	if o.tokenIn {
		t, err := readTokenStdin("--token-stdin", hint)
		if err != nil {
			return err
		}
		token = t
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if newURL != "" {
		// Saved or environment credentials belong to their own site and are
		// never sent to another one. No resolved site (cfg.URL empty) counts
		// as another one: env credentials without CONFLUENCE_URL go nowhere.
		if !config.SameServer(cfg.URL, newURL) {
			had := cfg.Token != "" || cfg.Email != ""
			cfg.Token, cfg.Email = "", ""
			cfg.TokenSource, cfg.EmailSource = "", ""
			if had && (!o.tokenIn || !o.email.set) {
				return usageError{"--url names another site than the configured one; its credentials are not sent there, so give --email and --token-stdin too", hint}
			}
		}
		cfg.URL, cfg.URLSource = newURL, config.SourceFlag
	}
	if o.email.set {
		cfg.Email, cfg.EmailSource = strings.TrimSpace(o.email.s), config.SourceFlag
	}
	if o.tokenIn {
		cfg.Token, cfg.TokenSource = token, config.SourceStdin
	}
	cl, err := client.New(cfg, clientOptions)
	if err != nil {
		return err
	}
	me, err := cl.CurrentUser()
	if err != nil {
		return err
	}
	route := "site"
	if cl.Gateway() {
		route = "gateway"
	}
	rec := checkRec{Site: cl.Site(), Route: route, APIURL: cl.Base(), User: me.Name(), AccountID: me.AccountID,
		Email: cfg.Email, EmailSource: sourceText(cfg.EmailSource), TokenSource: sourceText(cfg.TokenSource)}
	if o.json {
		return writeJSON(c.out, rec)
	}
	fmt.Fprintf(c.out, "site: %s\n", rec.Site)
	if route == "gateway" {
		fmt.Fprintf(c.out, "route: gateway %s\n", rec.APIURL)
	} else {
		fmt.Fprintln(c.out, "route: site")
	}
	fmt.Fprintf(c.out, "user: %s (%s)\n", rec.User, rec.AccountID)
	var parts []string
	if rec.EmailSource != "" {
		parts = append(parts, "email from "+rec.EmailSource)
	}
	if rec.TokenSource != "" {
		parts = append(parts, "token from "+rec.TokenSource)
	}
	if len(parts) > 0 {
		fmt.Fprintf(c.out, "login: %s\n", strings.Join(parts, ", "))
	}
	return nil
}

// sourceText names a credential source for output (never a value).
func sourceText(s config.Source) string {
	if s == config.SourceFlag {
		return "--email"
	}
	return string(s)
}

// maxTokenInput caps what --token-stdin reads: no token is near this size.
const maxTokenInput = 64 << 10

// readTokenStdin reads a token from all of stdin, trimmed. Empty or oversized
// input is a usage error; the token itself is never shown.
func readTokenStdin(flagName, hint string) (string, error) {
	b, err := io.ReadAll(io.LimitReader(os.Stdin, maxTokenInput+1))
	if err != nil {
		return "", fmt.Errorf("reading the token from stdin: %w", err)
	}
	if len(b) > maxTokenInput {
		return "", usageError{flagName + ": stdin is not a token (over 64 KB)", hint}
	}
	t := strings.TrimSpace(string(b))
	if t == "" {
		return "", usageError{flagName + ": stdin is empty", hint}
	}
	return t, nil
}
