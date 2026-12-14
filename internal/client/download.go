package client

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// downloadTimeout bounds one whole binary GET, body included. The JSON client's
// 60 s would cut a large file.
const downloadTimeout = 30 * time.Minute

// OpenAttachment starts the download of one attachment and returns the body to
// read. The URL is built from the two ids, never from a link the server
// supplied.
//
//	GET <site>/wiki/rest/api/content/{pageId}/child/attachment/{attId}/download
//
// This is the one place where a redirect is followed (docs/ADR.md decision 6):
// the site answers 302 with a signed https URL on the media host, and exactly
// one such GET is made, when ALL of these hold:
//   - the Location is absolute https, has a host and carries no user info;
//   - the method is GET (it always is: the request is built here);
//   - it goes through a separate http.Client that has no Authorization header,
//     no cookie jar and no credentials of any kind, and whose CheckRedirect
//     refuses any further redirect.
//
// A 200 from the site itself is read as the file. Nothing is retried. The
// Location's query is a signed secret: no error or message here ever holds it.
// An error from the media host says so and is never a *Error, so it can not be
// taken for an answer of the configured site.
func (c *Client) OpenAttachment(pageID, attID string) (io.ReadCloser, error) {
	path := "/wiki/rest/api/content/" + url.PathEscape(pageID) + "/child/attachment/" + url.PathEscape(attID) + "/download"
	if err := checkPath(path); err != nil {
		return nil, err
	}
	if c.Email == "" {
		return nil, errors.New("no Confluence email configured (run `cfl login` or set CONFLUENCE_EMAIL)")
	}
	req, err := http.NewRequest("GET", c.BaseURL+path, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(c.Email, c.Token)
	req.Header.Set("Accept", "*/*")
	hc := *c.jsonClient() // keeps the transport and noRedirect
	hc.Timeout = downloadTimeout
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("confluence: GET %s: %w", path, tlsHint(err))
	}
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return resp.Body, nil
	case isFollowable(resp.StatusCode):
		defer resp.Body.Close()
		loc := resp.Header.Get("Location")
		return c.openMedia(req, loc)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return nil, c.responseError(req, resp, data)
}

func isFollowable(status int) bool {
	switch status {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}

// refuseRedirect is the CheckRedirect of the media client: nothing is followed
// there, the 3xx comes back and openMedia reports it by host.
func refuseRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// mediaClient is the client of the one redirected GET. It shares the transport
// (TLS settings, proxy) of the site client and nothing else: no Jar, no
// default headers, and it refuses a second redirect.
func (c *Client) mediaClient() *http.Client {
	return &http.Client{Transport: c.jsonClient().Transport, CheckRedirect: refuseRedirect, Timeout: downloadTimeout}
}

// shownURL is scheme, host and path of u: what an error may say about a
// signed URL.
func shownURL(u *url.URL) string {
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}).String()
}

func (c *Client) openMedia(first *http.Request, loc string) (io.ReadCloser, error) {
	if loc == "" {
		return nil, errors.New("confluence: the download answered a redirect without a target")
	}
	u, err := url.Parse(loc)
	if err != nil {
		return nil, errors.New("confluence: the download redirect has an unreadable target")
	}
	shown := shownURL(u)
	if u.Scheme != "https" || u.Host == "" || !u.IsAbs() {
		return nil, fmt.Errorf("confluence: the download redirected to %s, refused (the target must be an absolute https URL)", shown)
	}
	if u.User != nil {
		return nil, fmt.Errorf("confluence: the download redirected to %s, refused (the target carries credentials)", shown)
	}
	// Built from nothing: no header of the first request is copied.
	req, err := http.NewRequest("GET", u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("confluence: the download redirected to %s, refused", shown)
	}
	resp, err := c.mediaClient().Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // url.Error carries the full URL, query included
		}
		msg := tlsHint(err).Error()
		if u.RawQuery != "" {
			msg = strings.ReplaceAll(msg, u.RawQuery, "")
		}
		return nil, fmt.Errorf("media host %s: %s", u.Host, msg)
	}
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return resp.Body, nil
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		resp.Body.Close()
		next := "a target"
		if l, err := req.URL.Parse(resp.Header.Get("Location")); err == nil && l.Host != "" {
			next = shownURL(l)
		}
		return nil, fmt.Errorf("media host %s answered a second redirect to %s, not followed (only one redirect is followed)", u.Host, next)
	}
	resp.Body.Close()
	return nil, fmt.Errorf("media host %s answered HTTP %d%s", u.Host, resp.StatusCode, statusText(resp.StatusCode))
}

func statusText(code int) string {
	if t := http.StatusText(code); t != "" {
		return " " + t
	}
	return ""
}
