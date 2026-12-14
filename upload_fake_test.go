package main

import (
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
)

// ctUpload is one attachment upload as the fake saw it.
type ctUpload struct {
	Method, Path string
	Header       http.Header
	ContentLen   int64
	BodyLen      int
	Fields       map[string]string // the non-file form fields
	FileName     string
	FileType     string
	FileBytes    []byte
	Parts        []string // the part names in order
}

// ctLastUploads is the uploads of the last ctRunCLI or ctRunFull.
var ctLastUploads []ctUpload

// uploadAttachment serves PUT /wiki/rest/api/content/{id}/child/attachment. REAL:
// the answers are the probe's fixtures (attachment-upload*.json, the errors).
// The answer is not rebuilt from the request: a new name gets
// attachment-upload.json (a.txt, v1), and a.txt on a page that lists a.txt gets
// attachment-upload-version2.json.
func (f *ctFake) uploadAttachment(t *testing.T, w http.ResponseWriter, r *http.Request, body []byte) {
	up := ctUpload{Method: r.Method, Path: r.URL.Path, Header: r.Header.Clone(), ContentLen: r.ContentLength, BodyLen: len(body), Fields: map[string]string{}}
	_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		t.Errorf("upload without a multipart Content-Type: %v", err)
	}
	mr := multipart.NewReader(strings.NewReader(string(body)), params["boundary"])
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			if int64(len(body)) != r.ContentLength {
				return // an aborted request: the client stopped short of its Content-Length
			}
			t.Errorf("upload body is not multipart: %v", err)
			break
		}
		data, _ := io.ReadAll(p)
		up.Parts = append(up.Parts, p.FormName())
		if p.FormName() == "file" {
			up.FileName, up.FileType, up.FileBytes = p.FileName(), p.Header.Get("Content-Type"), data
		} else {
			up.Fields[p.FormName()] = string(data)
		}
	}
	f.mu.Lock()
	f.uploads = append(f.uploads, up)
	f.mu.Unlock()
	refusals := map[string]struct {
		status  int
		fixture string
	}{
		"trashed": {404, "attachment-upload-trashed-404.json"},
		"missing": {404, "attachment-upload-missing-404.json"},
		"nofile":  {415, "attachment-upload-nofile-415.json"},
		"post":    {400, "attachment-upload-post-duplicate-400.json"},
	}
	if f.opts.uploadErr == "boom" {
		w.WriteHeader(503)
		w.Write([]byte(`{"message":"boom"}`))
		return
	}
	if f.opts.uploadRedirect != "" { // a 307 to a signed URL on another host
		w.Header().Set("Location", f.opts.uploadRedirect+"/landing?token="+ctSecret)
		w.WriteHeader(307)
		return
	}
	if f.opts.uploadErr == "429" {
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(429)
		w.Write([]byte(`{"message":"slow down"}`))
		return
	}
	if e, ok := refusals[f.opts.uploadErr]; ok {
		w.WriteHeader(e.status)
		w.Write(ctFixture(t, e.fixture))
		return
	}
	// a name the page already has is a new version (the fake knows only a.txt, att100110)
	name := "attachment-upload.json"
	if strings.EqualFold(up.FileName, "a.txt") && f.opts.attListHasA() {
		name = "attachment-upload-version2.json"
	}
	w.Write(ctFixture(t, name))
}

// attListHasA reports whether the fake's page 100005 lists a.txt.
func (o ctOpts) attListHasA() bool {
	for _, row := range o.attListExtra {
		var a struct{ Title string }
		if json.Unmarshal([]byte(row), &a) == nil && strings.EqualFold(a.Title, "a.txt") {
			return true
		}
	}
	return false
}
