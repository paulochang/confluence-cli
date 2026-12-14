package client

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
)

// UploadFile is one file to send as the multipart part "file".
type UploadFile struct {
	Name string // the filename of the part (a base name)
	Type string // the Content-Type of the part
	Size int64  // the byte count Open yields
	// Open returns a fresh reader of the file. It is called once per attempt
	// (a refused credential makes one more attempt on the gateway), and the
	// file is streamed, never read into memory.
	Open func() (io.ReadCloser, error)
}

var quoteEscaper = strings.NewReplacer("\\", "\\\\", `"`, "\\\"", "\r", "%0D", "\n", "%0A")

// UploadAttachment sends one multipart PUT with the part "file" after the
// given form fields, and returns the response body. The request carries
// X-Atlassian-Token: no-check. Like every write it is sent once and never
// retried; the body is streamed with a known Content-Length.
func (c *Client) UploadAttachment(path string, fields [][2]string, f UploadFile) ([]byte, error) {
	if err := checkPath(path); err != nil {
		return nil, err
	}
	var head bytes.Buffer
	mw := multipart.NewWriter(&head)
	for _, kv := range fields {
		if err := mw.WriteField(kv[0], kv[1]); err != nil {
			return nil, err
		}
	}
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, quoteEscaper.Replace(f.Name)))
	h.Set("Content-Type", f.Type)
	if _, err := mw.CreatePart(h); err != nil {
		return nil, err
	}
	tail := []byte("\r\n--" + mw.Boundary() + "--\r\n")
	length := int64(head.Len()) + f.Size + int64(len(tail))
	var out Raw
	hc := *c.jsonClient()
	hc.Timeout = downloadTimeout
	attempt := func() error {
		file, err := f.Open()
		if err != nil {
			return err
		}
		// The transport closes the body once it has it; this covers the paths
		// that never reach it (no credentials, a bad request). A second Close
		// is harmless.
		defer file.Close()
		body := &multiBody{r: io.MultiReader(bytes.NewReader(head.Bytes()), &sizedReader{r: file, left: f.Size, size: f.Size}, bytes.NewReader(tail)), c: file}
		req, err := http.NewRequest(http.MethodPut, c.BaseURL+path, body)
		if err != nil {
			return err
		}
		req.ContentLength = length
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("X-Atlassian-Token", "no-check")
		return c.sendWith(&hc, req, &out)
	}
	if err := c.settleRoute(attempt(), attempt); err != nil {
		var fc *FileChangedError
		if errors.As(err, &fc) { // drop the transport's wrapping: one clean line
			return nil, fc
		}
		return nil, err
	}
	return out.Body, nil
}

type multiBody struct {
	r io.Reader
	c io.Closer
}

func (b *multiBody) Read(p []byte) (int, error) { return b.r.Read(p) }
func (b *multiBody) Close() error               { return b.c.Close() }

// FileChangedError means the file no longer had the size it had when it was
// measured, so the request was aborted instead of sent with other bytes.
type FileChangedError struct{ Size int64 }

func (e *FileChangedError) Error() string {
	return fmt.Sprintf("file changed while uploading (size was %d bytes); nothing was stored", e.Size)
}

// sizedReader yields exactly size bytes of r. More data at the limit or an
// early EOF is a *FileChangedError, so a file that grew or shrank after the
// stat aborts the request rather than completing it with wrong bytes.
type sizedReader struct {
	r    io.Reader
	left int64
	size int64
}

func (s *sizedReader) Read(p []byte) (int, error) {
	if s.left == 0 {
		var one [1]byte
		if n, _ := io.ReadFull(s.r, one[:]); n > 0 {
			return 0, &FileChangedError{s.size}
		}
		return 0, io.EOF
	}
	if int64(len(p)) > s.left {
		p = p[:s.left]
	}
	n, err := s.r.Read(p)
	s.left -= int64(n)
	if err == io.EOF {
		if s.left > 0 {
			return n, &FileChangedError{s.size}
		}
		err = nil
	}
	return n, err
}
