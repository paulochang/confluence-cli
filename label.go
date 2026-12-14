package main

import (
	"errors"
	"flag"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"github.com/paulochang/confluence-cli/internal/client"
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

// ---- add and remove ----

const labelAddJSON = `JSON fields: id,title,type,added,skipped,url,dryRun,nothingToDo,reason
Environment: see cfl -h
`

const labelRemoveJSON = `JSON fields: id,title,type,removed,skipped,failed,url,dryRun,nothingToDo,reason
Environment: see cfl -h
`

const labelAddTrailer = `PAGE is a page id, a page URL on the configured site, or KEY:Title. Names are
lowercased and de-duplicated; a name with a space or any of ! # & ( ) * , . : ;
< > ? @ [ ] ^ is refused (no my: labels). Labels already on the page are
skipped; all present is "nothing to do". One request adds the missing ones.
` + labelAddJSON

const labelRemoveTrailer = `Names are lowercased and de-duplicated, as for label add. Labels not on the page
are skipped; none present is "nothing to do". One request per label; one
failure does not stop the rest. Only global labels count (not my:).
` + labelRemoveJSON

var labelAddLeaf = leafDef{
	short: "add labels to a page",
	help: `usage: cfl label add PAGE LABEL... [--apply] [--json]
Add labels; a dry run unless --apply.
`,
	flags:   writeFlags,
	minArgs: 2,
	maxArgs: -1,
	run:     func(c *ctx, o *options, args []string) error { return runLabelWrite(c, o, args, true) },
}

var labelRemoveLeaf = leafDef{
	short: "remove labels from a page",
	help: `usage: cfl label remove PAGE LABEL... [--apply] [--json]
Remove labels; a dry run unless --apply.
`,
	flags:   writeFlags,
	minArgs: 2,
	maxArgs: -1,
	run:     func(c *ctx, o *options, args []string) error { return runLabelWrite(c, o, args, false) },
}

const labelBadChars = "!#&()*,.:;<>?@[]^"

// checkLabel lowercases a label name and refuses what the server refuses or
// silently splits (probe 7c): empty names, spaces and the characters above.
func checkLabel(raw string) (string, error) {
	bad := func(why string) (string, error) {
		return "", fmt.Errorf("invalid label %q: %s", raw, why)
	}
	name := strings.ToLower(raw)
	if name == "" {
		return bad("empty name")
	}
	for _, r := range name {
		switch {
		case unicode.IsSpace(r):
			return bad("a name cannot contain a space (the server would split it into several labels)")
		case r == ':':
			return bad(`a name cannot contain ":" (so no prefixed names like my:x)`)
		case unicode.IsControl(r) || strings.ContainsRune(labelBadChars, r):
			return bad(fmt.Sprintf("a name cannot contain %q", string(r)))
		}
	}
	return name, nil
}

func runLabelWrite(c *ctx, o *options, args []string, add bool) error {
	cmd := "remove"
	if add {
		cmd = "add"
	}
	hint := "cfl label " + cmd + " -h"
	if err := checkWriteMode(o, hint); err != nil {
		return err
	}
	var names []string
	seen := map[string]bool{}
	for _, a := range args[1:] {
		n, err := checkLabel(a)
		if err != nil {
			return usageError{err.Error(), hint}
		}
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	ref, err := parsePageRef(args[0], siteOf(c))
	var ru refUsage
	if errors.As(err, &ru) {
		return usageError{ru.Error(), hint}
	}
	if err != nil {
		return err
	}
	cl, err := c.api()
	if err != nil {
		return err
	}
	id, err := newResolver(c).resolve(ref)
	if err != nil {
		return fmt.Errorf("%s: %w", ref.raw, err)
	}
	cur, err := getCurrentPage(cl, id, "no label was changed")
	if err != nil {
		return err
	}
	// Full paging: "present" must be reliable, or an add would be a silent no-op
	// and a remove a 404. Only global labels count: a my: label is another label.
	have, more, err := listPage[labelRec](c, id, "labels", url.Values{}, 0, labelPageSize)
	if err != nil {
		return err
	}
	if more {
		return fmt.Errorf("page %s has too many labels to check; use cfl api", id)
	}
	present, other := map[string]bool{}, map[string]string{}
	for _, l := range have {
		if l.Prefix == "global" || l.Prefix == "" {
			present[l.Name] = true
		} else {
			other[l.Name] = l.Prefix + ":" + l.Name
		}
	}
	var todo, skipped, failed []string
	for _, n := range names {
		switch {
		case present[n] == add:
			skipped = append(skipped, n)
		case !add && other[n] != "":
			// DELETE ?name= takes a bare name: it is unclear which label it removes
			failed = append(failed, n)
			fmt.Fprintf(c.err, "error: label remove refused: %s: the page also has the label %s; use cfl api delete for exact control\n", n, other[n])
		default:
			todo = append(todo, n)
		}
	}
	typ, quoted := cur.pageType(), strconv.Quote(oneLine(cur.Title))
	if len(skipped) > 0 {
		if add {
			fmt.Fprintf(c.err, "note: already on the page, skipped: %s\n", strings.Join(skipped, ", "))
		} else {
			fmt.Fprintf(c.err, "note: not on the page, skipped: %s\n", strings.Join(skipped, ", "))
		}
	}
	if len(todo) == 0 && len(failed) > 0 { // every label to remove was refused
		if o.json {
			if err := writeJSON(c.out, map[string]any{"id": id, "removed": []string{}, "skipped": skipped, "failed": failed}); err != nil {
				return err
			}
		}
		return errReported
	}
	if len(todo) == 0 {
		reason := fmt.Sprintf("page %s already has label(s) %s", id, strings.Join(skipped, ", "))
		if !add {
			reason = fmt.Sprintf("page %s has no label(s) %s", id, strings.Join(skipped, ", "))
		}
		fmt.Fprintln(c.err, "nothing to do: "+reason)
		if o.json {
			return writeJSON(c.out, map[string]any{"id": id, "nothingToDo": true, "reason": reason})
		}
		return nil
	}
	key := "removed"
	if add {
		key = "added"
	}
	v := map[string]any{"id": id, "title": cur.Title, "type": typ, key: todo, "skipped": skipped, "url": client.PageURL(cl.Site(), cur.Links.Webui)}
	if !o.apply {
		line := fmt.Sprintf("would add labels %s to %s %s %s", strings.Join(todo, ", "), typ, id, quoted)
		if !add {
			line = fmt.Sprintf("would remove labels %s from %s %s %s", strings.Join(todo, ", "), typ, id, quoted)
		}
		if len(failed) > 0 {
			v["failed"] = failed
		}
		if err := printDry(c, o, v, line); err != nil {
			return err
		}
		if len(failed) > 0 {
			return errReported
		}
		return nil
	}
	base := "/wiki/rest/api/content/" + url.PathEscape(id) + "/label"
	var done, raced []string
	if add {
		type lbl struct {
			Prefix string `json:"prefix"`
			Name   string `json:"name"`
		}
		var req []lbl
		for _, n := range todo {
			req = append(req, lbl{"global", n})
		}
		payload, err := encodeNoEscape(req)
		if err != nil {
			return err
		}
		if _, err := cl.Raw("POST", base, payload); err != nil {
			return labelError(err, id, "")
		}
		done = todo
	} else {
		for _, n := range todo {
			_, err := cl.Raw("DELETE", base+"?name="+url.QueryEscape(n), nil)
			var ce *client.Error
			switch {
			case err == nil:
				done = append(done, n)
			case errors.As(err, &ce) && ce.Status == 404 && strings.Contains(ce.Raw, "No label found"):
				fmt.Fprintf(c.err, "note: not on the page, skipped: %s\n", n)
				raced = append(raced, n)
			default:
				failed = append(failed, n)
				fmt.Fprintln(c.err, "error: "+labelError(err, id, n).Error())
			}
		}
	}
	if len(raced) > 0 {
		skipped = append(skipped, raced...)
		v["skipped"] = skipped
		if len(done) == 0 && len(failed) == 0 { // every label vanished between the read and the DELETE
			reason := fmt.Sprintf("page %s has no label(s) %s", id, strings.Join(skipped, ", "))
			fmt.Fprintln(c.err, "nothing to do: "+reason)
			if o.json {
				return writeJSON(c.out, map[string]any{"id": id, "nothingToDo": true, "reason": reason})
			}
			return nil
		}
	}
	v[key] = done
	if len(failed) > 0 {
		v["failed"] = failed
	}
	switch {
	case o.json:
		if err := writeJSON(c.out, v); err != nil {
			return err
		}
	case len(done) > 0 && add:
		fmt.Fprintf(c.out, "labeled %s %s %s: +%s\n", typ, id, quoted, strings.Join(done, " +"))
	case len(done) > 0:
		fmt.Fprintf(c.out, "unlabeled %s %s %s: -%s\n", typ, id, quoted, strings.Join(done, " -"))
	}
	if len(failed) > 0 {
		return errReported
	}
	return nil
}

// labelError words the v1 refusals of a label write ({"statusCode","data",
// "message"}) in one line. name is the label of a remove, "" for an add.
func labelError(err error, id, name string) error {
	var ce *client.Error
	if !errors.As(err, &ce) {
		if name != "" {
			return fmt.Errorf("label %s: %w", name, err)
		}
		return err
	}
	what := "label add refused: "
	if name != "" {
		what = "label remove refused: " + name + ": "
	}
	switch {
	case ce.Status == 404 && strings.Contains(ce.Raw, "No content found"):
		return fmt.Errorf("%spage %s does not exist or is in the trash", what, id)
	case ce.Status == 404:
		return fmt.Errorf("%s%s", what, oneLine(strings.Join(ce.Messages, "; ")))
	case ce.Status == 400 && strings.Contains(ce.Raw, "label.contains.invalid.chars"):
		return fmt.Errorf("%sthe server rejects the name (invalid characters)", what)
	case ce.Status == 400 && len(ce.Messages) > 0:
		return fmt.Errorf("%s%s", what, oneLine(strings.Join(ce.Messages, "; ")))
	}
	return err
}
