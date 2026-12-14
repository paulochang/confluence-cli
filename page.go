package main

import (
	"errors"
	"flag"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/paulochang/confluence-cli/internal/client"
	"github.com/paulochang/confluence-cli/internal/convert"
)

const defaultMaxBytes = 32768

const pageViewTrailer = `PAGE is a page id, a page URL on the configured site, or KEY:Title.
Several pages are separated by a line that is exactly ---. With --json, one
page is an object and several are one array.
JSON fields: id,title,type,space,version,updated,url,body,truncated
markdown = compact read (lossy); stripped = storage without editor ids the
server does not need, exact for edits; raw = storage unchanged.
Environment: see cfl -h
`

var pageViewLeaf = leafDef{
	short: "print pages as text",
	help: `usage: cfl page view PAGE... [--format markdown|stripped|raw] [--max-bytes 32768] [--body-only] [--json]
Print each page as header lines (id, title, type, space, version, updated, url),
a blank line and the body.
`,
	flags: func(fs *flag.FlagSet, o *options) {
		fs.StringVar(&o.format, "format", "markdown", "body as `FORMAT` markdown, stripped or raw")
		fs.Var(&o.maxBytes, "max-bytes", "cut each body after `N` bytes (markdown 32768, else 0 = no cut)")
		fs.BoolVar(&o.bodyOnly, "body-only", false, "print only the body of one PAGE, never cut")
		fs.BoolVar(&o.json, "json", false, "print one compact JSON line per page")
	},
	minArgs: 1,
	maxArgs: -1,
	run:     runPageView,
}

// pageDoc is a page as GET /pages/{id}?body-format=storage returns it.
type pageDoc struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Status  string `json:"status"`
	SpaceID string `json:"spaceId"`
	Subtype string `json:"subtype"` // absent on a normal page, "live" on a live doc
	// ParentID is a page or a folder (ParentType says which); empty for a top-level page.
	ParentID   string `json:"parentId"`
	ParentType string `json:"parentType"`
	Version    struct {
		Number    int    `json:"number"`
		CreatedAt string `json:"createdAt"`
	} `json:"version"`
	Body struct {
		Storage struct {
			Value string `json:"value"`
		} `json:"storage"`
	} `json:"body"`
	Links struct {
		Webui string `json:"webui"`
	} `json:"_links"`
}

// pageType is "live" for a live doc, else "page".
func (p pageDoc) pageType() string {
	if p.Subtype == "live" {
		return "live"
	}
	return "page"
}

// pageOut is one page as --json prints it.
type pageOut struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Type    string `json:"type"`
	Space   string `json:"space"`
	Version int    `json:"version"`
	Updated string `json:"updated"`
	URL     string `json:"url"`
	Body    string `json:"body"`
	// Truncated is set only when --max-bytes cut the body.
	Truncated bool `json:"truncated,omitempty"`
}

func runPageView(c *ctx, o *options, args []string) error {
	if err := checkFormat(o.format, "cfl page view -h"); err != nil {
		return err
	}
	if o.bodyOnly {
		switch {
		case len(args) != 1:
			return usageError{"--body-only needs exactly one PAGE", "cfl page view -h"}
		case o.json:
			return usageError{"--body-only and --json contradict each other", "cfl page view -h"}
		case o.maxBytes.set:
			return usageError{"--body-only never cuts: drop --max-bytes", "cfl page view -h"}
		}
	}
	if o.maxBytes.set && o.maxBytes.n < 0 {
		return usageError{"--max-bytes must be 0 or more", "cfl page view -h"}
	}
	// A cut raw body sent back by an update would lose the end of the page,
	// so raw is not cut unless --max-bytes asks for it.
	limit := o.maxBytes.n
	if !o.maxBytes.set {
		limit = 0
		if o.format == "markdown" && !o.bodyOnly {
			limit = defaultMaxBytes
		}
	}
	// Parse every PAGE first: a bad one is a usage error before any request.
	site := func() (string, error) {
		cl, err := c.api()
		if err != nil {
			return "", err
		}
		return cl.Site(), nil
	}
	refs := make([]pageRef, len(args))
	for i, a := range args {
		ref, err := parsePageRef(a, site)
		var ru refUsage
		if errors.As(err, &ru) {
			return usageError{ru.Error(), "cfl page view -h"}
		}
		if err != nil {
			return err
		}
		refs[i] = ref
	}
	cl, err := c.api()
	if err != nil {
		return err
	}
	res := newResolver(c)
	failed, cut, printed := false, false, false
	var recs []pageOut
	for _, ref := range refs {
		rec, wasCut, err := viewOne(c, cl, res, o, limit, ref, &printed)
		if rec != nil {
			recs = append(recs, *rec)
		}
		cut = cut || wasCut
		if err != nil {
			failed = true
			fmt.Fprintln(c.err, "error: "+err.Error())
		}
	}
	if o.json && len(refs) > 1 { // as jira: an object for one PAGE, one array for several
		if err := writeJSON(c.out, append([]pageOut{}, recs...)); err != nil {
			return err
		}
	} else if o.json && len(recs) == 1 {
		if err := writeJSON(c.out, recs[0]); err != nil {
			return err
		}
	}
	if cut {
		fmt.Fprintln(c.err, "more: --max-bytes 0")
	}
	if failed {
		return errReported
	}
	return nil
}

