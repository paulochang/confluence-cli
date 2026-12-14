package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/paulochang/confluence-cli/internal/client"
)

const (
	searchPageSize = 25 // the v1 search API's default `limit`
	searchPath     = "/wiki/rest/api/search"
)

const pageFindTrailer = `Columns: id space title updated
JSON fields: id,title,space,updated,type,url
Give WORDS, a filter or --cql. Words match text, best first; with only filters, newest first.
--cql is exclusive with words and filters; ` + "`type = page AND`" + ` is added unless Q has a type clause.
Environment: see cfl -h
`

const pageRecentTrailer = `Columns: id space title updated
JSON fields: id,title,space,updated,type,url
Newest first. --mine means pages the account contributed to.
Environment: see cfl -h
`

var pageFindLeaf = leafDef{
	short: "search pages by text, title, label or CQL",
	help: `usage: cfl page find (WORDS... | --cql Q | [--space KEY] [--title T] [--label L]) [--limit 25] [--json]
Search pages with CQL. WORDS match page text; every value is quoted for you.
`,
	flags: func(fs *flag.FlagSet, o *options) {
		fs.StringVar(&o.cql, "cql", "", "a raw `CQL` query, alone (no words or filters)")
		fs.StringVar(&o.space, "space", "", "only space `KEY`")
		fs.StringVar(&o.title, "title", "", "title contains `TEXT` (a contains match, not exact)")
		fs.StringVar(&o.label, "label", "", "only pages labelled `LABEL`")
		fs.IntVar(&o.limit, "limit", searchPageSize, "show at most `N` pages, 0 for all")
		fs.BoolVar(&o.json, "json", false, "print one compact JSON line")
	},
	maxArgs: -1,
	run:     runPageFind,
}

var pageRecentLeaf = leafDef{
	short: "list recently modified pages",
	help: `usage: cfl page recent [--space KEY] [--mine] [--limit 25] [--json]
List pages by last modification, newest first.
`,
	flags: func(fs *flag.FlagSet, o *options) {
		fs.StringVar(&o.space, "space", "", "only space `KEY`")
		fs.BoolVar(&o.mine, "mine", false, "only pages you contributed to")
		fs.IntVar(&o.limit, "limit", searchPageSize, "show at most `N` pages, 0 for all")
		fs.BoolVar(&o.json, "json", false, "print one compact JSON line")
	},
	maxArgs: 0,
	run:     runPageRecent,
}

// cqlQuote quotes one CQL string value: backslash and double quote escaped.
func cqlQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// buildFindCQL is the CQL of `page find` without --cql. Words become one
// text match; with filters only the order is newest first.
func buildFindCQL(words []string, space, title, label string) string {
	parts := []string{"type = page"}
	if len(words) > 0 {
		parts = append(parts, "text ~ "+cqlQuote(strings.Join(words, " ")))
	}
	if space != "" {
		parts = append(parts, "space = "+cqlQuote(space))
	}
	if title != "" {
		parts = append(parts, "title ~ "+cqlQuote(title))
	}
	if label != "" {
		parts = append(parts, "label = "+cqlQuote(label))
	}
	q := strings.Join(parts, " AND ")
	if len(words) == 0 {
		q += " ORDER BY lastmodified DESC"
	}
	return q
}

// buildRecentCQL is the CQL of `page recent`.
func buildRecentCQL(space string, mine bool) string {
	q := "type = page"
	if space != "" {
		q += " AND space = " + cqlQuote(space)
	}
	if mine {
		q += " AND contributor = currentUser()"
	}
	return q + " ORDER BY lastmodified DESC"
}

var (
	cqlQuoted   = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'`)
	cqlTypeWord = regexp.MustCompile(`(?i)\btype\b`)
	cqlOrderBy  = regexp.MustCompile(`(?i)^\s*order\s+by\b`)
)

