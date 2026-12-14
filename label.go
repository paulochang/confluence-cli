package main

import (
	"flag"
	"net/url"
)

const labelPageSize = 25 // the API's default page size for labels

const labelListTrailer = `PAGE is a page id, a page URL on the configured site, or KEY:Title.
Columns: name prefix id
JSON fields: id,name,prefix
Environment: see cfl -h
`

var labelListLeaf = leafDef{
	short: "list the labels of a page",
	help: `usage: cfl label list PAGE [--limit 25] [--json]
List the labels on PAGE.
`,
	flags: func(fs *flag.FlagSet, o *options) {
		fs.IntVar(&o.limit, "limit", labelPageSize, "show at most `N` labels, 0 for all")
		fs.BoolVar(&o.json, "json", false, "print one compact JSON line")
	},
	minArgs: 1,
	maxArgs: 1,
	run:     runLabelList,
}

// labelRec is one label as v2 returns it, and as --json prints it.
type labelRec struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Prefix string `json:"prefix"`
}

func runLabelList(c *ctx, o *options, args []string) error {
	const hint = "cfl label list -h"
	if o.limit < 0 {
		return usageError{"--limit must be 0 or more", hint}
	}
	id, err := onePage(c, hint, args[0])
	if err != nil {
		return err
	}
	recs, more, err := listPage[labelRec](c, id, "labels", url.Values{}, o.limit, labelPageSize)
	if err != nil {
		return err
	}
	return printList(c, o, recs, more, []string{"name", "prefix", "id"}, func(r labelRec) []string {
		return []string{r.Name, r.Prefix, r.ID}
	})
}
