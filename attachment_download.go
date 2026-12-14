package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/paulochang/confluence-cli/internal/client"
)

const attachmentDownloadTrailer = `ID is att123 or 123. PAGE is an id, a page URL or KEY:Title.
Every problem is listed first, one per line (exit 1, nothing written).
Existing files are kept unless --force. Output: saved ID NAME (N bytes) to PATH
JSON fields: id,title,size,pageId,path,dryRun,overwrite
Environment: see cfl -h
`

var attachmentDownloadLeaf = leafDef{
	short: "save attachments to files",
	help: `usage: cfl attachment download (ID... | --page PAGE [--name GLOB]) [--dir DIR] [--dry-run] [--force] [--json]
Download attachments by id, or all of a page's (--name keeps those whose title matches).
`,
	flags: func(fs *flag.FlagSet, o *options) {
		fs.StringVar(&o.page, "page", "", "download the attachments of `PAGE`")
		fs.StringVar(&o.name, "name", "", "with --page: only titles matching `GLOB`, case-insensitive")
		fs.StringVar(&o.dir, "dir", "", "save into `DIR`, which must exist (default .)")
		fs.BoolVar(&o.dryRun, "dry-run", false, "print the plan, download nothing")
		fs.BoolVar(&o.force, "force", false, "overwrite existing files")
		fs.BoolVar(&o.json, "json", false, "print one compact JSON line")
	},
	minArgs: 0,
	maxArgs: -1,
	run:     runAttachmentDownload,
}

var attachmentIDRe = regexp.MustCompile(`^(att)?[0-9]+$`)

// dlAtt is the part of an attachment the download needs.
type dlAtt struct {
	ID, Title, PageID string
	Size              int64
}

// dlItem is one planned file.
type dlItem struct {
	att       dlAtt
	name      string // the name it is saved under
	dest      string
	overwrite bool
}

// dlRec is one file as --json prints it.
type dlRec struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Size      int64  `json:"size"`
	PageID    string `json:"pageId"`
	Path      string `json:"path"`
	DryRun    bool   `json:"dryRun"`
	Overwrite bool   `json:"overwrite"`
}

func (it dlItem) rec(dry bool) dlRec {
	return dlRec{ID: it.att.ID, Title: oneLine(it.att.Title), Size: it.att.Size, PageID: it.att.PageID,
		Path: it.dest, DryRun: dry, Overwrite: it.overwrite && dry}
}

// line is the one-line result, shared by the real run and the dry run.
func (it dlItem) line(dry bool) string {
	verb, note := "saved", ""
	if dry {
		verb = "would save"
		if it.overwrite {
			note = " (overwrite)"
		}
	}
	return fmt.Sprintf("%s %s %s (%d bytes) to %s%s", verb, it.att.ID, it.name, it.att.Size, it.dest, note)
}

func runAttachmentDownload(c *ctx, o *options, args []string) error {
	const hint = "cfl attachment download -h"
	switch {
	case len(args) > 0 && o.page != "":
		return usageError{"give attachment IDs or --page, not both", hint}
	case len(args) == 0 && o.page == "":
		return usageError{"expected ID... or --page PAGE", hint}
	case o.name != "" && o.page == "":
		return usageError{"--name needs --page", hint}
	}
	var ids []string
	seen := map[string]bool{}
	for _, a := range args {
		if !attachmentIDRe.MatchString(a) {
			return usageError{fmt.Sprintf("%q is not an attachment id (att123 or 123)", a), hint}
		}
		if !strings.HasPrefix(a, "att") {
			a = "att" + a
		}
		if !seen[a] {
			seen[a] = true
			ids = append(ids, a)
		}
	}
	glob := strings.ToLower(o.name)
	if _, err := path.Match(glob, ""); err != nil {
		return usageError{fmt.Sprintf("bad --name glob %q", o.name), hint}
	}
	var pageID string
	if o.page != "" {
		id, err := onePage(c, hint, o.page)
		if err != nil {
			return err
		}
		pageID = id
	}
	cl, err := c.api()
	if err != nil {
		return err
	}

	// Resolve every attachment before anything is planned.
	var atts []dlAtt
	var problems []string
	if pageID != "" {
		docs, more, err := listPage[attachmentDoc](c, pageID, "attachments", url.Values{}, 0, attachmentPageSize)
		if err != nil {
			return err
		}
		if more {
			return fmt.Errorf("page %s has more attachments than %d requests list; narrow it with --name or download by id", pageID, client.MaxRequests)
		}
		for _, d := range docs {
			if glob != "" {
				if m, _ := path.Match(glob, strings.ToLower(d.Title)); !m {
					continue
				}
			}
			if d.PageID == "" {
				d.PageID = pageID
			}
			atts = append(atts, dlAtt{ID: d.ID, Title: d.Title, PageID: d.PageID, Size: d.FileSize})
		}
		if len(atts) == 0 {
			if o.json {
				if err := writeJSON(c.out, []dlRec{}); err != nil {
					return err
				}
			}
			fmt.Fprintln(c.err, "no results")
			return nil
		}
	} else {
		for _, id := range ids {
			var d attachmentDoc
			err := cl.Do("GET", "/wiki/api/v2/attachments/"+url.PathEscape(id), nil, nil, &d)
			switch {
			case isNotFound(err):
				problems = append(problems, fmt.Sprintf("attachment %s not found or not visible to this account", id))
			case err != nil:
				problems = append(problems, fmt.Sprintf("attachment %s: %v", id, err))
			case d.PageID == "":
				problems = append(problems, fmt.Sprintf("attachment %s: the server gave no page id", id))
			default:
				d.ID = id
				atts = append(atts, dlAtt{ID: id, Title: d.Title, PageID: d.PageID, Size: d.FileSize})
			}
		}
	}

	// Plan: names, destinations and every conflict, before the first write.
	dir := o.dir
	if dir == "" {
		dir = "."
	}
	dirOK := true
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		dirOK = false
		problems = append(problems, fmt.Sprintf("--dir %s: no such directory", dir))
	}
	var items []dlItem
	used := map[string]string{} // lower-case name -> attachment id
	for _, a := range atts {
		name, err := saveName(a.Title)
		if err != nil {
			problems = append(problems, fmt.Sprintf("attachment %s: %v", a.ID, err))
			continue
		}
		it := dlItem{att: a, name: name, dest: joinDir(dir, name)}
		key := strings.ToLower(name)
		if other, ok := used[key]; ok {
			problems = append(problems, fmt.Sprintf("attachment %s: %s is also the name of %s", a.ID, name, other))
			continue
		}
		used[key] = a.ID
		if dirOK {
			if fi, err := os.Lstat(it.dest); err == nil {
				switch {
				case fi.IsDir():
					problems = append(problems, fmt.Sprintf("attachment %s: %s is a directory", a.ID, it.dest))
					continue
				case !o.force:
					problems = append(problems, fmt.Sprintf("attachment %s: %s exists (use --force to overwrite)", a.ID, it.dest))
					continue
				}
				it.overwrite = true
			}
		}
		items = append(items, it)
	}
	if len(problems) > 0 {
		for _, p := range problems {
			fmt.Fprintln(c.err, "error: "+oneLine(p))
		}
		return errReported
	}

	if o.dryRun {
		return printDownloads(c, o, items, true, len(ids) == 1 && pageID == "")
	}

	var saved []dlItem
	failed := false
	for _, it := range items {
		if err := downloadOne(cl, it, o.force); err != nil {
			failed = true
			fmt.Fprintf(c.err, "error: %s %s: %s\n", it.att.ID, it.name, oneLine(err.Error()))
			continue
		}
		saved = append(saved, it)
		if !o.json {
			fmt.Fprintln(c.out, it.line(false))
		}
	}
	if o.json {
		if err := printDownloads(c, o, saved, false, len(ids) == 1 && pageID == ""); err != nil {
			return err
		}
	}
	if failed {
		return errReported
	}
	return nil
}

