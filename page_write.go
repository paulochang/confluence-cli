package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/paulochang/confluence-cli/internal/client"
	"github.com/paulochang/confluence-cli/internal/convert"
)

// maxPageInput is the largest body file or stdin input.
const maxPageInput = 10 << 20

const pageWriteJSON = `JSON fields: id,title,type,version,url,space,parentId,bytes,dryRun,nothingToDo,reason
Environment: see cfl -h
`

const pageCreateTrailer = `--parent is a page or folder (id, URL on this site, KEY:Title). An existing
title in the space is refused. markdown (default) is a strict subset: macros,
layouts, colours, mentions and page links need --format raw (storage XHTML).
` + pageWriteJSON

const pageUpdateTrailer = `Without --file only the title changes. An unchanged body or title is
"nothing to do". A live doc needs --expected-version. Edit: page view PAGE
--format stripped --body-only > f.xml; edit; update --format stripped --file f.xml.
` + pageWriteJSON

// writeFlags registers the flags every write command has. --dry-run and -n are
// accepted but not listed in help (see hiddenFlag).
func writeFlags(fs *flag.FlagSet, o *options) {
	fs.BoolVar(&o.apply, "apply", false, "send the write (default: dry run)")
	fs.BoolVar(&o.dryRun, "dry-run", false, "dry run (the default)")
	fs.BoolVar(&o.dryRun, "n", false, "dry run (the default)")
	fs.BoolVar(&o.json, "json", false, "print one compact JSON line")
}

// hiddenFlag reports flags that are accepted but left out of -h: -n, and
// --dry-run on a command that has --apply.
func hiddenFlag(fs *flag.FlagSet, f *flag.Flag) bool {
	return f.Name == "n" || (f.Name == "dry-run" && fs.Lookup("apply") != nil)
}

var pageCreateLeaf = leafDef{
	short: "create a page from a raw storage body (or markdown)",
	help: `usage: cfl page create --title T (--space KEY | --parent PAGE) (--file F|-) [--format markdown|stripped|raw] [--live] [--apply] [--json]
Create a page; a dry run unless --apply.
`,
	flags: func(fs *flag.FlagSet, o *options) {
		fs.Var(&o.ttl, "title", "page title `T`")
		fs.StringVar(&o.space, "space", "", "create at the root of space `KEY`")
		fs.StringVar(&o.parent, "parent", "", "create under `PAGE` or a folder")
		fs.StringVar(&o.file, "file", "", "body from `FILE`, or - for stdin")
		fs.StringVar(&o.format, "format", "markdown", "body as `FORMAT` markdown, stripped or raw")
		fs.BoolVar(&o.live, "live", false, "create a live doc")
		writeFlags(fs, o)
	},
	maxArgs: 0,
	run:     runPageCreate,
}

var pageUpdateLeaf = leafDef{
	short: "change the body or title of a page",
	help: `usage: cfl page update PAGE [--file F|-] [--format raw|stripped|markdown] [--title T] [--message M] [--expected-version N] [--apply] [--json]
Update a page; a dry run unless --apply.
`,
	flags: func(fs *flag.FlagSet, o *options) {
		fs.StringVar(&o.file, "file", "", "new body from `FILE`, or - for stdin")
		fs.StringVar(&o.format, "format", "raw", "body as `FORMAT` raw, stripped or markdown")
		fs.Var(&o.ttl, "title", "new title `T`")
		fs.StringVar(&o.message, "message", "", "version comment `M`")
		fs.Var(&o.expVer, "expected-version", "refuse unless the page is at version `N`")
		writeFlags(fs, o)
	},
	minArgs: 1,
	maxArgs: 1,
	run:     runPageUpdate,
}

// checkWriteMode refuses -n/--dry-run together with --apply.
func checkWriteMode(o *options, hint string) error {
	if o.apply && o.dryRun {
		return usageError{"--dry-run and --apply contradict each other", hint}
	}
	return nil
}