// viewOne resolves, fetches and prints one page. It reports whether the body
// was cut. Nothing is printed to stdout when it fails (with --json nothing is
// printed here at all: the caller prints the object or array). printed says that a
// record is already on stdout, so the next one starts with a --- line.
func viewOne(c *ctx, cl *client.Client, res *resolver, o *options, limit int, ref pageRef, printed *bool) (rec *pageOut, cut bool, err error) {
	id, err := res.resolve(ref)
	if err != nil {
		return nil, false, fmt.Errorf("%s: %w", ref.raw, err)
	}
	var p pageDoc
	err = cl.Do("GET", "/wiki/api/v2/pages/"+url.PathEscape(id), url.Values{"body-format": {"storage"}}, nil, &p)
	if isNotFound(err) {
		return nil, false, fmt.Errorf("page %s not found or not visible to this account", id)
	}
	if err != nil {
		return nil, false, fmt.Errorf("page %s: %w", id, err)
	}
	body := p.Body.Storage.Value
	if o.format == "stripped" {
		body = convert.Strip(body)
	}
	if o.format == "markdown" {
		r, err := convert.StorageToMarkdown(body)
		if err != nil {
			return nil, false, fmt.Errorf("page %s: converting the body: %w", id, err)
		}
		body = r.Markdown
		if n := len(r.Unrendered); n > 0 {
			fmt.Fprintf(c.err, "warning: page %s: %d macros not rendered: %s\n", id, n, strings.Join(r.Unrendered, ", "))
		}
		for _, note := range r.Notes {
			fmt.Fprintf(c.err, "warning: page %s: %s\n", id, oneLine(note))
		}
	}
	body, n, cut := cutBody(body, limit)
	if cut {
		if o.format != "markdown" {
			fmt.Fprintf(c.err, "warning: page %s: body cut at %d bytes; do not use it for page update\n", id, n)
		} else {
			fmt.Fprintf(c.err, "warning: page %s: body cut at %d bytes\n", id, n)
		}
	}
	space, err := res.spaceKey(p.SpaceID)
	if err != nil {
		fmt.Fprintf(c.err, "warning: page %s: space key not available (%v); showing the space id\n", id, err)
		space = p.SpaceID
	}
	out := pageOut{ID: p.ID, Title: oneLine(p.Title), Type: p.pageType(), Space: space, Version: p.Version.Number,
		Updated: p.Version.CreatedAt, URL: client.PageURL(cl.Site(), p.Links.Webui), Body: body, Truncated: cut}
	if o.json {
		return &out, cut, nil // printed by the caller: an object or an array
	}
	if o.bodyOnly {
		fmt.Fprint(c.out, body) // raw: byte for byte, no newline added
		if o.format == "markdown" && body != "" && !strings.HasSuffix(body, "\n") {
			fmt.Fprintln(c.out)
		}
		return &out, cut, nil
	}
	if *printed {
		fmt.Fprintln(c.out, "---") // a record separator; markdown renders a rule as ***
	}
	*printed = true
	fmt.Fprintf(c.out, "id: %s\ntitle: %s\ntype: %s\nspace: %s\nversion: %d\nupdated: %s\nurl: %s\n\n",
		out.ID, out.Title, out.Type, out.Space, out.Version, date(out.Updated), out.URL)
	if body != "" {
		fmt.Fprint(c.out, body)
		if !strings.HasSuffix(body, "\n") {
			fmt.Fprintln(c.out)
		}
	}
	return &out, cut, nil
}

// oneLine folds line breaks and tabs in a header value to spaces.
func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(s)), " ")
}

// cutBody keeps at most max bytes of body (0: all), ending at a line boundary
// when the kept part has one, else at a rune boundary. It returns the kept
// text, its length and whether anything was cut.
func cutBody(body string, max int) (string, int, bool) {
	if max == 0 || len(body) <= max {
		return body, len(body), false
	}
	s := body[:max]
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		s = s[:i+1]
	} else {
		for len(s) > 0 && !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return s, len(s), true
}

// checkFormat accepts markdown and raw. raw is the page's storage format
// (XHTML), unchanged; "storage" was its old name and is refused on purpose.
func checkFormat(format, hint string) error {
	switch format {
	case "markdown", "stripped", "raw":
		return nil
	case "storage":
		return usageError{"--format storage was renamed to raw", hint}
	}
	return usageError{fmt.Sprintf("--format must be markdown, stripped or raw, got %q", format), hint}
}
