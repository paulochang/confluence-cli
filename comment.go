package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/paulochang/confluence-cli/internal/client"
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

// ---- add ----

const commentAddTrailer = `PAGE is a page id, a page URL on the configured site, or KEY:Title. Give
exactly one of --body and --file. markdown (default) is a strict subset like
page create; raw and stripped are storage XHTML, checked well-formed. A trashed
page is refused. A comment leaves the page version unchanged.
JSON fields: id,commentId,title,type,bytes,url,dryRun
Environment: see cfl -h
`

var commentAddLeaf = leafDef{
	short: "add a footer comment to a page",
	help: `usage: cfl comment add PAGE (--body TEXT | --file F|-) [--format markdown|stripped|raw] [--apply] [--json]
Add a footer comment; a dry run unless --apply.
`,
	flags: func(fs *flag.FlagSet, o *options) {
		fs.Var(&o.body, "body", "the comment as `TEXT`")
		fs.StringVar(&o.file, "file", "", "comment from `FILE`, or - for stdin")
		fs.StringVar(&o.format, "format", "markdown", "comment body in `FORMAT`: markdown, stripped or raw")
		writeFlags(fs, o)
	},
	minArgs: 1,
	maxArgs: 1,
	run:     runCommentAdd,
}

func runCommentAdd(c *ctx, o *options, args []string) error {
	const hint = "cfl comment add -h"
	if err := checkWriteMode(o, hint); err != nil {
		return err
	}
	if o.body.set == (o.file != "") {
		return usageError{"give exactly one of --body TEXT and --file F (or - for stdin)", hint}
	}
	if err := checkFormat(o.format, hint); err != nil {
		return err
	}
	ref, err := parsePageRef(args[0], siteOf(c))
	var ru refUsage
	if errors.As(err, &ru) {
		return usageError{ru.Error(), hint}
	}
	if err != nil {
		return err
	}
	var storage string
	if o.file != "" {
		storage, err = readPageBody(o, hint)
	} else {
		if strings.TrimSpace(o.body.s) == "" {
			return usageError{"--body is empty", hint}
		}
		storage, err = storageFromText(o.body.s, o.format, "--body", hint)
	}
	if err != nil {
		return err
	}
	if strings.TrimSpace(storage) == "" {
		return usageError{"the comment is empty", hint}
	}
	cl, err := c.api()
	if err != nil {
		return err
	}
	id, err := newResolver(c).resolve(ref)
	if err != nil {
		return fmt.Errorf("%s: %w", ref.raw, err)
	}
	cur, err := getCurrentPage(cl, id, "nothing was added")
	if err != nil {
		return err
	}
	typ, quoted := cur.pageType(), strconv.Quote(oneLine(cur.Title))
	if !o.apply {
		return printDry(c, o, map[string]any{"id": id, "title": cur.Title, "type": typ, "bytes": len(storage)},
			fmt.Sprintf("would add comment (%d bytes storage) to %s %s %s", len(storage), typ, id, quoted))
	}
	rec := struct {
		PageID string `json:"pageId"`
		Body   struct {
			Representation string `json:"representation"`
			Value          string `json:"value"`
		} `json:"body"`
	}{PageID: id}
	rec.Body.Representation, rec.Body.Value = "storage", storage
	payload, err := encodeNoEscape(rec)
	if err != nil {
		return err
	}
	data, err := cl.Raw("POST", "/wiki/api/v2/footer-comments", payload)
	if err != nil {
		return commentError(err, id)
	}
	var made struct {
		ID    string `json:"id"`
		Links struct {
			Webui string `json:"webui"`
		} `json:"_links"`
	}
	if err := json.Unmarshal(data, &made); err != nil || made.ID == "" {
		return errors.New("confluence: unreadable answer to POST /wiki/api/v2/footer-comments")
	}
	u := client.PageURL(cl.Site(), made.Links.Webui)
	if o.json {
		return writeJSON(c.out, map[string]any{"id": id, "commentId": made.ID, "title": cur.Title, "type": typ, "bytes": len(storage), "url": u})
	}
	fmt.Fprintf(c.out, "added comment %s to %s %s %s %s\n", made.ID, typ, id, quoted, u)
	return nil
}

// getCurrentPage reads a page and refuses one that is not current; what says
// what was not done ("nothing was added").
func getCurrentPage(cl *client.Client, id, what string) (pageDoc, error) {
	cur, err := getPage(cl, id)
	if err != nil {
		return cur, err
	}
	switch cur.Status {
	case "current":
		return cur, nil
	case "trashed":
		return cur, fmt.Errorf("page %s is in the trash: %s", id, what)
	}
	return cur, fmt.Errorf("page %s is %s; only current pages can be changed: %s", id, cur.Status, what)
}

// commentError words the v2 refusals of a comment create in one line.
func commentError(err error, id string) error {
	var ce *client.Error
	if !errors.As(err, &ce) {
		return err
	}
	switch {
	case ce.Status == 404 && strings.Contains(ce.Raw, "Could not find container"):
		return fmt.Errorf("comment refused: page %s does not exist or is in the trash", id)
	case ce.Status == 400 && len(ce.Messages) > 0:
		return errors.New("comment refused: " + oneLine(strings.Join(ce.Messages, "; ")))
	}
	return err
}
