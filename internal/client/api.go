package client

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

// Raw is the out value of a passthrough call: send stores the response body
// exactly as received (it must still be JSON, or empty).
type Raw struct{ Body []byte }

// encodedDotOrSlash matches the percent-escapes that could hide a dot segment
// or a path separator from the checks (and from the server): %2e, %2f, %5c.
var encodedDotOrSlash = regexp.MustCompile(`(?i)%(2e|2f|5c|25(2e|2f|5c))`)

// SplitAPIPath checks the PATH argument of `cfl api` and splits it into the
// path and the query. The path is site-relative and starts /wiki/. It is
// refused when it has a scheme or host, a // prefix or segment, a . or ..
// segment (also percent-encoded: %2e, %2f and %5c are not allowed at all), a
// backslash, a fragment, a control character, a space in the path or a query
// that does not parse. Nothing is sent for a refused path. The query is
// parsed, so the request carries it re-encoded with its keys sorted (repeated
// keys keep their order); a valueless key `?a` is sent as `a=`.
func SplitAPIPath(target string) (string, url.Values, error) {
	bad := func(why string) (string, url.Values, error) {
		return "", nil, fmt.Errorf("bad API path %q: %s", target, why)
	}
	for _, r := range target {
		if unicode.IsControl(r) {
			return bad("must not contain control characters")
		}
	}
	if strings.ContainsAny(target, `\#`) {
		return bad(`must not contain "\" or "#"`)
	}
	path, rawQuery, hasQuery := strings.Cut(target, "?")
	if strings.Contains(path, ";") || strings.Contains(strings.ToLower(path), "%3b") {
		return bad("must not contain ; (servlet path parameters)")
	}
	if encodedDotOrSlash.MatchString(path) {
		return bad("must not contain %2e, %2f or %5c")
	}
	if dec, err := url.PathUnescape(path); err == nil && strings.IndexFunc(dec, unicode.IsControl) >= 0 {
		return bad("must not contain control characters")
	}
	if err := checkPath(path); err != nil {
		return "", nil, errors.New(strings.Replace(err.Error(), fmt.Sprintf("%q", path), fmt.Sprintf("%q", target), 1))
	}
	var q url.Values
	if hasQuery {
		var err error
		if q, err = url.ParseQuery(rawQuery); err != nil {
			return bad("bad query string: " + err.Error())
		}
	}
	return path, q, nil
}

// Raw sends one request to a site-relative path (see SplitAPIPath) and returns
// the response body as received. body is sent as given with Content-Type
// application/json (nil: none). It goes through the same route resolution,
// retry and error handling as Do: no redirects, one retry of a read on
// 429/503, writes never retried, the gateway fallback.
func (c *Client) Raw(method, target string, body []byte) ([]byte, error) {
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete:
	default:
		return nil, fmt.Errorf("unsupported method %s", method)
	}
	path, q, err := SplitAPIPath(target)
	if err != nil {
		return nil, err
	}
	var out Raw
	if err := c.doBytes(method, path, q.Encode(), body, &out); err != nil {
		return nil, err
	}
	return out.Body, nil
}