// readPageBody reads --file (or stdin for -) and returns it as storage:
// markdown is converted, raw is only checked. Every problem is a usage
// error (exit 2) found before any request.
func readPageBody(o *options, hint string) (string, error) {
	fail := func(format string, a ...any) (string, error) {
		return "", usageError{fmt.Sprintf(format, a...), hint}
	}
	if err := checkFormat(o.format, hint); err != nil {
		return "", err
	}
	var r io.Reader = os.Stdin
	if o.file != "-" {
		f, err := os.Open(o.file)
		if err != nil {
			return fail("--file: %v", err)
		}
		defer f.Close()
		r = f
	}
	b, err := io.ReadAll(io.LimitReader(r, maxPageInput+1))
	if err != nil {
		return fail("--file: %v", err)
	}
	if len(b) > maxPageInput {
		return fail("--file is over 10 MiB")
	}
	if !utf8.Valid(b) {
		return fail("--file is not valid UTF-8")
	}
	return storageFromText(string(b), o.format, "--file", hint)
}

// storageFromText turns input text into storage: markdown is converted, raw
// and stripped are only checked. what names the input in errors (--file,
// --body).
func storageFromText(text, format, what, hint string) (string, error) {
	fail := func(f string, a ...any) (string, error) {
		return "", usageError{what + ": " + fmt.Sprintf(f, a...), hint}
	}
	if format == "raw" || format == "stripped" {
		if t := strings.TrimSpace(text); t == "" || t[0] != '<' {
			return fail("not storage format (XHTML): does not start with a tag; use --format markdown")
		}
		if err := convert.CheckStorage(text); err != nil {
			return fail("%v; for markdown use --format markdown", err)
		}
		return text, nil
	}
	st, err := convert.MarkdownToStorage(text)
	if err != nil {
		return fail("%v", err)
	}
	return st, nil
}

// pageWriteRec is the body of POST /pages and PUT /pages/{id}, in the order
// the API docs show it. It is encoded without HTML escaping so the storage
// reaches the server as written.
type pageWriteRec struct {
	ID       string `json:"id,omitempty"`
	SpaceID  string `json:"spaceId,omitempty"`
	Status   string `json:"status"`
	Title    string `json:"title"`
	ParentID string `json:"parentId,omitempty"`
	Subtype  string `json:"subtype,omitempty"`
	Version  *struct {
		Number  int    `json:"number"`
		Message string `json:"message,omitempty"`
	} `json:"version,omitempty"`
	Body *struct {
		Representation string `json:"representation"`
		Value          string `json:"value"`
	} `json:"body,omitempty"`
}

func (r *pageWriteRec) setBody(storage string) {
	r.Body = &struct {
		Representation string `json:"representation"`
		Value          string `json:"value"`
	}{"storage", storage}
}

func encodeNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// writtenPage is the part of a v2 page answer the commands print.
type writtenPage struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Status  string `json:"status"`
	Subtype string `json:"subtype"`
	SpaceID string `json:"spaceId"`
	Version struct {
		Number int `json:"number"`
	} `json:"version"`
	Links struct {
		Webui string `json:"webui"`
	} `json:"_links"`
}

// send does the one write: raw JSON in, the answer decoded.
func send(cl *client.Client, method, path string, rec any) (writtenPage, error) {
	var w writtenPage
	body, err := encodeNoEscape(rec)
	if err != nil {
		return w, err
	}
	data, err := cl.Raw(method, path, body)
	if err != nil {
		return w, err
	}
	if err := json.Unmarshal(data, &w); err != nil {
		return w, fmt.Errorf("confluence: unreadable answer to %s %s: %w", method, path, err)
	}
	return w, nil
}

func typeOf(subtype string) string {
	if subtype == "live" {
		return "live"
	}
	return "page"
}

// printDry prints a dry run: the text line, or with --json the object plus
// dryRun, then the hint on stderr.
func printDry(c *ctx, o *options, v map[string]any, line string) error {
	if o.json {
		v["dryRun"] = true
		if err := writeJSON(c.out, v); err != nil {
			return err
		}
	} else {
		fmt.Fprintln(c.out, line)
	}
	fmt.Fprintln(c.err, "dry run: add --apply to write")
	return nil
}

