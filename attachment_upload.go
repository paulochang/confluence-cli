package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/paulochang/confluence-cli/internal/client"
)

const attachmentUploadTrailer = `PAGE is a page id, a page URL on the configured site, or KEY:Title. FILE is a
regular file; it is stored under its base name (matched case-insensitively). A
name already on the page is refused unless --replace, which uploads a new
version, or "nothing to do" when the bytes are the same. A trashed page is
refused. The page version does not change.
JSON fields: id,title,type,attachmentId,name,size,mediaType,version,replace,url,dryRun,nothingToDo,reason
Environment: see cfl -h
`

var attachmentUploadLeaf = leafDef{
	short: "upload a file to a page",
	help: `usage: cfl attachment upload PAGE FILE [--replace] [--message M] [--minor] [--apply] [--json]
Upload FILE as an attachment; a dry run unless --apply.
`,
	flags: func(fs *flag.FlagSet, o *options) {
		fs.BoolVar(&o.replace, "replace", false, "upload a new version when the name exists")
		fs.StringVar(&o.message, "message", "", "version comment `M`")
		fs.BoolVar(&o.minor, "minor", false, "mark the version as a minor edit")
		writeFlags(fs, o)
	},
	minArgs: 2,
	maxArgs: 2,
	run:     runAttachmentUpload,
}

// mediaTypeOf is the Content-Type sent for a file name: the type of its
// extension without parameters, else application/octet-stream. The server
// stores the part's type as sent and never sniffs (probe 7d).
func mediaTypeOf(name string) string {
	t := mime.TypeByExtension(filepath.Ext(name))
	if t == "" {
		return "application/octet-stream"
	}
	if mt, _, err := mime.ParseMediaType(t); err == nil {
		return mt
	}
	return "application/octet-stream"
}

func runAttachmentUpload(c *ctx, o *options, args []string) error {
	const hint = "cfl attachment upload -h"
	if err := checkWriteMode(o, hint); err != nil {
		return err
	}
	// Local checks first: nothing is sent for a bad FILE or PAGE.
	file := args[1]
	if file == "-" {
		return usageError{"FILE must be a file, not - (stdin is not supported)", hint}
	}
	fi, err := os.Stat(file)
	switch {
	case err != nil:
		return usageError{fmt.Sprintf("FILE %s: %s", file, oneLine(errReason(err))), hint}
	case fi.IsDir():
		return usageError{fmt.Sprintf("FILE %s is a directory; upload one regular file", file), hint}
	case !fi.Mode().IsRegular():
		return usageError{fmt.Sprintf("FILE %s is not a regular file", file), hint}
	}
	name, size := filepath.Base(file), fi.Size()
	mtype := mediaTypeOf(name)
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
	cur, err := getCurrentPage(cl, id, "nothing was uploaded")
	if err != nil {
		return err
	}
	// Full paging: "name present" must be reliable, or a new upload would
	// silently become a new version of a file this read missed.
	docs, more, err := listPage[attachmentDoc](c, id, "attachments", url.Values{}, 0, attachmentPageSize)
	if err != nil {
		return err
	}
	if more {
		return fmt.Errorf("page %s has more attachments than %d requests list; use cfl api", id, client.MaxRequests)
	}
	var existing *attachmentDoc
	for i := range docs {
		if strings.EqualFold(docs[i].Title, name) {
			existing = &docs[i]
			break
		}
	}
	typ, quoted := cur.pageType(), strconv.Quote(oneLine(cur.Title))
	v := map[string]any{"id": id, "title": cur.Title, "type": typ, "name": name, "size": size, "mediaType": mtype,
		"replace": existing != nil, "url": client.PageURL(cl.Site(), cur.Links.Webui)}
	var line string
	if existing == nil {
		line = fmt.Sprintf("would upload %s (%d bytes, %s) as a new attachment to %s %s %s", oneLine(name), size, mtype, typ, id, quoted)
	} else {
		next := existing.Version.Number + 1
		if !o.replace {
			return fmt.Errorf("%s already exists on page %s (%s v%d); add --replace to upload version %d",
				oneLine(existing.Title), id, existing.ID, existing.Version.Number, next)
		}
		v["name"], v["attachmentId"], v["version"] = existing.Title, existing.ID, next
		// Identical content: the server makes a new version anyway and exposes no
		// hash, so compare the size, then the bytes of the current version.
		if existing.FileSize == size {
			same, err := sameAsRemote(cl, id, existing.ID, file, size)
			if err != nil {
				// The comparison is a convenience: treat the file as changed.
				fmt.Fprintf(c.err, "warning: could not compare with the current version (%s); treating the file as changed\n", oneLine(err.Error()))
				same = false
			}
			if same {
				reason := fmt.Sprintf("%s on page %s already has this content", oneLine(existing.Title), id)
				fmt.Fprintln(c.err, "nothing to do: "+reason)
				if o.json {
					return writeJSON(c.out, map[string]any{"id": id, "attachmentId": existing.ID, "nothingToDo": true, "reason": reason})
				}
				return nil
			}
		}
		line = fmt.Sprintf("would upload version %d of %s (%s, %d bytes, %s) to %s %s %s", next, oneLine(existing.Title), existing.ID, size, mtype, typ, id, quoted)
	}
	if !o.apply {
		return printDry(c, o, v, line)
	}

	var fields [][2]string
	if o.message != "" {
		fields = append(fields, [2]string{"comment", o.message})
	}
	if o.minor {
		fields = append(fields, [2]string{"minorEdit", "true"})
	}
	data, err := cl.UploadAttachment("/wiki/rest/api/content/"+url.PathEscape(id)+"/child/attachment", fields, client.UploadFile{
		Name: name, Type: mtype, Size: size,
		Open: func() (io.ReadCloser, error) { return openUploadFile(file) },
	})
	if err != nil {
		return uploadError(err, id)
	}
	var made struct {
		Results []struct {
			ID      string `json:"id"`
			Title   string `json:"title"`
			Version struct {
				Number int `json:"number"`
			} `json:"version"`
			Extensions struct {
				MediaType string `json:"mediaType"`
				FileSize  int64  `json:"fileSize"`
			} `json:"extensions"`
		} `json:"results"`
	}
	if err := json.Unmarshal(data, &made); err != nil || len(made.Results) == 0 || made.Results[0].ID == "" {
		return errors.New("confluence: unreadable answer to PUT " + "/wiki/rest/api/content/" + id + "/child/attachment")
	}
	r := made.Results[0]
	if r.Title == "" {
		r.Title = name
	}
	if r.Extensions.MediaType == "" {
		r.Extensions.MediaType = mtype
	}
	if r.Extensions.FileSize == 0 && size != 0 {
		r.Extensions.FileSize = size
	}
	if o.json {
		v["name"], v["attachmentId"], v["version"] = r.Title, r.ID, r.Version.Number
		v["size"], v["mediaType"], v["replace"] = r.Extensions.FileSize, r.Extensions.MediaType, existing != nil
		return writeJSON(c.out, v)
	}
	note := ""
	if existing != nil {
		note = " (new version)"
	}
	fmt.Fprintf(c.out, "uploaded %s v%d (%s, %d bytes, %s) to %s %s %s%s\n", oneLine(r.Title), r.Version.Number, r.ID,
		r.Extensions.FileSize, r.Extensions.MediaType, typ, id, quoted, note)
	return nil
}

