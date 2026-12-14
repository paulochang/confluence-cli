package main

import (
	"errors"
	"flag"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/paulochang/confluence-cli/internal/client"
)

const pageMoveJSON = `JSON fields: id,title,type,version,url,placement,target,parentId,dryRun,nothingToDo,reason
Environment: see cfl -h
`

const pageMoveTrailer = `--parent is a page or folder (id, URL on this site, KEY:Title); --before and
--after take a page and put PAGE next to it, under the target's parent. A move
within one space only. A page already under --parent is "nothing to do" (the
server would move it to the end). A move leaves no new version.
` + pageMoveJSON

const pageDeleteJSON = `JSON fields: id,title,type,version,url,hasChildren,dryRun,nothingToDo,reason
Environment: see cfl -h
`

const pageDeleteTrailer = `Moves pages to the trash (never purges). PAGE is an id or a page URL, not
KEY:Title. Children are not trashed: they move up to the page's parent. A page
already in the trash is "nothing to do". One failure does not stop the rest.
` + pageDeleteJSON

var pageMoveLeaf = leafDef{
	short: "move a page under, before or after another",
	help: `usage: cfl page move PAGE (--parent PAGE | --before PAGE | --after PAGE) [--apply] [--json]
Move a page; a dry run unless --apply.
`,
	flags: func(fs *flag.FlagSet, o *options) {
		fs.StringVar(&o.parent, "parent", "", "make PAGE the last child of `PAGE` or a folder")
		fs.StringVar(&o.before, "before", "", "put PAGE before the sibling `PAGE`")
		fs.StringVar(&o.after, "after", "", "put PAGE after the sibling `PAGE`")
		writeFlags(fs, o)
	},
	minArgs: 1,
	maxArgs: 1,
	run:     runPageMove,
}

var pageDeleteLeaf = leafDef{
	short: "move pages to the trash",
	help: `usage: cfl page delete PAGE... [--apply] [--json]
Trash pages; a dry run unless --apply.
`,
	flags:   writeFlags,
	minArgs: 1,
	maxArgs: -1,
	run:     runPageDelete,
}

// getPage reads a page without its body. A 404 and a failure are worded for
// the caller.
func getPage(cl *client.Client, id string) (pageDoc, error) {
	var p pageDoc
	err := cl.Do("GET", "/wiki/api/v2/pages/"+url.PathEscape(id), nil, nil, &p)
	if isNotFound(err) {
		return p, fmt.Errorf("page %s not found or not visible to this account", id)
	}
	if err != nil {
		return p, fmt.Errorf("page %s: %w", id, err)
	}
	return p, nil
}