// nothingToDo reports a write that would change nothing; no write is sent.
func nothingToDo(c *ctx, o *options, reason string) error {
	fmt.Fprintln(c.err, "nothing to do: "+reason)
	if o.json {
		return writeJSON(c.out, map[string]any{"nothingToDo": true, "reason": reason})
	}
	return nil
}

// printDone prints the result of a write.
func printDone(c *ctx, o *options, cl *client.Client, verb string, w writtenPage, typ string, extra map[string]any) error {
	u := client.PageURL(cl.Site(), w.Links.Webui)
	if o.json {
		v := map[string]any{"id": w.ID, "title": w.Title, "type": typ, "version": w.Version.Number, "url": u}
		for k, x := range extra {
			v[k] = x
		}
		return writeJSON(c.out, v)
	}
	fmt.Fprintf(c.out, "%s %s %s v%d %s %s\n", verb, typ, w.ID, w.Version.Number, strconv.Quote(oneLine(w.Title)), u)
	return nil
}

func siteOf(c *ctx) func() (string, error) {
	return func() (string, error) {
		cl, err := c.api()
		if err != nil {
			return "", err
		}
		return cl.Site(), nil
	}
}

// ---- create ----

func runPageCreate(c *ctx, o *options, _ []string) error {
	const hint = "cfl page create -h"
	if err := checkWriteMode(o, hint); err != nil {
		return err
	}
	switch {
	case !o.ttl.set || strings.TrimSpace(o.ttl.s) == "":
		return usageError{"--title is required", hint}
	case (o.space == "") == (o.parent == ""):
		return usageError{"give exactly one of --space KEY and --parent PAGE", hint}
	case o.file == "":
		return usageError{"--file F (or - for stdin) is required", hint}
	}
	title := strings.TrimSpace(o.ttl.s)
	var parent pageRef
	if o.parent != "" {
		ref, err := parseParentRef(o.parent, siteOf(c))
		var ru refUsage
		if errors.As(err, &ru) {
			return usageError{ru.Error(), hint}
		}
		if err != nil {
			return err
		}
		parent = ref
	}
	storage, err := readPageBody(o, hint)
	if err != nil {
		return err
	}
	cl, err := c.api()
	if err != nil {
		return err
	}
	res := newResolver(c)
	var spaceID, spaceKey, parentID string
	if o.space != "" {
		if spaceID, err = res.spaceID(o.space); err != nil {
			return err
		}
		spaceKey = o.space
	} else {
		if spaceID, parentID, err = resolveParent(c, cl, res, parent); err != nil {
			return err
		}
		if spaceKey, err = res.spaceKey(spaceID); err != nil {
			spaceKey = spaceID
		}
	}
	if id, err := findTitle(cl, spaceID, title); err != nil {
		return err
	} else if id != "" {
		return fmt.Errorf("page %q already exists in %s: id %s", title, spaceKey, id)
	}
	typ := "page"
	rec := pageWriteRec{SpaceID: spaceID, Status: "current", Title: title, ParentID: parentID}
	if o.live {
		rec.Subtype, typ = "live", "live"
	}
	rec.setBody(storage)
	if !o.apply {
		where := "in " + spaceKey
		if parentID != "" {
			where += " under " + parentID
		}
		return printDry(c, o, map[string]any{"title": title, "type": typ, "space": spaceKey, "parentId": parentID, "bytes": len(storage)},
			fmt.Sprintf("would create %s %s %s (%d bytes)", typ, strconv.Quote(title), where, len(storage)))
	}
	w, err := send(cl, "POST", "/wiki/api/v2/pages", rec)
	var ce *client.Error
	if errors.As(err, &ce) && ce.Status == 400 && strings.Contains(ce.Error(), "already exists") {
		if id, lerr := findTitle(cl, spaceID, title); lerr == nil && id != "" { // a race: someone created it since the check
			return fmt.Errorf("page %q already exists in %s: id %s", title, spaceKey, id)
		}
	}
	if err != nil {
		return err
	}
	return printDone(c, o, cl, "created", w, typeOf(w.Subtype), map[string]any{"space": spaceKey, "parentId": parentID})
}

