package main

import (
	"flag"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/paulochang/confluence-cli/internal/client"
)

const (
	treePageSize = 25 // the API's default page size for direct-children and descendants
	maxDepth     = 10
)

const pageChildrenTrailer = `PAGE is a page id, a page URL on the configured site, or KEY:Title.
Columns: id type title depth parent
JSON fields: id,title,type,status,depth,parentId,position
Direct children come in page-tree order; deeper levels in the API's order.
type is page unless the child is another kind (folder, whiteboard, database).
Environment: see cfl -h
`

const pageAncestorsTrailer = `PAGE is a page id, a page URL on the configured site, or KEY:Title.
Columns: id type title
JSON fields: id,type,title
Root first, the direct parent last. The API pages nothing here: no --limit.
Titles take one extra request; if it fails they are empty, with a warning.
Environment: see cfl -h
`

var pageChildrenLeaf = leafDef{
	short: "list the children of a page",
	help: `usage: cfl page children PAGE [--depth 1] [--limit 25] [--json]
List the child pages of PAGE; --depth 2..10 includes deeper levels.
`,
	flags: func(fs *flag.FlagSet, o *options) {
		fs.IntVar(&o.depth, "depth", 1, "levels below PAGE, `N` from 1 to 10")
		fs.IntVar(&o.limit, "limit", treePageSize, "show at most `N` pages, 0 for all")
		fs.BoolVar(&o.json, "json", false, "print one compact JSON line")
	},
	minArgs: 1,
	maxArgs: 1,
	run:     runPageChildren,
}

var pageAncestorsLeaf = leafDef{
	short: "list the ancestors of a page",
	help: `usage: cfl page ancestors PAGE [--json]
List the pages above PAGE, from the space root down to its parent.
`,
	flags: func(fs *flag.FlagSet, o *options) {
		fs.BoolVar(&o.json, "json", false, "print one compact JSON line")
	},
	minArgs: 1,
	maxArgs: 1,
	run:     runPageAncestors,
}

// childRec is one child as v2 returns it, and as --json prints it. The
// direct-children endpoint sends no parentId or depth: they are filled in.
type childRec struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Type     string `json:"type"`
	Status   string `json:"status"`
	Depth    int    `json:"depth"`
	ParentID string `json:"parentId"`
	Position int    `json:"position"`
}

func runPageChildren(c *ctx, o *options, args []string) error {
	const hint = "cfl page children -h"
	if o.depth < 1 || o.depth > maxDepth {
		return usageError{fmt.Sprintf("--depth must be from 1 to %d, got %d", maxDepth, o.depth), hint}
	}
	if o.limit < 0 {
		return usageError{"--limit must be 0 or more", hint}
	}
	id, err := onePage(c, hint, args[0])
	if err != nil {
		return err
	}
	sub, q := "direct-children", url.Values{}
	if o.depth > 1 {
		sub, q = "descendants", url.Values{"depth": {strconv.Itoa(o.depth)}}
	}
	// childPosition is the wire name; the rest of the shape is childRec's.
	type wire struct {
		ID       string `json:"id"`
		Title    string `json:"title"`
		Type     string `json:"type"`
		Status   string `json:"status"`
		Depth    int    `json:"depth"`
		ParentID string `json:"parentId"`
		Position int    `json:"childPosition"`
	}
	ws, more, err := listPage[wire](c, id, sub, q, o.limit, treePageSize)
	if err != nil {
		return err
	}
	recs := make([]childRec, len(ws))
	for i, w := range ws {
		r := childRec(w)
		r.Title = oneLine(r.Title)
		if o.depth == 1 {
			r.Depth, r.ParentID = 1, id
		}
		recs[i] = r
	}
	return printList(c, o, recs, more, []string{"id", "type", "title", "depth", "parent"}, func(r childRec) []string {
		return []string{r.ID, r.Type, r.Title, strconv.Itoa(r.Depth), r.ParentID}
	})
}

// ancestorRec is one ancestor as --json prints it.
type ancestorRec struct {
	ID    string `json:"id"`
	Type  string `json:"type"`
	Title string `json:"title"`
}

func runPageAncestors(c *ctx, o *options, args []string) error {
	const hint = "cfl page ancestors -h"
	id, err := onePage(c, hint, args[0])
	if err != nil {
		return err
	}
	cl, err := c.api()
	if err != nil {
		return err
	}
	var env struct {
		Results []ancestorRec `json:"results"`
	}
	if err := cl.Do("GET", pageSub(id, "ancestors"), nil, nil, &env); err != nil {
		return notFoundPage(id, err)
	}
	recs := env.Results
	if len(recs) > 0 {
		titles, err := ancestorTitles(cl, recs)
		if err != nil {
			fmt.Fprintf(c.err, "warning: ancestor titles not available (%s)\n", oneLine(err.Error()))
		}
		for i := range recs {
			recs[i].Title = oneLine(titles[recs[i].ID])
		}
	}
	return printList(c, o, recs, false, []string{"id", "type", "title"}, func(r ancestorRec) []string {
		return []string{r.ID, r.Type, r.Title}
	})
}

// ancestorTitles fetches the titles of all ancestors in one request:
// GET /pages?id=<ids>&limit=<n>.
func ancestorTitles(cl *client.Client, recs []ancestorRec) (map[string]string, error) {
	ids := make([]string, len(recs))
	for i, r := range recs {
		ids[i] = r.ID
	}
	q := url.Values{"id": {strings.Join(ids, ",")}, "limit": {strconv.Itoa(min(len(ids), client.MaxPageSize))}}
	var env struct {
		Results []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"results"`
	}
	if err := cl.Do("GET", "/wiki/api/v2/pages", q, nil, &env); err != nil {
		return nil, err
	}
	titles := make(map[string]string, len(env.Results))
	for _, p := range env.Results {
		titles[p.ID] = p.Title
	}
	return titles, nil
}