func runPageMove(c *ctx, o *options, args []string) error {
	const hint = "cfl page move -h"
	if err := checkWriteMode(o, hint); err != nil {
		return err
	}
	placement, targetArg, given := "under", "", 0
	for _, f := range []struct{ name, val string }{{"under", o.parent}, {"before", o.before}, {"after", o.after}} {
		if f.val != "" {
			placement, targetArg = f.name, f.val
			given++
		}
	}
	if given != 1 {
		return usageError{"give exactly one of --parent PAGE, --before PAGE and --after PAGE", hint}
	}
	usage := func(err error) error {
		var ru refUsage
		if errors.As(err, &ru) {
			return usageError{ru.Error(), hint}
		}
		return err
	}
	srcRef, err := parsePageRef(args[0], siteOf(c))
	if err != nil {
		return usage(err)
	}
	tgtRef, err := parseParentRef(targetArg, siteOf(c))
	if err != nil {
		return usage(err)
	}
	if tgtRef.folder && placement != "under" {
		return usageError{"--before and --after take a page, not a folder", hint}
	}
	if srcRef.id != "" && srcRef.id == tgtRef.id {
		return usageError{"PAGE and the target are the same page", hint}
	}
	cl, err := c.api()
	if err != nil {
		return err
	}
	res := newResolver(c)
	id, err := res.resolve(srcRef)
	if err != nil {
		return fmt.Errorf("%s: %w", srcRef.raw, err)
	}
	cur, err := getPage(cl, id)
	if err != nil {
		return err
	}
	switch cur.Status {
	case "current":
	case "trashed":
		return fmt.Errorf("page %s is in the trash: nothing was moved", id)
	default:
		return fmt.Errorf("page %s is %s; only current pages can be moved", id, cur.Status)
	}
	var tgtID, tgtSpace, resultParent, targetParentType string // the parent the page ends up under
	if placement == "under" {
		if tgtSpace, tgtID, err = resolveParent(c, cl, res, tgtRef); err != nil {
			return err
		}
		resultParent = tgtID
	} else {
		if tgtID, err = res.resolve(tgtRef); err != nil {
			return fmt.Errorf("%s: %w", tgtRef.raw, err)
		}
		t, err := getPage(cl, tgtID)
		if isNotFoundMsg(err) {
			var f struct{ ID string }
			if ferr := cl.Do("GET", "/wiki/api/v2/folders/"+url.PathEscape(tgtID), nil, nil, &f); ferr == nil {
				return fmt.Errorf("target %s is a folder: --before and --after take a page", tgtID)
			}
		}
		if err != nil {
			return err
		}
		if t.Status != "current" {
			return fmt.Errorf("target %s is %s; only a current page can be a target", tgtID, strings.Replace(t.Status, "trashed", "in the trash", 1))
		}
		tgtSpace, resultParent, targetParentType = t.SpaceID, t.ParentID, t.ParentType
	}
	if tgtID == id {
		return fmt.Errorf("page %s cannot be moved relative to itself", id)
	}
	if tgtSpace != "" && cur.SpaceID != "" && tgtSpace != cur.SpaceID {
		return fmt.Errorf("page %s is in another space than the target %s: cfl moves pages within one space only", id, tgtID)
	}
	if placement == "under" && cur.ParentID == tgtID {
		// The server accepts this and moves the page to the end of its siblings (probe 2026-12-14).
		reason := fmt.Sprintf("page %s is already under %s", id, tgtID)
		fmt.Fprintln(c.err, "nothing to do: "+reason)
		if o.json {
			return writeJSON(c.out, map[string]any{"id": id, "nothingToDo": true, "reason": reason})
		}
		return nil
	}
	// The server refuses a loop too, but only on --apply: refuse it in the dry run as well.
	if resultParent != "" {
		ptype := ""
		if placement != "under" {
			ptype = targetParentType
		}
		if looped, err := inSubtree(cl, id, resultParent, ptype); err != nil {
			return err
		} else if looped {
			return loopError(placement)
		}
	}
	typ := cur.pageType()
	where := placement + " " + tgtID
	if placement != "under" && resultParent != "" {
		where += " (under " + resultParent + ")"
	}
	v := map[string]any{"id": id, "title": cur.Title, "type": typ, "version": cur.Version.Number,
		"placement": placement, "target": tgtID, "parentId": resultParent}
	if !o.apply {
		return printDry(c, o, v, fmt.Sprintf("would move %s %s %s %s", typ, id, strconv.Quote(oneLine(cur.Title)), where))
	}
	verb := map[string]string{"under": "append", "before": "before", "after": "after"}[placement]
	err = cl.Do("PUT", "/wiki/rest/api/content/"+url.PathEscape(id)+"/move/"+verb+"/"+url.PathEscape(tgtID), nil, nil, nil)
	if err != nil {
		return moveError(err, id, tgtID, placement)
	}
	u := client.PageURL(cl.Site(), cur.Links.Webui)
	if o.json {
		v["url"] = u
		return writeJSON(c.out, v)
	}
	fmt.Fprintf(c.out, "moved %s %s %s %s %s\n", typ, id, strconv.Quote(oneLine(cur.Title)), where, u)
	return nil
}

// isNotFoundMsg reports the not-found error getPage makes.
func isNotFoundMsg(err error) bool {
	return err != nil && strings.HasSuffix(err.Error(), "not found or not visible to this account")
}

// loopError is the refusal of a move that would put the page below itself.
func loopError(placement string) error {
	if placement == "under" {
		return errors.New("move refused: creates a parent-child loop (the target is the page or below it)")
	}
	return errors.New("move refused: creates a parent-child loop (the target's parent is the page or below it)")
}

// inSubtree reports whether the page id is node itself or one of node's
// ancestors, i.e. whether a page moved under node would sit below itself.
// ptype is "page" or "folder"; empty tries a page and then a folder. A 404 on
// the ancestors is not an answer: the server's own refusal stays the fallback.
func inSubtree(cl *client.Client, id, node, ptype string) (bool, error) {
	if node == id {
		return true, nil
	}
	kinds := []string{"pages", "folders"}
	switch ptype {
	case "page":
		kinds = kinds[:1]
	case "folder":
		kinds = kinds[1:]
	}
	for _, k := range kinds {
		var env struct {
			Results []struct{ ID string } `json:"results"`
		}
		err := cl.Do("GET", "/wiki/api/v2/"+k+"/"+url.PathEscape(node)+"/ancestors", url.Values{"limit": {"250"}}, nil, &env)
		if isNotFound(err) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("checking %s %s for a loop: %w", strings.TrimSuffix(k, "s"), node, err)
		}
		for _, a := range env.Results {
			if a.ID == id {
				return true, nil
			}
		}
		return false, nil
	}
	return false, nil
}

