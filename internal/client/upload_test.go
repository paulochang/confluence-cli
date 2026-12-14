package client_test

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/paulochang/confluence-cli/internal/client"
)

type closeSpy struct {
	io.Reader
	closed int
}

func (c *closeSpy) Close() error { c.closed++; return nil }

func upload(c *client.Client, spy *closeSpy, size int64) error {
	_, err := c.UploadAttachment("/wiki/rest/api/content/1/child/attachment", nil, client.UploadFile{
		Name: "a.txt", Type: "text/plain", Size: size,
		Open: func() (io.ReadCloser, error) { return spy, nil },
	})
	return err
}

func TestUploadClosesTheFileWithoutCredentials(t *testing.T) {
	site, log := fakeHost(t, func(r rec, w http.ResponseWriter) { io.WriteString(w, `{}`) })
	c := newClient(t, site.URL)
	c.Email = ""
	spy := &closeSpy{Reader: strings.NewReader("hello")}
	if err := upload(c, spy, 5); err == nil || spy.closed == 0 || log.n() != 0 {
		t.Errorf("err %v closed %d requests %d", err, spy.closed, log.n())
	}
}

func TestUploadAbortsWhenTheFileChanges(t *testing.T) {
	for name, content := range map[string]string{"grew": "hello world", "shrank": "he", "empty-grew": "x"} {
		size := int64(5)
		if name == "empty-grew" {
			size = 0
		}
		site, log := fakeHost(t, func(r rec, w http.ResponseWriter) { io.WriteString(w, `{"results":[]}`) })
		spy := &closeSpy{Reader: strings.NewReader(content)}
		err := upload(newClient(t, site.URL), spy, size)
		var fc *client.FileChangedError
		if !errors.As(err, &fc) || fc.Size != size || strings.Contains(err.Error(), "\n") ||
			err.Error() != "file changed while uploading (size was "+string(rune('0'+size))+" bytes); nothing was stored" {
			t.Errorf("%s: err %v", name, err)
		}
		if log.n() > 1 {
			t.Errorf("%s: %d requests", name, log.n())
		}
	}
}

func TestUploadOfAnUnchangedFileWorks(t *testing.T) {
	var got string
	site, _ := fakeHost(t, func(r rec, w http.ResponseWriter) { got = string(r.Body); io.WriteString(w, `{"results":[]}`) })
	spy := &closeSpy{Reader: strings.NewReader("hello")}
	if err := upload(newClient(t, site.URL), spy, 5); err != nil || !strings.Contains(got, "hello") || spy.closed == 0 {
		t.Errorf("err %v closed %d body %q", err, spy.closed, got)
	}
}
