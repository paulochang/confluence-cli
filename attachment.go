package main

import (
	"flag"
	"net/url"
	"strconv"
)

const attachmentPageSize = 50 // the API's default page size for attachments

const attachmentListTrailer = `PAGE is a page id, a page URL on the configured site, or KEY:Title.
Columns: id title size mediaType updated (size in bytes)
JSON fields: id,title,size,mediaType,pageId,version,created
Environment: see cfl -h
`

var attachmentListLeaf = leafDef{
	short: "list the attachments of a page",
	help: `usage: cfl attachment list PAGE [--limit 50] [--json]
List the files attached to PAGE.
`,
	flags: func(fs *flag.FlagSet, o *options) {
		fs.IntVar(&o.limit, "limit", attachmentPageSize, "show at most `N` attachments, 0 for all")
		fs.BoolVar(&o.json, "json", false, "print one compact JSON line")
	},
	minArgs: 1,
	maxArgs: 1,
	run:     runAttachmentList,
}

// attachmentDoc is one attachment as v2 returns it.
type attachmentDoc struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	FileSize  int64  `json:"fileSize"`
	MediaType string `json:"mediaType"`
	PageID    string `json:"pageId"`
	CreatedAt string `json:"createdAt"`
	Version   struct {
		Number    int    `json:"number"`
		CreatedAt string `json:"createdAt"`
	} `json:"version"`
}

// attachmentRec is one attachment as --json prints it.
type attachmentRec struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Size      int64  `json:"size"`
	MediaType string `json:"mediaType"`
	PageID    string `json:"pageId"`
	Version   int    `json:"version"`
	Created   string `json:"created"`
	updated   string // the last version's instant, else the creation: plain output only
}

func runAttachmentList(c *ctx, o *options, args []string) error {
	const hint = "cfl attachment list -h"
	if o.limit < 0 {
		return usageError{"--limit must be 0 or more", hint}
	}
	id, err := onePage(c, hint, args[0])
	if err != nil {
		return err
	}
	docs, more, err := listPage[attachmentDoc](c, id, "attachments", url.Values{}, o.limit, attachmentPageSize)
	if err != nil {
		return err
	}
	recs := make([]attachmentRec, len(docs))
	for i, d := range docs {
		recs[i] = attachmentRec{ID: d.ID, Title: oneLine(d.Title), Size: d.FileSize, MediaType: d.MediaType,
			PageID: d.PageID, Version: d.Version.Number, Created: d.CreatedAt, updated: d.Version.CreatedAt}
		if recs[i].updated == "" {
			recs[i].updated = d.CreatedAt
		}
	}
	return printList(c, o, recs, more, []string{"id", "title", "size", "mediaType", "updated"}, func(r attachmentRec) []string {
		return []string{r.ID, r.Title, strconv.FormatInt(r.Size, 10), r.MediaType, date(r.updated)}
	})
}