// moveError words the v1 move refusals ({"statusCode","data","message"}, the
// message led by a Java class) in one line.
func moveError(err error, src, tgt, placement string) error {
	var ce *client.Error
	if !errors.As(err, &ce) {
		return err
	}
	switch {
	case ce.Status == 400 && strings.Contains(ce.Raw, "parent-child loop"):
		return loopError(placement)
	case ce.Status == 400 && strings.Contains(ce.Raw, "source is same as target"):
		return errors.New("move refused: the page and the target are the same page")
	case ce.Status == 404 && strings.Contains(ce.Raw, "source content"):
		return fmt.Errorf("move refused: page %s does not exist or is in the trash", src)
	case ce.Status == 404 && strings.Contains(ce.Raw, "target content"):
		return fmt.Errorf("move refused: target %s does not exist or is in the trash", tgt)
	case ce.Status == 400 && len(ce.Messages) > 0:
		return errors.New("move refused: " + strings.Join(ce.Messages, "; "))
	}
	return err
}

// ---- delete ----

func runPageDelete(c *ctx, o *options, args []string) error {
	const hint = "cfl page delete -h"
	if err := checkWriteMode(o, hint); err != nil {
		return err
	}
	var ids []string
	seen := map[string]bool{}
	for _, a := range args {
		ref, err := parsePageRef(a, siteOf(c))
		var ru refUsage
		if errors.As(err, &ru) {
			return usageError{ru.Error(), hint}
		}
		if err != nil {
			return err
		}
		if ref.id == "" {
			return usageError{fmt.Sprintf("%q is not an id or page URL: page delete does not take KEY:Title; pass the page id", a), hint}
		}
		if !seen[ref.id] {
			seen[ref.id] = true
			ids = append(ids, ref.id)
		}
	}
	cl, err := c.api()
	if err != nil {
		return err
	}
	var recs []map[string]any
	failed, dry := false, false
	for _, id := range ids {
		rec, wasDry, err := trashOne(c, cl, o, id)
		if rec != nil {
			recs = append(recs, rec)
		}
		dry = dry || wasDry
		if err != nil {
			failed = true
			fmt.Fprintln(c.err, "error: "+err.Error())
		}
	}
	if o.json && len(ids) > 1 {
		if err := writeJSON(c.out, append([]map[string]any{}, recs...)); err != nil {
			return err
		}
	} else if o.json && len(recs) == 1 {
		if err := writeJSON(c.out, recs[0]); err != nil {
			return err
		}
	}
	if dry {
		fmt.Fprintln(c.err, "dry run: add --apply to write")
	}
	if failed {
		return errReported
	}
	return nil
}

// trashOne trashes one page. In text mode it prints its line itself; with
// --json it returns the record for the caller to print.
func trashOne(c *ctx, cl *client.Client, o *options, id string) (rec map[string]any, dry bool, err error) {
	skip := func(reason string) (map[string]any, bool, error) {
		fmt.Fprintln(c.err, "nothing to do: "+reason)
		return map[string]any{"id": id, "nothingToDo": true, "reason": reason}, false, nil
	}
	cur, err := getPage(cl, id)
	if err != nil {
		return nil, false, err
	}
	switch cur.Status {
	case "current":
	case "trashed":
		return skip(fmt.Sprintf("page %s is already in the trash", id))
	default:
		return nil, false, fmt.Errorf("page %s is %s; only current pages can be trashed", id, cur.Status)
	}
	typ, quoted := cur.pageType(), strconv.Quote(oneLine(cur.Title))
	u := client.PageURL(cl.Site(), cur.Links.Webui)
	rec = map[string]any{"id": id, "title": cur.Title, "type": typ, "version": cur.Version.Number, "url": u}
	if !o.apply {
		line := fmt.Sprintf("would trash %s %s %s", typ, id, quoted)
		var kids struct {
			Results []struct{ ID string } `json:"results"`
		}
		if err := cl.Do("GET", "/wiki/api/v2/pages/"+url.PathEscape(id)+"/direct-children", url.Values{"limit": {"1"}}, nil, &kids); err != nil {
			fmt.Fprintf(c.err, "warning: page %s: could not check for children: %v\n", id, err)
		} else if len(kids.Results) > 0 {
			up := cur.ParentID
			if up == "" {
				up = "its parent"
			}
			line += " (has children; they move up to " + up + ")"
			rec["hasChildren"] = true
		}
		rec["dryRun"] = true
		if !o.json {
			fmt.Fprintln(c.out, line)
		}
		return rec, true, nil
	}
	err = cl.Do("DELETE", "/wiki/api/v2/pages/"+url.PathEscape(id), nil, nil, nil)
	if isNotFound(err) { // gone since the read: trashed by someone else?
		if again, gerr := getPage(cl, id); gerr == nil && again.Status == "trashed" {
			return skip(fmt.Sprintf("page %s is already in the trash", id))
		}
	}
	if err != nil {
		return nil, false, fmt.Errorf("page %s: %w", id, err)
	}
	if !o.json {
		fmt.Fprintf(c.out, "trashed %s %s %s\n", typ, id, quoted)
	}
	return rec, false, nil
}