// printDownloads prints the plan (dry) or, for --json, the saved files: an
// object for one ID, an array otherwise.
func printDownloads(c *ctx, o *options, items []dlItem, dry, single bool) error {
	if !o.json {
		for _, it := range items {
			fmt.Fprintln(c.out, it.line(dry))
		}
		return nil
	}
	recs := make([]dlRec, len(items))
	for i, it := range items {
		recs[i] = it.rec(dry)
	}
	if single {
		if len(recs) == 1 {
			return writeJSON(c.out, recs[0])
		}
		return nil // the one ID failed: the error line says why
	}
	return writeJSON(c.out, recs)
}

// saveName turns an attachment title into a file name: path separators and
// control characters become _. A title that is empty, is . or .., or has a
// .. path segment (an attempt to leave DIR) is refused.
func saveName(title string) (string, error) {
	for _, seg := range strings.FieldsFunc(title, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return "", fmt.Errorf("unsafe title %q: it would leave the directory", title)
		}
	}
	name := strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || unicode.IsControl(r) {
			return '_'
		}
		return r
	}, title)
	switch {
	case name == "" || name == "." || name == "..":
		return "", fmt.Errorf("unusable title %q", title)
	case len(name) > 200:
		return "", fmt.Errorf("title is too long for a file name (%d bytes)", len(name))
	}
	return name, nil
}

// joinDir joins a directory and a file name; "." gives "./name".
func joinDir(dir, name string) string {
	return strings.TrimSuffix(dir, "/") + "/" + name
}

// linkFile is os.Link; a test could replace it to force the fallback.
var linkFile = os.Link

// downloadOne fetches one attachment into a temp file next to its target,
// checks the byte count against the size the server announced, syncs and moves
// it into place. Without force an existing target is an error, even one that
// appeared meanwhile. On any error nothing is left behind.
func downloadOne(cl *client.Client, it dlItem, force bool) (err error) {
	body, err := cl.OpenAttachment(it.att.PageID, it.att.ID)
	if err != nil {
		return err
	}
	defer body.Close()
	dir, base := filepath.Split(it.dest)
	tmp, err := os.CreateTemp(dir, "."+base+".cfl-partial-*")
	if err != nil {
		return err
	}
	closed := false
	defer func() {
		if err != nil {
			if !closed {
				tmp.Close()
			}
			os.Remove(tmp.Name())
		}
	}()
	// One byte more than announced shows a longer body without reading it all.
	n, err := io.Copy(tmp, io.LimitReader(body, it.att.Size+1))
	if err != nil {
		return fmt.Errorf("reading the file: %w", err)
	}
	if n != it.att.Size {
		return fmt.Errorf("got %d bytes, expected %d", n, it.att.Size)
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Chmod(0o644); err != nil {
		return err
	}
	closed = true
	if err = tmp.Close(); err != nil {
		return err
	}
	if force {
		return os.Rename(tmp.Name(), it.dest)
	}
	exists := fmt.Errorf("%s exists (use --force to overwrite)", it.dest)
	switch lerr := linkFile(tmp.Name(), it.dest); {
	case lerr == nil:
		os.Remove(tmp.Name())
		return nil
	case errors.Is(lerr, fs.ErrExist):
		return exists
	}
	// No hard links here (some filesystems): check, then rename.
	if _, serr := os.Lstat(it.dest); serr == nil {
		return exists
	}
	return os.Rename(tmp.Name(), it.dest)
}
