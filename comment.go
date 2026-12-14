package main

import (
	"flag"
	"fmt"
	"net/url"
	"strings"

	"github.com/paulochang/confluence-cli/internal/convert"
)

const commentPageSize = 25 // the API's default page size for comments

const commentListTrailer = `PAGE is a page id, a page URL on the configured site, or KEY:Title.
Columns: id author created parent body; with --inline: id author created resolved body
JSON fields: id,author,authorId,created,parentId,resolved,body
Bodies are markdown; the table shows each on one line (\n for a break).
Authors are names from one lookup; an id the server does not know stays an id.
Environment: see cfl -h
`

var commentListLeaf = leafDef{
	short: "list the comments of a page",
	help: `usage: cfl comment list PAGE [--inline] [--limit 25] [--json]
List the footer comments of PAGE, oldest first as the API sends them.
`,
	flags: func(fs *flag.FlagSet, o *options) {
		fs.BoolVar(&o.inline, "inline", false, "list inline comments instead of footer comments")
		fs.IntVar(&o.limit, "limit", commentPageSize, "show at most `N` comments, 0 for all")
		fs.BoolVar(&o.json, "json", false, "print one compact JSON line")
	},
	minArgs: 1,
	maxArgs: 1,
	run:     runCommentList,
}

// commentDoc is one comment as v2 returns it. There is no top-level author or
// created: both live in version.
type commentDoc struct {
	ID               string `json:"id"`
	ParentCommentID  string `json:"parentCommentId"` // footer replies
	ResolutionStatus string `json:"resolutionStatus"`
	Version          struct {
		AuthorID  string `json:"authorId"`
		CreatedAt string `json:"createdAt"`
	} `json:"version"`
	Body struct {
		Storage struct {
			Value string `json:"value"`
		} `json:"storage"`
	} `json:"body"`
}

// commentRec is one comment as --json prints it. Resolved is set for inline
// comments only.
type commentRec struct {
	ID       string `json:"id"`
	Author   string `json:"author"`
	AuthorID string `json:"authorId"`
	Created  string `json:"created"`
	ParentID string `json:"parentId"`
	Resolved *bool  `json:"resolved"`
	Body     string `json:"body"`
}

func runCommentList(c *ctx, o *options, args []string) error {
	const hint = "cfl comment list -h"
	if o.limit < 0 {
		return usageError{"--limit must be 0 or more", hint}
	}
	id, err := onePage(c, hint, args[0])
	if err != nil {
		return err
	}
	sub := "footer-comments"
	if o.inline {
		sub = "inline-comments"
	}
	docs, more, err := listPage[commentDoc](c, id, sub, url.Values{"body-format": {"storage"}}, o.limit, commentPageSize)
	if err != nil {
		return err
	}
	names := authorNames(c, docs)
	recs := make([]commentRec, len(docs))
	for i, d := range docs {
		r := commentRec{ID: d.ID, AuthorID: d.Version.AuthorID, Created: d.Version.CreatedAt, ParentID: d.ParentCommentID}
		r.Author = names[r.AuthorID]
		if r.Author == "" {
			r.Author = r.AuthorID
		}
		if o.inline {
			resolved := d.ResolutionStatus == "resolved"
			r.Resolved = &resolved
		}
		conv, err := convert.StorageToMarkdown(d.Body.Storage.Value)
		if err != nil {
			return fmt.Errorf("comment %s: converting the body: %w", d.ID, err)
		}
		r.Body = strings.TrimRight(hardBreaksToSpaces(conv.Markdown), "\n")
		if n := len(conv.Unrendered); n > 0 {
			fmt.Fprintf(c.err, "warning: comment %s: %d macros not rendered: %s\n", d.ID, n, strings.Join(conv.Unrendered, ", "))
		}
		for _, note := range conv.Notes {
			fmt.Fprintf(c.err, "warning: comment %s: %s\n", d.ID, oneLine(note))
		}
		recs[i] = r
	}
	header := []string{"id", "author", "created", "parent", "body"}
	if o.inline {
		header[3] = "resolved"
	}
	// The body keeps its real newlines: tsvField turns them into \n once.
	return printList(c, o, recs, more, header, func(r commentRec) []string {
		col := r.ParentID
		if o.inline {
			col = fmt.Sprint(*r.Resolved)
		}
		return []string{r.ID, oneLine(r.Author), date(r.Created), col, r.Body}
	})
}

// authorNames maps account ids to display names with ONE users-bulk request
// for the distinct authors. An id the server leaves out is missing from the
// map (the caller falls back to the id). If the request fails, the map is empty
// and one warning is printed.
func authorNames(c *ctx, docs []commentDoc) map[string]string {
	var ids []string
	seen := map[string]bool{}
	for _, d := range docs {
		if a := d.Version.AuthorID; a != "" && !seen[a] {
			seen[a] = true
			ids = append(ids, a)
		}
	}
	names := map[string]string{}
	if len(ids) == 0 {
		return names
	}
	var env struct {
		Results []struct {
			AccountID   string `json:"accountId"`
			DisplayName string `json:"displayName"`
		} `json:"results"`
	}
	cl, err := c.api()
	if err == nil {
		err = cl.Do("POST", "/wiki/api/v2/users-bulk", nil, map[string]any{"accountIds": ids}, &env)
	}
	if err != nil {
		fmt.Fprintf(c.err, "warning: author names not available (%s); showing account ids\n", oneLine(err.Error()))
		return names
	}
	for _, u := range env.Results {
		if u.DisplayName != "" {
			names[u.AccountID] = u.DisplayName
		}
	}
	return names
}

// hardBreaksToSpaces turns a markdown hard break (a backslash at the end of a
// line) into a space, so a comment body reads on one line in the list.
func hardBreaksToSpaces(md string) string {
	return strings.ReplaceAll(md, "\\\n", " ")
}