// rawCQL is --cql Q with `type = page` added when Q has no type clause. A word
// `type` inside a quoted value is not a clause.
func rawCQL(q string) string {
	if cqlTypeWord.MatchString(cqlQuoted.ReplaceAllString(q, `""`)) {
		return q
	}
	if cqlOrderBy.MatchString(q) {
		return "type = page " + strings.TrimLeft(q, " \t\r\n")
	}
	return "type = page AND " + q
}

func runPageFind(c *ctx, o *options, args []string) error {
	const hint = "cfl page find -h"
	if o.limit < 0 {
		return usageError{"--limit must be 0 or more", hint}
	}
	var words []string
	for _, a := range args {
		if w := strings.TrimSpace(a); w != "" {
			words = append(words, w)
		}
	}
	filters := o.space != "" || o.title != "" || o.label != ""
	var cql string
	switch {
	case o.cql != "":
		if len(words) > 0 || filters {
			return usageError{"--cql can't be combined with words or --space, --title, --label", hint}
		}
		cql = rawCQL(o.cql)
	case len(words) == 0 && !filters:
		return usageError{"give words, a filter (--space, --title, --label) or --cql", hint}
	default:
		cql = buildFindCQL(words, o.space, o.title, o.label)
	}
	return runSearch(c, o, cql)
}

func runPageRecent(c *ctx, o *options, _ []string) error {
	if o.limit < 0 {
		return usageError{"--limit must be 0 or more", "cfl page recent -h"}
	}
	return runSearch(c, o, buildRecentCQL(o.space, o.mine))
}

// searchHit is one v1 search result, as far as the list needs it.
type searchHit struct {
	Content struct {
		ID    string `json:"id"`
		Type  string `json:"type"`
		Title string `json:"title"`
		Links struct {
			Webui string `json:"webui"`
		} `json:"_links"`
	} `json:"content"`
	Title     string `json:"title"` // may carry highlight markers: only a fallback
	Container struct {
		DisplayURL string `json:"displayUrl"`
	} `json:"resultGlobalContainer"`
	LastModified string `json:"lastModified"`
}

// hitOut is one hit as --json prints it.
type hitOut struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Space   string `json:"space"`
	Updated string `json:"updated"`
	Type    string `json:"type"`
	URL     string `json:"url"`
}

// spaceOfDisplayURL is the KEY of a result container's displayUrl
// (/spaces/KEY), "" for any other shape.
func spaceOfDisplayURL(u string) string {
	rest, ok := strings.CutPrefix(u, "/spaces/")
	if !ok {
		return ""
	}
	key, _, _ := strings.Cut(rest, "/")
	return key
}

func runSearch(c *ctx, o *options, cql string) error {
	cl, err := c.api()
	if err != nil {
		return err
	}
	pg, err := cl.List(searchPath, url.Values{"cql": {cql}}, o.limit, searchPageSize)
	if err != nil {
		return err
	}
	recs := make([]hitOut, 0, len(pg.Results))
	for _, raw := range pg.Results {
		var h searchHit
		if err := json.Unmarshal(raw, &h); err != nil {
			return fmt.Errorf("confluence: unreadable search result in the response: %w", err)
		}
		title := h.Content.Title
		if title == "" {
			title = h.Title
		}
		recs = append(recs, hitOut{ID: h.Content.ID, Title: oneLine(title), Space: spaceOfDisplayURL(h.Container.DisplayURL),
			Updated: h.LastModified, Type: h.Content.Type, URL: client.PageURL(cl.Site(), h.Content.Links.Webui)})
	}
	switch {
	case o.json:
		if err := writeJSON(c.out, recs); err != nil {
			return err
		}
	case len(recs) > 0:
		rows := make([][]string, len(recs))
		for i, r := range recs {
			rows[i] = []string{r.ID, r.Space, r.Title, date(r.Updated)}
		}
		writeTSV(c.out, []string{"id", "space", "title", "updated"}, rows)
	}
	listStatusTotal(c.err, len(recs), pg.More, pg.Total, o.limit, client.MaxRequests)
	return nil
}