// openUploadFile opens the file to send (a seam for the tests).
var openUploadFile = func(name string) (io.ReadCloser, error) { return os.Open(name) }

// errReason is the reason of a file error without the path (the message names FILE).
func errReason(err error) string {
	var pe *os.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	return err.Error()
}

// sameAsRemote downloads the current version of the attachment (the download
// code path of attachment download, including its media-host redirect rule)
// and compares it with the local file, reading both in chunks.
func sameAsRemote(cl *client.Client, pageID, attID, file string, size int64) (bool, error) {
	body, err := cl.OpenAttachment(pageID, attID)
	if err != nil {
		return false, err
	}
	defer body.Close()
	f, err := os.Open(file)
	if err != nil {
		return false, err
	}
	defer f.Close()
	a, b := make([]byte, 32<<10), make([]byte, 32<<10)
	var total int64
	for {
		n, aerr := io.ReadFull(f, a)
		m, berr := io.ReadFull(body, b[:n])
		if aerr != nil && aerr != io.EOF && aerr != io.ErrUnexpectedEOF {
			return false, aerr
		}
		if berr != nil && berr != io.EOF && berr != io.ErrUnexpectedEOF {
			return false, berr
		}
		if m != n || !bytes.Equal(a[:n], b[:n]) {
			return false, nil
		}
		total += int64(n)
		if aerr != nil { // the local file is at its end: the remote must be too
			break
		}
	}
	if total != size {
		return false, nil
	}
	var extra [1]byte
	if k, _ := body.Read(extra[:]); k > 0 {
		return false, nil
	}
	return true, nil
}

// uploadError words the refusals of an attachment upload in one line: the v1
// shape for 400 and 404 ({"statusCode","data","message"}), the v2 shape for 415.
func uploadError(err error, id string) error {
	var ce *client.Error
	if !errors.As(err, &ce) {
		return err
	}
	msg := oneLine(strings.Join(ce.Messages, "; "))
	switch {
	case ce.Status == 404 && strings.Contains(ce.Raw, "status : trashed"):
		return fmt.Errorf("upload refused: page %s is in the trash", id)
	case ce.Status == 404:
		return fmt.Errorf("upload refused: page %s does not exist or is not visible to this account", id)
	case ce.Status == 413:
		return errors.New("upload refused: the file is larger than the site accepts")
	case ce.Status == 415:
		return fmt.Errorf("upload refused: the server did not accept the upload body (%s)", msg)
	case (ce.Status == 400) && msg != "":
		return errors.New("upload refused: " + msg)
	}
	return err
}
