package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/url"

	"github.com/paulochang/confluence-cli/internal/client"
)

const spacePageSize = 25 // the API's default page size for /spaces

const spaceListTrailer = `Columns: key id name type homepage
JSON fields: id,key,name,type,status,homepageId
Sorted by key. Environment: see cfl -h
`

// spaceRec is one space as v2 returns it (ids are strings), and as --json
// prints it.
type spaceRec struct {
	ID         string `json:"id"`
	Key        string `json:"key"`
	Name       string `json:"name"`
	Type       string `json:"type"`
	Status     string `json:"status"`
	HomepageID string `json:"homepageId"`
}

var spaceListLeaf = leafDef{
	short: "list spaces",
	help: `usage: cfl space list [--type global|personal] [--limit 25] [--json]
List the spaces the account can see, sorted by key.
`,
	flags: func(fs *flag.FlagSet, o *options) {
		fs.StringVar(&o.typ, "type", "", "only `TYPE` global or personal")
		fs.IntVar(&o.limit, "limit", spacePageSize, "show at most `N` spaces, 0 for all")
		fs.BoolVar(&o.json, "json", false, "print one compact JSON line")
	},
	maxArgs: 0,
	run:     runSpaceList,
}

func runSpaceList(c *ctx, o *options, _ []string) error {
	if o.typ != "" && o.typ != "global" && o.typ != "personal" {
		return usageError{fmt.Sprintf("--type must be global or personal, got %q", o.typ), "cfl space list -h"}
	}
	if o.limit < 0 {
		return usageError{"--limit must be 0 or more", "cfl space list -h"}
	}
	cl, err := c.api()
	if err != nil {
		return err
	}
	q := url.Values{"sort": {"key"}}
	if o.typ != "" {
		q.Set("type", o.typ)
	}
	pg, err := cl.List("/wiki/api/v2/spaces", q, o.limit, spacePageSize)
	if err != nil {
		return err
	}
	recs := make([]spaceRec, 0, len(pg.Results))
	for _, raw := range pg.Results {
		var r spaceRec
		if err := json.Unmarshal(raw, &r); err != nil {
			return fmt.Errorf("confluence: unreadable space in the response: %w", err)
		}
		recs = append(recs, r)
	}
	switch {
	case o.json:
		if err := writeJSON(c.out, recs); err != nil {
			return err
		}
	case len(recs) > 0:
		rows := make([][]string, len(recs))
		for i, r := range recs {
			rows[i] = []string{r.Key, r.ID, r.Name, r.Type, r.HomepageID}
		}
		writeTSV(c.out, []string{"key", "id", "name", "type", "homepage"}, rows)
	}
	listStatus(c.err, len(recs), pg.More, o.limit, client.MaxRequests)
	return nil
}