// findTitle returns the id of the current page with this title in the space,
// or "". The server matches titles case-insensitively, as it does when it
// refuses a duplicate.
func findTitle(cl *client.Client, spaceID, title string) (string, error) {
	var env struct {
		Results []struct {
			ID string `json:"id"`
		} `json:"results"`
	}
	q := url.Values{"space-id": {spaceID}, "title": {title}, "status": {"current"}}
	if err := cl.Do("GET", "/wiki/api/v2/pages", q, nil, &env); err != nil {
		return "", err
	}
	if len(env.Results) == 0 {
		return "", nil
	}
	return env.Results[0].ID, nil
}

// resolveParent returns the space id and the parent id (a page or a folder).
// An all-digit id is tried as a page first; the pages endpoint answers 404 for
// a folder, so then it is tried as a folder.
func resolveParent(c *ctx, cl *client.Client, res *resolver, ref pageRef) (spaceID, id string, err error) {
	if !ref.folder {
		if id, err = res.resolve(ref); err != nil {
			return "", "", err
		}
		var p struct {
			SpaceID string `json:"spaceId"`
			Status  string `json:"status"`
		}
		err = cl.Do("GET", "/wiki/api/v2/pages/"+url.PathEscape(id), nil, nil, &p)
		switch {
		case err == nil && p.Status == "trashed":
			return "", "", fmt.Errorf("parent %s is in the trash", id)
		case err == nil:
			return p.SpaceID, id, nil
		case !isNotFound(err):
			return "", "", err
		case ref.id == "": // KEY:Title found a page that then vanished
			return "", "", fmt.Errorf("parent %s not found or not visible to this account", ref.raw)
		}
		// a 404 on /pages: an id may still be a folder
	}
	var f struct {
		SpaceID string `json:"spaceId"`
		Status  string `json:"status"`
	}
	id = ref.id
	if err := cl.Do("GET", "/wiki/api/v2/folders/"+url.PathEscape(id), nil, nil, &f); err != nil {
		if isNotFound(err) {
			return "", "", fmt.Errorf("parent %s not found or not visible to this account (neither a page nor a folder)", ref.raw)
		}
		return "", "", err
	}
	if f.Status == "trashed" {
		return "", "", fmt.Errorf("parent %s is in the trash", id)
	}
	return f.SpaceID, id, nil
}

// ---- update ----

var currentVersionRe = regexp.MustCompile(`Current Version: \[(\d+)\]`)

// versionConflict maps the 409 of a stale version to our message.
func versionConflict(err error) error {
	var ce *client.Error
	if !errors.As(err, &ce) || ce.Status != 409 {
		return err
	}
	if m := currentVersionRe.FindStringSubmatch(ce.Raw + " " + strings.Join(ce.Messages, " ")); m != nil {
		return fmt.Errorf("page changed: current version is %s; re-read it", m[1])
	}
	return errors.New("page changed since it was read; re-read it")
}

func runPageUpdate(c *ctx, o *options, args []string) error {
	const hint = "cfl page update -h"
	if err := checkWriteMode(o, hint); err != nil {
		return err
	}
	if o.file == "" && !o.ttl.set {
		return usageError{"nothing to change: give --file and/or --title", hint}
	}
	if o.ttl.set && strings.TrimSpace(o.ttl.s) == "" {
		return usageError{"--title must not be empty", hint}
	}
	if o.expVer.set && o.expVer.n < 1 {
		return usageError{"--expected-version must be 1 or more", hint}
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
		if storage, err = readPageBody(o, hint); err != nil {
			return err
		}
	}
	cl, err := c.api()
	if err != nil {
		return err
	}
	id, err := newResolver(c).resolve(ref)
	if err != nil {
		return fmt.Errorf("%s: %w", ref.raw, err)
	}
	var cur pageDoc
	err = cl.Do("GET", "/wiki/api/v2/pages/"+url.PathEscape(id), url.Values{"body-format": {"storage"}}, nil, &cur)
	if isNotFound(err) {
		return fmt.Errorf("page %s not found or not visible to this account", id)
	}
	if err != nil {
		return fmt.Errorf("page %s: %w", id, err)
	}
	switch cur.Status {
	case "current":
	case "trashed":
		return fmt.Errorf("page %s is in the trash: nothing was changed", id)
	default:
		return fmt.Errorf("page %s is %s; only current pages can be updated", id, cur.Status)
	}
	typ := cur.pageType()
	ver := cur.Version.Number
	if typ == "live" && !o.expVer.set {
		return fmt.Errorf("page %s is a live doc at version %d: pass --expected-version %d (a full-body replace can overwrite edits in progress)", id, ver, ver)
	}
	if o.expVer.set && o.expVer.n != ver {
		return fmt.Errorf("page %s is at version %d, not the expected %d: re-read it", id, ver, o.expVer.n)
	}
	newTitle := strings.TrimSpace(o.ttl.s)
	titleChanged := o.ttl.set && newTitle != cur.Title
	bodyChanged := o.file != "" && !convert.Equal(cur.Body.Storage.Value, storage)
	if !bodyChanged && !titleChanged {
		reason := fmt.Sprintf("page %s already has this title", id)
		switch {
		case o.file != "" && o.ttl.set:
			reason = fmt.Sprintf("page %s already has this body and title", id)
		case o.file != "":
			reason = fmt.Sprintf("page %s already has this body", id)
		}
		return nothingToDo(c, o, reason)
	}
	if bodyChanged {
		dropped := convert.DroppedExact // raw and stripped: the edit is exact, so a lost code macro counts
		if o.format == "markdown" {
			dropped = convert.Dropped // markdown recreates code macros itself
		}
		if d := dropped(cur.Body.Storage.Value, storage); len(d) > 0 {
			fmt.Fprintf(c.err, "warning: update drops %d items: %s\n", len(d), macroList(d))
		}
	}
	if !bodyChanged && o.message != "" {
		fmt.Fprintln(c.err, "warning: --message is not recorded by a title-only update")
	}
	next := ver + 1
	if !o.apply {
		if typ == "live" && bodyChanged {
			fmt.Fprintf(c.err, "warning: page %s is a live doc: a full-body replace can overwrite concurrent real-time edits\n", id)
		}
		var parts []string
		v := map[string]any{"id": id, "title": cur.Title, "type": typ, "version": next}
		if bodyChanged {
			parts = append(parts, fmt.Sprintf("body %d bytes", len(storage)))
			v["bytes"] = len(storage)
		}
		if titleChanged {
			parts = append(parts, fmt.Sprintf("title %s -> %s", strconv.Quote(oneLine(cur.Title)), strconv.Quote(newTitle)))
			v["title"] = newTitle
		}
		return printDry(c, o, v, fmt.Sprintf("would update %s %s %s (v%d -> v%d: %s)", typ, id, strconv.Quote(oneLine(cur.Title)), ver, next, strings.Join(parts, ", ")))
	}
	var w writtenPage
	if bodyChanged {
		rec := pageWriteRec{ID: id, Status: "current", Title: cur.Title}
		if titleChanged {
			rec.Title = newTitle
		}
		rec.Version = &struct {
			Number  int    `json:"number"`
			Message string `json:"message,omitempty"`
		}{next, o.message}
		rec.setBody(storage)
		w, err = send(cl, "PUT", "/wiki/api/v2/pages/"+url.PathEscape(id), rec)
	} else {
		w, err = send(cl, "PUT", "/wiki/api/v2/pages/"+url.PathEscape(id)+"/title", pageWriteRec{Status: "current", Title: newTitle})
	}
	if err != nil {
		return versionConflict(err)
	}
	return printDone(c, o, cl, "updated", w, typ, nil)
}

// macroList names dropped items (macros, formatting) once each, with a count when repeated.
func macroList(names []string) string {
	count := map[string]int{}
	var order []string
	for _, n := range names {
		if n == "inline-comment-marker" {
			n = "inline comment anchor" // stands out: the comment loses its text
		}
		if count[n] == 0 {
			order = append(order, n)
		}
		count[n]++
	}
	for i, n := range order {
		if count[n] > 1 {
			order[i] = fmt.Sprintf("%s (x%d)", n, count[n])
		}
	}
	return strings.Join(order, ", ")
}
